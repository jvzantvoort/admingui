package runner

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jvzantvoort/admingui/internal/params"
	"github.com/jvzantvoort/admingui/internal/project"
	"github.com/jvzantvoort/admingui/internal/secrets"
	"github.com/jvzantvoort/admingui/internal/task"
)

// The test binary doubles as the supervisor: Start runs it with this variable set.
const superviseEnv = "ADMINGUI_TEST_SUPERVISE"

func TestMain(m *testing.M) {
	if os.Getenv(superviseEnv) == "1" {
		dir := ""
		for i, a := range os.Args {
			if a == "--run-dir" && i+1 < len(os.Args) {
				dir = os.Args[i+1]
			}
		}
		if err := Supervise(dir); err != nil {
			fmt.Fprintln(os.Stderr, "supervise:", err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

type env struct {
	t       *testing.T
	proj    *project.Project
	starter *Starter
}

type testSecrets map[string]string

func (s testSecrets) Get(_ string, key string) (string, error) { return s[key], nil }
func (s testSecrets) Set(_ string, key, value string) error    { s[key] = value; return nil }
func (s testSecrets) Delete(_ string, key string) error        { delete(s, key); return nil }
func (s testSecrets) List(_ string) ([]string, error) {
	keys := make([]string, 0, len(s))
	for key := range s {
		keys = append(keys, key)
	}
	return keys, nil
}

var _ secrets.Store = testSecrets{}

func newEnv(t *testing.T) *env {
	t.Helper()
	root := t.TempDir()
	p := &project.Project{
		Name:        "billing",
		ProjDir:     filepath.Join(root, "proj"),
		ArtifactDir: filepath.Join(root, "artifacts"),
		CacheDir:    filepath.Join(root, "cache"),
	}
	return &env{t: t, proj: p, starter: &Starter{
		Supervisor: []string{os.Args[0], "supervise"},
		Environ:    append(os.Environ(), superviseEnv+"=1", "INHERITED=from-parent"),
		Grace:      500 * time.Millisecond,
	}}
}

func (e *env) task(id, command string) *task.Task {
	e.t.Helper()
	dir := e.proj.TaskDir(id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		e.t.Fatal(err)
	}
	return &task.Task{ID: id, Dir: dir, Name: id, Shell: "/bin/bash", Command: command, Workdir: dir, Concurrency: task.ConcurrencySingle}
}

func (e *env) start(tk *task.Task, values map[string]string) *Run {
	e.t.Helper()
	r, err := e.starter.Start(Request{Project: e.proj, Task: tk, Params: values})
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() {
		// Never leave processes behind, and let the supervisor finish writing before the
		// temporary directory is removed.
		if m, err := ReadMeta(r.Dir); err == nil && m.TaskPGID > 0 {
			_ = syscall.Kill(-m.TaskPGID, syscall.SIGKILL) // also background leftovers
			_, _ = Wait(r.Dir, 10*time.Millisecond)
		}
	})
	return r
}

func (e *env) wait(r *Run) *Meta {
	e.t.Helper()
	done := make(chan *Meta, 1)
	go func() {
		m, err := Wait(r.Dir, 20*time.Millisecond)
		if err != nil {
			e.t.Error(err)
		}
		done <- m
	}()
	select {
	case m := <-done:
		return m
	case <-time.After(20 * time.Second):
		e.t.Fatalf("run did not finish; supervisor log:\n%s", readFile(e.t, filepath.Join(r.Dir, SupervisorFile)))
		return nil
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, _ := os.ReadFile(path)
	return string(b)
}

func readConsole(t *testing.T, r *Run) []consoleRecord {
	t.Helper()
	f, err := os.Open(filepath.Join(r.Dir, ConsoleFile))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var recs []consoleRecord
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var rec consoleRecord
		if err := json.Unmarshal(sc.Bytes(), &rec); err != nil {
			t.Fatalf("bad console line %q: %v", sc.Text(), err)
		}
		recs = append(recs, rec)
	}
	return recs
}

func consoleText(t *testing.T, r *Run, stream string) string {
	var lines []string
	for _, rec := range readConsole(t, r) {
		if rec.Stream == stream {
			lines = append(lines, rec.Body)
		}
	}
	return strings.Join(lines, "\n")
}

func checkState(t *testing.T, m *Meta, state State, code int) {
	t.Helper()
	if m.State != state {
		t.Errorf("state = %s (%s), want %s", m.State, m.Error, state)
	}
	if code >= 0 && (m.ExitCode == nil || *m.ExitCode != code) {
		got := "nil"
		if m.ExitCode != nil {
			got = fmt.Sprint(*m.ExitCode)
		}
		t.Errorf("exit code = %s, want %d", got, code)
	}
}

func TestSuccess(t *testing.T) {
	e := newEnv(t)
	tk := e.task("report", `
echo "to stdout"
echo "to stderr" >&2
printf 'no newline'
echo '{"body":"structured"}' >> "$ADMINGUI_LOG_FILE"
echo report > "$ADMINGUI_ARTIFACT_DIR/report.txt"
pwd > "$ADMINGUI_RUN_DIR/pwd"
`)
	r := e.start(tk, nil)
	m := e.wait(r)
	checkState(t, m, StateSuccess, 0)
	if m.StartedAt == nil || m.EndedAt == nil || m.Supervisor == nil || m.TaskPGID == 0 || m.Duration(time.Now()) <= 0 {
		t.Errorf("incomplete meta: %+v", m)
	}
	if got := consoleText(t, r, "stdout"); got != "to stdout\nno newline" {
		t.Errorf("stdout = %q", got)
	}
	if got := consoleText(t, r, "stderr"); got != "to stderr" {
		t.Errorf("stderr = %q", got)
	}
	if got := readFile(t, filepath.Join(r.Dir, LogFile)); got != "{\"body\":\"structured\"}\n" {
		t.Errorf("log file = %q", got)
	}
	if got := strings.TrimSpace(readFile(t, filepath.Join(r.Dir, "pwd"))); got != tk.Workdir {
		t.Errorf("workdir = %q, want %q", got, tk.Workdir)
	}
	if _, err := os.Stat(filepath.Join(m.ArtifactDir, "report.txt")); err != nil {
		t.Errorf("artifact missing: %v", err)
	}
	if !strings.HasPrefix(m.ArtifactDir, filepath.Join(e.proj.ArtifactDir, "report")+"/") || !strings.HasSuffix(m.ArtifactDir, r.ID.Short()) {
		t.Errorf("artifact dir = %s", m.ArtifactDir)
	}
	if r.Dir != e.proj.RunDir("report", r.ID.String()) {
		t.Errorf("run dir = %s", r.Dir)
	}
}

func TestFailureRemovesEmptyArtifactDir(t *testing.T) {
	e := newEnv(t)
	r := e.start(e.task("fail", "exit 3"), nil)
	m := e.wait(r)
	checkState(t, m, StateFailed, 3)
	if _, err := os.Stat(m.ArtifactDir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("empty artifact dir was not removed: %v", err)
	}
}

func TestEnvironmentPrecedence(t *testing.T) {
	e := newEnv(t)
	envFile := filepath.Join(t.TempDir(), "billing.env")
	if err := os.WriteFile(envFile, []byte(`
PLAIN=not-exported-in-the-file
export SECRET="$(echo s3cret)"
export A=envfile B=envfile C=envfile D=envfile
export PROJDIR=/somewhere/else
greet() { echo "hello from the env file"; }
`), 0o600); err != nil {
		t.Fatal(err)
	}

	e.proj.EnvironmentFile = envFile
	e.proj.Env = []project.EnvVar{{Name: "B", Value: "settings"}, {Name: "C", Value: "settings"}, {Name: "D", Value: "settings"}}
	tk := e.task("env", `
greet
echo "A=$A B=$B C=$C D=$D"
echo "PLAIN=$PLAIN SECRET=$SECRET INHERITED=$INHERITED PROJDIR=$PROJDIR"
echo "TOKEN=$TOKEN"
echo "AG=$(env | grep -c '^__AG_') REASSERT=${ADMINGUI_REASSERT-unset}"
bash -c 'echo "child sees PLAIN=$PLAIN"'
echo "RUN=$ADMINGUI_RUN_ID TASK=$ADMINGUI_TASK PROJECT=$ADMINGUI_PROJECT"
echo "TP=$TRACEPARENT"
echo "SVC=$OTEL_SERVICE_NAME"
`)
	tk.Env = []project.EnvVar{{Name: "C", Value: "task"}, {Name: "D", Value: "task"}}
	tk.Parameters = []params.Definition{
		{Name: "D", Type: params.TypeString},
		{Name: "TOKEN", Type: params.TypeSecret},
	}
	r := e.start(tk, map[string]string{"D": "param", "TOKEN": "hunter2"})
	m := e.wait(r)
	checkState(t, m, StateSuccess, 0)

	out := consoleText(t, r, "stdout")
	for _, want := range []string{
		"hello from the env file",
		"A=envfile B=settings C=task D=param",
		"PLAIN=not-exported-in-the-file SECRET=s3cret INHERITED=from-parent PROJDIR=" + e.proj.ProjDir,
		"TOKEN=hunter2",
		"AG=0 REASSERT=unset",
		"child sees PLAIN=not-exported-in-the-file",
		fmt.Sprintf("RUN=%s TASK=env PROJECT=billing", r.ID),
		"TP=00-" + r.ID.TraceID() + "-",
		"SVC=billing/env",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout lacks %q:\n%s", want, out)
		}
	}
	if errOut := consoleText(t, r, "stderr"); !strings.Contains(errOut, "changed PROJDIR to '/somewhere/else'") {
		t.Errorf("no PROJDIR warning on stderr: %q", errOut)
	}
	if m.Parameters["TOKEN"] != RedactedValue || m.Parameters["D"] != "param" {
		t.Errorf("recorded parameters = %v", m.Parameters)
	}
	if strings.Contains(readFile(t, filepath.Join(r.Dir, MetaFile)), "hunter2") {
		t.Error("the secret was written to run.json")
	}
}

func TestProjectSecretsBecomeTaskEnvironment(t *testing.T) {
	e := newEnv(t)
	e.starter.Secrets = testSecrets{"api-token": "from-keyring"}
	e.proj.Secrets = []project.SecretVar{{Name: "API_TOKEN", Key: "api-token"}}
	r := e.start(e.task("secret", `echo "token=$API_TOKEN"`), nil)
	checkState(t, e.wait(r), StateSuccess, 0)
	if got := consoleText(t, r, "stdout"); got != "token=from-keyring" {
		t.Errorf("stdout = %q", got)
	}
}

func TestOtherShell(t *testing.T) {
	e := newEnv(t)
	tk := e.task("sh", `echo "A=$A"; echo "$0"`)
	tk.Shell = "/bin/sh"
	tk.Env = []project.EnvVar{{Name: "A", Value: "1"}}
	r := e.start(tk, nil)
	checkState(t, e.wait(r), StateSuccess, 0)
	if got := consoleText(t, r, "stdout"); got != "A=1\n/bin/sh" {
		t.Errorf("stdout = %q", got)
	}
}

func TestUnreadableEnvFile(t *testing.T) {
	e := newEnv(t)
	e.proj.EnvironmentFile = filepath.Join(t.TempDir(), "missing.env")
	r := e.start(e.task("t", "echo should not run"), nil)
	m := e.wait(r)
	checkState(t, m, StateFailed, exitLauncherFailed)
	if consoleText(t, r, "stdout") != "" || !strings.Contains(m.Error, "launcher") {
		t.Errorf("error = %q, stdout = %q", m.Error, consoleText(t, r, "stdout"))
	}
}

func TestTimeout(t *testing.T) {
	e := newEnv(t)
	tk := e.task("slow", "sleep 30")
	tk.Timeout = 300 * time.Millisecond
	start := time.Now()
	r := e.start(tk, nil)
	m := e.wait(r)
	checkState(t, m, StateFailed, 128+int(syscall.SIGTERM))
	if !strings.Contains(m.Error, "timed out after 300ms") || time.Since(start) > 5*time.Second {
		t.Errorf("error = %q after %s", m.Error, time.Since(start))
	}
}

func TestCancel(t *testing.T) {
	e := newEnv(t)
	r := e.start(e.task("long", "sleep 30"), nil)
	if m, _ := ReadMeta(r.Dir); m.State != StateRunning {
		t.Fatalf("state after Start = %s", m.State)
	}
	if err := Cancel(r.Dir); err != nil {
		t.Fatal(err)
	}
	m := e.wait(r)
	checkState(t, m, StateCancelled, -1)
	if err := Cancel(r.Dir); err == nil {
		t.Error("cancelling an ended run should fail")
	}
}

func TestKillAfterGrace(t *testing.T) {
	e := newEnv(t)
	r := e.start(e.task("stubborn", "trap '' TERM; sleep 30"), nil)
	if err := Cancel(r.Dir); err != nil {
		t.Fatal(err)
	}
	m := e.wait(r)
	checkState(t, m, StateCancelled, 128+int(syscall.SIGKILL))
	if notes := consoleText(t, r, "admingui"); !strings.Contains(notes, "killing it") {
		t.Errorf("admingui notes = %q", notes)
	}
}

// Background processes are stopped when the task ends, including ones that left the
// process group (setsid) or were orphaned (double fork), and ones that ignore SIGTERM.
func TestLeftoversAreStopped(t *testing.T) {
	e := newEnv(t)
	start := time.Now()
	r := e.start(e.task("bg", `
d=$ADMINGUI_ARTIFACT_DIR
sleep 300 & echo $! >"$d/plain"
setsid sleep 301 </dev/null >/dev/null 2>&1 & echo $! >"$d/setsid"
( ( sleep 302 & echo $! >"$d/orphan" ) & )
bash -c 'trap "" TERM; echo $$ >"$1/stubborn"; while :; do sleep 0.1; done' x "$d" &
sleep 0.3
echo done`), nil)
	m := e.wait(r)
	checkState(t, m, StateSuccess, 0)
	// Grace is 500 ms: SIGTERM, then SIGKILL for the stubborn one.
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("took %s", d)
	}
	for _, name := range []string{"plain", "setsid", "orphan", "stubborn"} {
		b, err := os.ReadFile(filepath.Join(m.ArtifactDir, name))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
		if pid <= 0 {
			t.Errorf("%s: bad pid %q", name, b)
			continue
		}
		if err := syscall.Kill(pid, 0); err == nil {
			t.Errorf("%s (pid %d) is still running", name, pid)
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	}
	notes := consoleText(t, r, "admingui")
	if !strings.Contains(notes, "background processes running") || !strings.Contains(notes, "killing them") {
		t.Errorf("notes = %q", notes)
	}
}

// A task without leftovers ends without notes and without delay.
func TestNoLeftovers(t *testing.T) {
	e := newEnv(t)
	start := time.Now()
	r := e.start(e.task("clean", "sleep 0.1; echo done"), nil)
	checkState(t, e.wait(r), StateSuccess, 0)
	if notes := consoleText(t, r, "admingui"); notes != "" {
		t.Errorf("notes = %q", notes)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("took %s", d)
	}
}

func TestConcurrency(t *testing.T) {
	e := newEnv(t)
	tk := e.task("single", "sleep 30")
	r := e.start(tk, nil)
	if _, err := e.starter.Start(Request{Project: e.proj, Task: tk}); !errors.Is(err, ErrAlreadyRunning) {
		t.Errorf("second start: got %v, want ErrAlreadyRunning", err)
	}
	tk.Concurrency = task.ConcurrencyParallel
	e.start(tk, nil)

	runs, err := ListRuns(filepath.Join(e.proj.CacheDir, "single"))
	if err != nil || len(runs) != 2 || runs[0].RunID <= runs[1].RunID {
		t.Errorf("ListRuns = %v, %v (want 2, newest first)", runs, err)
	}
	_ = Cancel(r.Dir)
}

func TestInvalidParametersStartNothing(t *testing.T) {
	e := newEnv(t)
	tk := e.task("p", "true")
	tk.Parameters = []params.Definition{{Name: "N", Type: params.TypeInt, Required: true}}
	_, err := e.starter.Start(Request{Project: e.proj, Task: tk, Params: map[string]string{"N": "x"}})
	var ve *params.ValueError
	if !errors.As(err, &ve) {
		t.Fatalf("got %v", err)
	}
	if _, err := os.Stat(filepath.Join(e.proj.CacheDir, "p")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a run directory was created")
	}
}

func TestLost(t *testing.T) {
	dir := t.TempDir()
	// A finished process: its PID no longer belongs to it.
	cmd := exec.Command("true")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	started := time.Now().UTC()
	m := &Meta{SchemaVersion: 1, RunID: "x", State: StateRunning, CreatedAt: started, StartedAt: &started,
		Supervisor: &Process{PID: cmd.Process.Pid, StartTicks: 1}}
	if err := writeMeta(dir, m); err != nil {
		t.Fatal(err)
	}
	got, err := Inspect(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != StateLost || got.EndedAt == nil || !strings.Contains(got.Error, "disappeared") {
		t.Errorf("got %+v", got)
	}
	if again, _ := ReadMeta(dir); again.State != StateLost {
		t.Error("LOST was not written to run.json")
	}

	// QUEUED for too long without a supervisor.
	m = &Meta{SchemaVersion: 1, RunID: "y", State: StateQueued, CreatedAt: time.Now().Add(-2 * queuedTimeout)}
	if err := writeMeta(dir, m); err != nil {
		t.Fatal(err)
	}
	if got, _ := Inspect(dir); got.State != StateLost || got.Error != "the supervisor never started" {
		t.Errorf("got %+v", got)
	}

	// The current process is alive.
	self, err := currentProcess()
	if err != nil || !self.Alive() {
		t.Errorf("current process not alive: %v %v", self, err)
	}
}

func TestSuperviseRefusesStartedRun(t *testing.T) {
	dir := t.TempDir()
	if err := writeMeta(dir, &Meta{SchemaVersion: 1, RunID: "x", State: StateSuccess}); err != nil {
		t.Fatal(err)
	}
	if err := Supervise(dir); err == nil {
		t.Error("supervising an ended run should fail")
	}
}
