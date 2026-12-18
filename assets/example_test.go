package assets_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jvzantvoort/admingui/assets"
	"github.com/jvzantvoort/admingui/internal/runlog"
	"github.com/jvzantvoort/admingui/internal/runner"
	"github.com/jvzantvoort/admingui/internal/status"
	"github.com/jvzantvoort/admingui/internal/task"
	"github.com/jvzantvoort/admingui/internal/workspace"
	"github.com/jvzantvoort/admingui/internal/xdg"
)

const superviseEnv = "ADMINGUI_TEST_SUPERVISE"

// TestMain lets the test binary act as the run supervisor.
func TestMain(m *testing.M) {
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
	os.Exit(m.Run())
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
		Supervisor: []string{os.Args[0], "supervise"}, Environ: env, Grace: 2 * time.Second}}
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
		t.Errorf("stages: %s", got)
	}
	if !strings.Contains(logText(t, r), "Stopped with") {
		t.Error("the TERM trap did not log")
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
