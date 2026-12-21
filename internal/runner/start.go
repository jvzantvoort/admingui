package runner

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/jvzantvoort/admingui/assets"
	"github.com/jvzantvoort/admingui/internal/params"
	"github.com/jvzantvoort/admingui/internal/project"
	"github.com/jvzantvoort/admingui/internal/secrets"
	"github.com/jvzantvoort/admingui/internal/task"
)

// DefaultGrace is how long a task gets between SIGTERM and SIGKILL.
const DefaultGrace = 10 * time.Second

// Starter starts runs. The zero value is ready to use.
type Starter struct {
	// Supervisor is the command that supervises a run; "--run-dir <dir>" is appended.
	// Default: this executable with the "supervise" subcommand.
	Supervisor []string
	// Environ is the base environment for the task. Default: os.Environ().
	Environ []string
	// Grace is the time between SIGTERM and SIGKILL. Default: DefaultGrace.
	Grace time.Duration
	// Secrets supplies project secrets. When nil, configured secrets cause Start to fail.
	Secrets secrets.Store
	// Now returns the current time. Default: time.Now.
	Now func() time.Time
	// Aglog is the aglog executable tasks get as $ADMINGUI_AGLOG. Default: FindAglog().
	Aglog string
}

// FindAglog finds the aglog command: next to this executable (where make install
// and the packages put it), else on PATH. It returns "" when there is none; the
// helper library then logs to stderr and keeps no status.
func FindAglog() string {
	if exe, err := os.Executable(); err == nil {
		if real, err := filepath.EvalSymlinks(exe); err == nil {
			exe = real
		}
		p := filepath.Join(filepath.Dir(exe), "aglog")
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() && fi.Mode()&0o111 != 0 {
			return p
		}
	}
	if p, err := exec.LookPath("aglog"); err == nil {
		if abs, err := filepath.Abs(p); err == nil {
			return abs
		}
	}
	return ""
}

// Request asks for one run.
type Request struct {
	Project *project.Project
	Task    *task.Task
	Params  map[string]string // supplied values; defaults fill the rest
}

// Run is a started run.
type Run struct {
	ID  RunID
	Dir string
}

// ErrAlreadyRunning is returned when a task with concurrency single is already running.
var ErrAlreadyRunning = errors.New("the task is already running")

// startupWait is how long Start waits for the supervisor to report that it started.
const startupWait = 5 * time.Second

// Start validates the request, prepares the run directory and starts a detached
// supervisor. It returns once the supervisor has started the task, or has failed to.
func (s *Starter) Start(req Request) (*Run, error) {
	values, err := params.Resolve(req.Task.Parameters, req.Params)
	if err != nil {
		return nil, err
	}
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	grace := s.Grace
	if grace <= 0 {
		grace = DefaultGrace
	}

	taskCache := filepath.Join(req.Project.CacheDir, req.Task.ID)
	if err := os.MkdirAll(taskCache, 0o700); err != nil {
		return nil, err
	}
	unlock, err := lockDir(taskCache)
	if err != nil {
		return nil, err
	}
	defer unlock()
	if req.Task.Concurrency == task.ConcurrencySingle {
		runs, err := ListRuns(taskCache)
		if err != nil {
			return nil, err
		}
		for _, r := range runs {
			if !r.State.Done() {
				return nil, fmt.Errorf("%w (run %s)", ErrAlreadyRunning, r.RunID)
			}
		}
	}

	created := now().UTC()
	id, err := NewRunID(created)
	if err != nil {
		return nil, err
	}
	run := &Run{ID: id, Dir: req.Project.RunDir(req.Task.ID, id.String())}
	artDir := filepath.Join(req.Project.ArtifactDir, req.Task.ID, created.Local().Format("20060102-150405")+"-"+id.Short())
	for _, d := range []string{run.Dir, artDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, err
		}
	}
	// Create the log file so that it can be followed from the start.
	if err := os.WriteFile(filepath.Join(run.Dir, LogFile), nil, 0o600); err != nil {
		return nil, err
	}
	// Each run gets the helper library of the admingui that started it, so a task never
	// depends on an installed copy or on its version.
	if err := os.WriteFile(filepath.Join(run.Dir, LibFile), assets.Lib(), 0o644); err != nil {
		return nil, err
	}

	recorded := map[string]string{}
	for _, v := range values {
		if v.Sensitive {
			recorded[v.Name] = RedactedValue
		} else {
			recorded[v.Name] = v.Value
		}
	}
	meta := &Meta{
		SchemaVersion: 1,
		RunID:         id.String(),
		Project:       req.Project.Name,
		Task:          req.Task.ID,
		State:         StateQueued,
		CreatedAt:     created,
		Parameters:    recorded,
		ArtifactDir:   artDir,
		Shell:         req.Task.Shell,
		Command:       req.Task.Command,
		Workdir:       req.Task.Workdir,
		TimeoutMS:     req.Task.Timeout.Milliseconds(),
		GraceMS:       grace.Milliseconds(),
	}
	if err := writeMeta(run.Dir, meta); err != nil {
		return nil, err
	}

	base := s.Environ
	if base == nil {
		base = os.Environ()
	}
	aglog := s.Aglog
	if aglog == "" {
		aglog = FindAglog()
	}
	env, err := runEnv{run: id, dir: run.Dir, artDir: artDir, proj: req.Project, task: req.Task, params: values, secrets: s.Secrets, aglog: aglog}.environ(base)
	if err != nil {
		meta.State = StateFailed
		meta.Error = "preparing the task environment: " + err.Error()
		ended := now().UTC()
		meta.EndedAt = &ended
		_ = writeMeta(run.Dir, meta)
		return nil, err
	}
	if err := s.spawn(run.Dir, env); err != nil {
		meta.State, meta.Error = StateFailed, "starting the supervisor: "+err.Error()
		ended := now().UTC()
		meta.EndedAt = &ended
		_ = writeMeta(run.Dir, meta)
		return nil, err
	}

	// Wait until the supervisor has started the task (or failed to), so that the caller
	// sees an active run and immediate failures.
	deadline := time.Now().Add(startupWait)
	for time.Now().Before(deadline) {
		if m, err := ReadMeta(run.Dir); err == nil && m.State != StateQueued {
			return run, nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	return run, nil
}

// spawn starts the supervisor in a new session, detached from the caller's terminal.
func (s *Starter) spawn(runDir string, env []string) error {
	argv := s.Supervisor
	if len(argv) == 0 {
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		argv = []string{exe, "supervise"}
	}
	argv = append(append([]string(nil), argv...), "--run-dir", runDir)

	logf, err := os.OpenFile(filepath.Join(runDir, SupervisorFile), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer logf.Close()
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Env = env
	cmd.Dir = runDir
	cmd.Stdout, cmd.Stderr = logf, logf // stdin stays /dev/null
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait() //nolint:errcheck // reap the supervisor when it ends; its result is in run.json
	return nil
}

// lockDir takes an exclusive lock on dir/.lock until the returned function is called.
func lockDir(dir string) (func(), error) {
	f, err := os.OpenFile(filepath.Join(dir, ".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return nil, err
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	}, nil
}

// Cancel asks a run's supervisor to stop the task. It returns once the request has been
// sent; the run ends as CANCELLED after the task has exited.
func Cancel(runDir string) error {
	m, err := Inspect(runDir)
	if err != nil {
		return err
	}
	if m.State.Done() {
		return fmt.Errorf("run %s has already ended (%s)", m.RunID, m.State)
	}
	if m.Supervisor == nil {
		return fmt.Errorf("run %s has not started yet", m.RunID)
	}
	return syscall.Kill(m.Supervisor.PID, syscall.SIGTERM)
}

// Wait polls a run until it has ended and returns its final metadata.
func Wait(runDir string, poll time.Duration) (*Meta, error) {
	for {
		m, err := Inspect(runDir)
		if err != nil || m.State.Done() {
			return m, err
		}
		time.Sleep(poll)
	}
}
