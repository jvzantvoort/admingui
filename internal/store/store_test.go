package store

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jvzantvoort/admingui/internal/project"
	"github.com/jvzantvoort/admingui/internal/runner"
)

func openStore(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func newProject(t *testing.T, name string) *project.Project {
	t.Helper()
	root := t.TempDir()
	return &project.Project{Name: name, ProjDir: root + "/proj", ArtifactDir: root + "/artifacts", CacheDir: root + "/cache"}
}

var base = time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)

// makeRun writes a run directory with run.json, created i minutes after base.
func makeRun(t *testing.T, p *project.Project, task string, i int, state runner.State, mutate ...func(*runner.Meta)) *runner.Meta {
	t.Helper()
	created := base.Add(time.Duration(i) * time.Minute)
	id, err := runner.NewRunID(created)
	if err != nil {
		t.Fatal(err)
	}
	started := created.Add(time.Second)
	m := &runner.Meta{
		SchemaVersion: 1, RunID: id.String(), Project: p.Name, Task: task, State: state,
		CreatedAt: created, StartedAt: &started, Parameters: map[string]string{"N": fmt.Sprint(i)},
		ArtifactDir: filepath.Join(p.ArtifactDir, task, id.Short()),
	}
	if state.Done() {
		ended := started.Add(time.Duration(i+1) * time.Second)
		code := 0
		if state != runner.StateSuccess {
			code = 1
		}
		m.EndedAt, m.ExitCode = &ended, &code
	} else {
		// A live supervisor: this test process.
		m.Supervisor = self(t)
	}
	for _, f := range mutate {
		f(m)
	}
	dir := p.RunDir(task, m.RunID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(m)
	if err := os.WriteFile(filepath.Join(dir, runner.MetaFile), b, 0o600); err != nil {
		t.Fatal(err)
	}
	return m
}

func self(t *testing.T) *runner.Process {
	t.Helper()
	b, err := os.ReadFile("/proc/self/stat")
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	fields := strings.Fields(s[strings.LastIndexByte(s, ')')+1:])
	var ticks uint64
	if _, err := fmt.Sscan(fields[19], &ticks); err != nil {
		t.Fatal(err)
	}
	return &runner.Process{PID: os.Getpid(), StartTicks: ticks}
}

func ids(runs []Run) string {
	var b []string
	for _, r := range runs {
		b = append(b, r.Parameters["N"])
	}
	return strings.Join(b, ",")
}

func TestOpenAndMigrate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "admingui.db")
	s := openStore(t, path)
	var v int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&v); err != nil || v != SchemaVersion() || v < 1 {
		t.Fatalf("user_version = %d, %v", v, err)
	}
	s.Close()
	openStore(t, path) // reopening is a no-op migration

	if _, err := s.db.Exec("SELECT 1"); err == nil {
		t.Error("closed store still usable")
	}
	s2 := openStore(t, path)
	if _, err := s2.db.Exec("PRAGMA user_version = 99"); err != nil {
		t.Fatal(err)
	}
	s2.Close()
	if _, err := Open(path); err == nil || !strings.Contains(err.Error(), "newer version") {
		t.Errorf("newer schema: got %v", err)
	}
}

func TestPutAndGet(t *testing.T) {
	s := openStore(t, filepath.Join(t.TempDir(), "db"))
	p := newProject(t, "billing")
	m := makeRun(t, p, "report", 3, runner.StateFailed, func(m *runner.Meta) { m.Error = "timed out after 30m" })
	if err := s.Put(m, "/runs/x"); err != nil {
		t.Fatal(err)
	}
	r, ok, err := s.Get(m.RunID)
	if err != nil || !ok {
		t.Fatalf("Get: %v %v", ok, err)
	}
	if r.Project != "billing" || r.Task != "report" || r.State != runner.StateFailed || *r.ExitCode != 1 ||
		r.Error != "timed out after 30m" || !r.CreatedAt.Equal(m.CreatedAt) || !r.EndedAt.Equal(*m.EndedAt) ||
		r.Duration != 4*time.Second || r.RunDir != "/runs/x" || r.Parameters["N"] != "3" || r.ArtifactDir != m.ArtifactDir {
		t.Errorf("got %+v", r)
	}

	// Update in place: a running run that has now ended.
	m2 := makeRun(t, p, "report", 4, runner.StateRunning)
	if err := s.Put(m2, "/runs/y"); err != nil {
		t.Fatal(err)
	}
	if r, _, _ := s.Get(m2.RunID); r.ExitCode != nil || r.EndedAt != nil || r.Duration != 0 {
		t.Errorf("running run: %+v", r)
	}
	ended := m2.StartedAt.Add(time.Minute)
	code := 0
	m2.State, m2.EndedAt, m2.ExitCode = runner.StateSuccess, &ended, &code
	if err := s.Put(m2, "/runs/y"); err != nil {
		t.Fatal(err)
	}
	if r, _, _ := s.Get(m2.RunID); r.State != runner.StateSuccess || r.Duration != time.Minute {
		t.Errorf("after update: %+v", r)
	}
	if _, ok, _ := s.Get("missing"); ok {
		t.Error("Get of a missing run succeeded")
	}
}

func TestQueries(t *testing.T) {
	s := openStore(t, filepath.Join(t.TempDir(), "db"))
	p := newProject(t, "billing")
	for i, st := range []runner.State{runner.StateSuccess, runner.StateFailed, runner.StateSuccess} {
		m := makeRun(t, p, "report", i, st)
		if err := s.Put(m, ""); err != nil {
			t.Fatal(err)
		}
	}
	for _, m := range []*runner.Meta{makeRun(t, p, "backup", 10, runner.StateRunning), makeRun(t, newProject(t, "other"), "report", 20, runner.StateQueued)} {
		if err := s.Put(m, ""); err != nil {
			t.Fatal(err)
		}
	}

	runs, err := s.Runs("billing", "report", 0)
	if err != nil || ids(runs) != "2,1,0" {
		t.Errorf("Runs = %s, %v", ids(runs), err)
	}
	if runs, _ := s.Runs("billing", "report", 2); ids(runs) != "2,1" {
		t.Errorf("Runs limit 2 = %s", ids(runs))
	}
	latest, err := s.Latest("billing")
	if err != nil || len(latest) != 2 || latest["report"].Parameters["N"] != "2" || latest["backup"].State != runner.StateRunning {
		t.Errorf("Latest = %v, %v", latest, err)
	}
	active, err := s.Active()
	if err != nil || ids(active) != "10,20" {
		t.Errorf("Active = %s, %v", ids(active), err)
	}
}

func TestSyncTask(t *testing.T) {
	s := openStore(t, filepath.Join(t.TempDir(), "db"))
	p := newProject(t, "billing")
	a := makeRun(t, p, "report", 1, runner.StateSuccess)
	b := makeRun(t, p, "report", 2, runner.StateFailed)

	// A run whose supervisor is gone: the sync marks it LOST.
	dead := exec.Command("true")
	if err := dead.Run(); err != nil {
		t.Fatal(err)
	}
	lost := makeRun(t, p, "report", 3, runner.StateRunning, func(m *runner.Meta) {
		m.Supervisor = &runner.Process{PID: dead.Process.Pid, StartTicks: 1}
	})
	// A run directory copied from another task is ignored.
	makeRun(t, p, "report", 4, runner.StateSuccess, func(m *runner.Meta) { m.Task = "elsewhere" })

	if err := s.SyncTask(p, "report"); err != nil {
		t.Fatal(err)
	}
	runs, _ := s.Runs("billing", "report", 0)
	if ids(runs) != "3,2,1" {
		t.Fatalf("after sync: %s", ids(runs))
	}
	if runs[0].State != runner.StateLost || runs[0].RunDir != p.RunDir("report", lost.RunID) {
		t.Errorf("lost run = %+v", runs[0])
	}

	if err := os.RemoveAll(p.RunDir("report", a.RunID)); err != nil {
		t.Fatal(err)
	}
	if err := s.SyncTask(p, "report"); err != nil {
		t.Fatal(err)
	}
	if runs, _ := s.Runs("billing", "report", 0); ids(runs) != "3,2" {
		t.Errorf("after removing a run dir: %s", ids(runs))
	}
	_ = b
}

func TestReindex(t *testing.T) {
	s := openStore(t, filepath.Join(t.TempDir(), "db"))
	p := newProject(t, "billing")
	gone := newProject(t, "removed")
	if err := s.Put(makeRun(t, gone, "x", 0, runner.StateSuccess), ""); err != nil {
		t.Fatal(err)
	}
	makeRun(t, p, "report", 1, runner.StateSuccess)
	makeRun(t, p, "report", 2, runner.StateSuccess)
	makeRun(t, p, "backup", 3, runner.StateFailed)
	if err := os.MkdirAll(filepath.Join(p.CacheDir, "empty-task"), 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := s.Reindex([]*project.Project{p, newProject(t, "no-cache-yet")})
	if err != nil {
		t.Fatal(err)
	}
	if st != (ReindexStats{Projects: 2, Tasks: 2, Runs: 3}) {
		t.Errorf("stats = %+v", st)
	}
	if runs, _ := s.Runs("removed", "x", 0); len(runs) != 0 {
		t.Error("rows of a project not given were kept")
	}
	if runs, _ := s.Runs("billing", "report", 0); ids(runs) != "2,1" {
		t.Errorf("report runs = %s", ids(runs))
	}
}

func TestPrune(t *testing.T) {
	s := openStore(t, filepath.Join(t.TempDir(), "db"))
	p := newProject(t, "billing")
	var metas []*runner.Meta
	for i := range 5 {
		metas = append(metas, makeRun(t, p, "report", i, runner.StateSuccess))
	}
	active := makeRun(t, p, "report", 0, runner.StateRunning, func(m *runner.Meta) { m.Parameters["N"] = "active" })
	art := metas[0].ArtifactDir
	if err := os.MkdirAll(art, 0o700); err != nil {
		t.Fatal(err)
	}

	if _, err := s.Prune(p, "report", 0, false); err == nil {
		t.Error("keep 0 accepted")
	}
	pruned, err := s.Prune(p, "report", 2, true)
	if err != nil || len(pruned) != 3 {
		t.Fatalf("dry run: %v, %v", pruned, err)
	}
	if _, err := os.Stat(p.RunDir("report", metas[0].RunID)); err != nil {
		t.Error("dry run removed a run dir")
	}

	pruned, err = s.Prune(p, "report", 2, false)
	if err != nil || len(pruned) != 3 {
		t.Fatalf("prune: %v, %v", pruned, err)
	}
	runs, _ := s.Runs("billing", "report", 0)
	if ids(runs) != "4,3,active" {
		t.Errorf("after prune: %s", ids(runs))
	}
	for i, m := range metas {
		_, err := os.Stat(p.RunDir("report", m.RunID))
		if exists := err == nil; exists != (i >= 3) {
			t.Errorf("run %d dir exists = %v", i, exists)
		}
	}
	if _, err := os.Stat(p.RunDir("report", active.RunID)); err != nil {
		t.Error("the active run was pruned")
	}
	if _, err := os.Stat(art); err != nil {
		t.Error("an artifact dir was removed")
	}
}

// The GUI and a CLI command may write at the same time.
func TestConcurrentWriters(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	p := newProject(t, "billing")
	stores := []*Store{openStore(t, path), openStore(t, path)}
	var wg sync.WaitGroup
	errs := make(chan error, 200)
	for w, s := range stores {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 50 {
				m := makeRun(t, p, fmt.Sprintf("task%d", w), i, runner.StateSuccess)
				if err := s.Put(m, ""); err != nil {
					errs <- err
				}
				if err := s.SyncTask(p, fmt.Sprintf("task%d", w)); err != nil {
					errs <- err
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	for w := range stores {
		if runs, _ := stores[0].Runs("billing", fmt.Sprintf("task%d", w), 0); len(runs) != 50 {
			t.Errorf("task%d: %d runs", w, len(runs))
		}
	}
}
