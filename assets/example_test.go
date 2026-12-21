package assets_test

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jvzantvoort/admingui/assets"
	"github.com/jvzantvoort/admingui/internal/aglog"
	"github.com/jvzantvoort/admingui/internal/runlog"
	"github.com/jvzantvoort/admingui/internal/runner"
	"github.com/jvzantvoort/admingui/internal/status"
	"github.com/jvzantvoort/admingui/internal/task"
	"github.com/jvzantvoort/admingui/internal/workspace"
	"github.com/jvzantvoort/admingui/internal/xdg"
)

const (
	superviseEnv = "ADMINGUI_TEST_SUPERVISE"
	aglogEnv     = "ADMINGUI_TEST_AGLOG"
)

// aglogPath runs this test binary as aglog: tasks get it as $ADMINGUI_AGLOG.
var aglogPath string

// TestMain lets the test binary act as the run supervisor and as aglog.
func TestMain(m *testing.M) {
	if os.Getenv(aglogEnv) == "1" {
		os.Exit(aglog.Main(os.Args[1:], aglog.EnvFromOS()))
	}
	if os.Getenv(superviseEnv) == "1" {
		for i, a := range os.Args {
			if a == "--run-dir" && i+1 < len(os.Args) {
				if err := runner.Supervise(os.Args[i+1]); err != nil {
					fmt.Fprintln(os.Stderr, "supervise:", err)
					os.Exit(1)
				}
				os.Exit(0)
			}
		}
		os.Exit(2)
	}
	dir, err := os.MkdirTemp("", "aglog-test-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	aglogPath = filepath.Join(dir, "aglog")
	// With -race, the race runtime sleeps a second at exit by default; aglog runs often.
	// With -cover, a test binary warns on exit when GOCOVERDIR is not set: give it a
	// throwaway directory (internal/aglog has its own tests).
	cover := filepath.Join(dir, "cover")
	if err := os.Mkdir(cover, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	script := "#!/bin/sh\nGORACE=\"${GORACE:+$GORACE }atexit_sleep_ms=0\" GOCOVERDIR=\"${GOCOVERDIR:-" + cover + "}\" " +
		aglogEnv + "=1 exec '" + os.Args[0] + "' \"$@\"\n"
	if err := os.WriteFile(aglogPath, []byte(script), 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

type exampleEnv struct {
	t       *testing.T
	proj    *workspace.Project
	starter *runner.Starter
}

func newExample(t *testing.T) *exampleEnv {
	t.Helper()
	home := t.TempDir()
	dirs, err := xdg.ResolveFrom(func(k string) string {
		if k == "HOME" {
			return home
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := assets.WriteExample("hello", filepath.Join(dirs.Config, "hello")); err != nil {
		t.Fatal(err)
	}
	if err := assets.WriteExample("hello", filepath.Join(dirs.Config, "hello")); !errors.Is(err, assets.ErrExists) {
		t.Errorf("writing over an example: %v", err)
	}
	if err := assets.WriteExample("nope", filepath.Join(dirs.Config, "nope")); err == nil {
		t.Error("unknown example accepted")
	}
	ws, err := workspace.Load(dirs, map[string]string{"HOME": home}, func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	p, ok := ws.Project("hello")
	if !ok || p.Err != nil || len(p.TaskErrs) != 0 || len(p.Project.Warnings) != 0 {
		t.Fatalf("project: %+v", p)
	}
	for _, tk := range p.Tasks {
		if len(tk.Warnings) != 0 {
			t.Errorf("%s: %v", tk.ID, tk.Warnings)
		}
	}
	env := append(os.Environ(), superviseEnv+"=1")
	return &exampleEnv{t: t, proj: p, starter: &runner.Starter{
		Supervisor: []string{os.Args[0], "supervise"}, Environ: env, Grace: 2 * time.Second, Aglog: aglogPath}}
}

func (e *exampleEnv) start(id string, params map[string]string) (*task.Task, *runner.Run) {
	e.t.Helper()
	tk, ok := e.proj.Task(id)
	if !ok {
		var err error
		if tk, err = task.Load(e.proj.Project, id); err != nil {
			e.t.Fatal(err)
		}
	}
	r, err := e.starter.Start(runner.Request{Project: e.proj.Project, Task: tk, Params: params})
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() {
		if m, err := runner.ReadMeta(r.Dir); err == nil && m.TaskPGID > 0 {
			_ = syscall.Kill(-m.TaskPGID, syscall.SIGKILL)
		}
		_, _ = runner.Wait(r.Dir, 20*time.Millisecond)
	})
	return tk, r
}

func (e *exampleEnv) wait(r *runner.Run) *runner.Meta {
	e.t.Helper()
	m, err := runner.Wait(r.Dir, 20*time.Millisecond)
	if err != nil {
		e.t.Fatal(err)
	}
	return m
}

// stages checks status.json against the task's schema and returns "id=STATE" pairs.
func stages(t *testing.T, tk *task.Task, runDir string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(runDir, runner.StatusFile))
	if err != nil {
		t.Fatal(err)
	}
	if tk.StatusSchema != "" {
		if err := status.ValidateAgainstSchema(b, tk.StatusSchema); err != nil {
			t.Errorf("status.json: %v", err)
		}
	}
	st, err := status.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, s := range st.Stages {
		out = append(out, s.ID+"="+string(s.State))
	}
	return strings.Join(out, " ")
}

func logText(t *testing.T, r *runner.Run) string {
	t.Helper()
	id, _ := runner.ParseRunID(filepath.Base(r.Dir))
	recs, err := runlog.ReadAll(r.Dir, id.TraceID())
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, rec := range recs {
		fmt.Fprintf(&b, "%s [%s] %s %v\n", rec.Severity.Class(), rec.Stage, rec.Body, rec.Attributes)
	}
	return b.String()
}

func TestExampleGreet(t *testing.T) {
	e := newExample(t)
	tk, r := e.start("greet", map[string]string{"WHO": "Ada", "LANGUAGE": "dutch", "TIMES": "2"})
	if tk.StatusSchema == "" {
		t.Error("greet has no status schema")
	}
	m := e.wait(r)
	if m.State != runner.StateSuccess {
		t.Fatalf("state %s, exit %v, error %q\n%s", m.State, m.ExitCode, m.Error, logText(t, r))
	}
	if got := stages(t, tk, r.Dir); got != "prepare=SUCCESS greet=SUCCESS archive=SUCCESS" {
		t.Errorf("stages: %s", got)
	}
	greeting, err := os.ReadFile(filepath.Join(m.ArtifactDir, "greeting.txt"))
	if err != nil || string(greeting) != "Hallo, Ada! (1)\nHallo, Ada! (2)\n" {
		t.Errorf("greeting.txt = %q, %v", greeting, err)
	}
	if _, err := os.Stat(filepath.Join(m.ArtifactDir, "greeting.tar.gz")); err != nil {
		t.Error(err)
	}
	logs := logText(t, r)
	for _, want := range []string{"INFO [prepare] Greeting Ada in dutch", "style:friendly", "console output"} {
		if !strings.Contains(logs, want) {
			t.Errorf("log lacks %q:\n%s", want, logs)
		}
	}

	_, r = e.start("greet", map[string]string{"SKIP_ARCHIVE": "true", "TIMES": "1"})
	if m := e.wait(r); m.State != runner.StateSuccess {
		t.Fatalf("skip archive: %s", m.State)
	}
	if got := stages(t, tk, r.Dir); got != "prepare=SUCCESS greet=SUCCESS archive=SKIPPED" {
		t.Errorf("stages: %s", got)
	}
	if !strings.Contains(logText(t, r), "WARN [greet] Greeting the whole world") {
		t.Error("no warning for the default name")
	}

	_, r = e.start("greet", map[string]string{"TIMES": "0"})
	if m := e.wait(r); m.State != runner.StateFailed || *m.ExitCode != 2 {
		t.Errorf("TIMES=0: %s %v", m.State, m.ExitCode)
	}
	if got := stages(t, tk, r.Dir); got != "prepare=FAILED greet=PENDING archive=PENDING" {
		t.Errorf("stages: %s", got)
	}
}

func TestExampleCountdown(t *testing.T) {
	e := newExample(t)
	tk, r := e.start("countdown", map[string]string{"SECONDS_LEFT": "3", "FAIL_AT": "2"})
	if m := e.wait(r); m.State != runner.StateFailed || *m.ExitCode != 3 {
		t.Errorf("fail at 2: %s %v\n%s", m.State, m.ExitCode, logText(t, r))
	}
	if got := stages(t, tk, r.Dir); got != "count=FAILED" {
		t.Errorf("stages: %s", got)
	}

	// Stop: the TERM trap runs at once, well within the grace period.
	_, r = e.start("countdown", map[string]string{"SECONDS_LEFT": "30"})
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(r.Dir, runner.StatusFile)); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no status.json")
		}
		time.Sleep(20 * time.Millisecond)
	}
	stopped := time.Now()
	if err := runner.Cancel(r.Dir); err != nil {
		t.Fatal(err)
	}
	m := e.wait(r)
	if m.State != runner.StateCancelled || time.Since(stopped) > 1500*time.Millisecond {
		t.Errorf("cancel: %s after %v", m.State, time.Since(stopped))
	}
	if got := stages(t, tk, r.Dir); got != "count=FAILED" {
		b, _ := os.ReadFile(filepath.Join(r.Dir, runner.StatusFile))
		t.Errorf("stages: %s\n%s\n%s", got, b, logText(t, r))
	}
	if !strings.Contains(logText(t, r), "Stopped with") {
		t.Error("the TERM trap did not log")
	}
}

func TestExamplePythonCommand(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not installed")
	}
	e := newExample(t)
	tk, r := e.start("python-command", map[string]string{
		"COMMAND": `sh -c 'echo "out one"; echo "err one" >&2; echo "out two"'`, "VERBOSE": "true"})
	m := e.wait(r)
	if m.State != runner.StateSuccess {
		t.Fatalf("state %s, exit %v, error %q\n%s", m.State, m.ExitCode, m.Error, logText(t, r))
	}
	if got := stages(t, tk, r.Dir); got != "prepare=SUCCESS run=SUCCESS report=SUCCESS" {
		t.Errorf("stages: %s", got)
	}
	logs := logText(t, r)
	for _, want := range []string{
		"INFO [prepare] Running sh map[argv:[sh -c",
		"DEBUG [prepare] Python 3.",
		"INFO [run] out one map[logger:python-command stream:stdout]",
		"WARN [run] err one map[logger:python-command stream:stderr]",
		"INFO [run] out two",
		"INFO [report] sh printed 3 lines",
		"stdout.lines:2",
		"WARN [report] 1 line was printed on stderr",
	} {
		if !strings.Contains(logs, want) {
			t.Errorf("log lacks %q:\n%s", want, logs)
		}
	}
	if strings.Contains(logs, "console") || strings.Contains(logs, "Traceback") {
		t.Errorf("unexpected console output:\n%s", logs)
	}
	out, err := os.ReadFile(filepath.Join(m.ArtifactDir, "output.log"))
	if err != nil || len(strings.Split(strings.TrimSpace(string(out)), "\n")) != 3 {
		t.Errorf("output.log = %q, %v", out, err)
	}
	b, _ := os.ReadFile(filepath.Join(r.Dir, runner.StatusFile))
	if st, err := status.Parse(b); err != nil || st.Message != "sh: 3 lines of output" ||
		st.Progress == nil || *st.Progress != 1 {
		t.Errorf("status.json: %s, %v", b, err)
	}

	// The command fails: its exit status is the run's.
	_, r = e.start("python-command", map[string]string{"COMMAND": "sh -c 'exit 3'"})
	if m := e.wait(r); m.State != runner.StateFailed || *m.ExitCode != 3 {
		t.Errorf("exit 3: %s %v\n%s", m.State, m.ExitCode, logText(t, r))
	}
	if got := stages(t, tk, r.Dir); got != "prepare=SUCCESS run=FAILED report=SKIPPED" {
		t.Errorf("stages: %s", got)
	}
	if !strings.Contains(logText(t, r), "ERROR [run] sh failed with exit status 3") {
		t.Errorf("no error record:\n%s", logText(t, r))
	}

	// Unusable commands fail in prepare (2) or run (127), with a FATAL record.
	for cmd, want := range map[string]string{
		"'unterminated":      "prepare=FAILED run=PENDING report=PENDING 2",
		"/no/such/command x": "prepare=SUCCESS run=FAILED report=PENDING 127",
	} {
		_, r = e.start("python-command", map[string]string{"COMMAND": cmd})
		m := e.wait(r)
		if got := fmt.Sprintf("%s %d", stages(t, tk, r.Dir), *m.ExitCode); got != want {
			t.Errorf("%s: got %s, want %s\n%s", cmd, got, want, logText(t, r))
		}
		if !strings.Contains(logText(t, r), "FATAL") {
			t.Errorf("%s: no FATAL record:\n%s", cmd, logText(t, r))
		}
	}

	// Stop: SIGTERM raises Stopped; the stage ends FAILED and the run CANCELLED.
	_, r = e.start("python-command", map[string]string{"COMMAND": "sh -c 'echo started; sleep 30'"})
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(logText(t, r), "INFO [run] started") { // the command's output
		if time.Now().After(deadline) {
			t.Fatalf("the command did not start:\n%s", logText(t, r))
		}
		time.Sleep(20 * time.Millisecond)
	}
	stopped := time.Now()
	if err := runner.Cancel(r.Dir); err != nil {
		t.Fatal(err)
	}
	m = e.wait(r)
	if m.State != runner.StateCancelled || time.Since(stopped) > 1500*time.Millisecond {
		t.Errorf("cancel: %s after %v", m.State, time.Since(stopped))
	}
	if got := stages(t, tk, r.Dir); got != "prepare=SUCCESS run=FAILED report=PENDING" {
		t.Errorf("stages: %s", got)
	}
	if !strings.Contains(logText(t, r), "WARN [run] Stopped") {
		t.Errorf("no Stopped record:\n%s", logText(t, r))
	}

	// Stop at any moment, also while a stage starts or a log line is written: no stage
	// is left RUNNING.
	for i := 0; i < 8; i++ {
		_, r = e.start("python-command", map[string]string{"COMMAND": "sleep 30"})
		time.Sleep(time.Duration(i) * 15 * time.Millisecond)
		if err := runner.Cancel(r.Dir); err != nil {
			t.Fatal(err)
		}
		if m := e.wait(r); m.State != runner.StateCancelled {
			t.Errorf("stop after %d ms: %s", i*15, m.State)
		}
		if _, err := os.Stat(filepath.Join(r.Dir, runner.StatusFile)); err != nil {
			continue // stopped before the first status
		}
		if got := stages(t, tk, r.Dir); strings.Contains(got, "RUNNING") {
			t.Errorf("stop after %d ms: stages %s\n%s", i*15, got, logText(t, r))
		}
	}
}

func TestTaskTemplate(t *testing.T) {
	e := newExample(t)
	p := e.proj.Project
	dir := p.TaskDir("my-task")
	data := assets.TaskData{Project: p.Name, ID: "my-task", Name: "My task"}
	if err := assets.WriteTaskTemplate(dir, data); err != nil {
		t.Fatal(err)
	}
	if err := assets.WriteTaskTemplate(dir, data); !errors.Is(err, assets.ErrExists) {
		t.Errorf("writing over a task: %v", err)
	}
	if fi, err := os.Stat(filepath.Join(dir, "run.sh")); err != nil || fi.Mode().Perm()&0o100 == 0 {
		t.Errorf("run.sh is not executable: %v", err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "run.sh"))
	if !strings.Contains(string(b), "# My task (hello/my-task)") {
		t.Errorf("run.sh not filled in:\n%s", b)
	}
	tk, r := e.start("my-task", nil)
	if tk.Name != "My task" || len(tk.Warnings) != 0 {
		t.Errorf("task: %+v", tk)
	}
	m := e.wait(r)
	if m.State != runner.StateSuccess {
		t.Fatalf("template run: %s\n%s", m.State, logText(t, r))
	}
	if got := stages(t, tk, r.Dir); got != "prepare=SUCCESS work=SUCCESS" {
		t.Errorf("stages: %s", got)
	}
	if b, err := os.ReadFile(filepath.Join(m.ArtifactDir, "result.txt")); err != nil || string(b) != "done: world\n" {
		t.Errorf("result.txt = %q, %v", b, err)
	}
}
