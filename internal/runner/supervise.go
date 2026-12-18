package runner

import (
	"bufio"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

//go:embed launcher.sh
var launcherScript string

// LauncherScript returns the embedded launcher, for documentation and tests.
func LauncherScript() string { return launcherScript }

// Exit codes the launcher uses for its own failures.
const exitLauncherFailed = 125

// drainWait is how long output is still read after the task and its leftovers have
// been stopped, for processes outside the task's tree that hold stdout/stderr.
const drainWait = 2 * time.Second

// consoleRecord is one line of console.jsonl.
type consoleRecord struct {
	Time   time.Time `json:"time"`
	Stream string    `json:"stream"` // stdout, stderr or admingui
	Body   string    `json:"body"`
}

// console writes console.jsonl; safe for concurrent use.
type console struct {
	mu sync.Mutex
	f  *os.File
}

func (c *console) write(stream, body string) {
	b, _ := json.Marshal(consoleRecord{Time: time.Now().UTC(), Stream: stream, Body: body})
	c.mu.Lock()
	defer c.mu.Unlock()
	_, _ = c.f.Write(append(b, '\n'))
}

func (c *console) notef(format string, args ...any) {
	c.write("admingui", fmt.Sprintf(format, args...))
}

// copyLines reads r line by line into the console. Very long lines are split.
func (c *console) copyLines(stream string, r io.Reader) {
	br := bufio.NewReaderSize(r, 64<<10)
	for {
		line, err := br.ReadSlice('\n')
		if len(line) > 0 {
			s := string(line)
			if n := len(s); s[n-1] == '\n' {
				s = s[:n-1]
				if n > 1 && s[n-2] == '\r' {
					s = s[:n-2]
				}
			}
			c.write(stream, s)
		}
		if err != nil && !errors.Is(err, bufio.ErrBufferFull) {
			return
		}
	}
}

// Supervise runs the task of a prepared run directory and records the outcome in
// run.json. It is the body of "admingui supervise --run-dir <dir>" and is meant to run
// in its own session. The task's environment is this process's environment.
func Supervise(runDir string) error {
	m, err := ReadMeta(runDir)
	if err != nil {
		return err
	}
	if m.State != StateQueued {
		return fmt.Errorf("run %s is %s, not %s", m.RunID, m.State, StateQueued)
	}
	self, err := currentProcess()
	if err != nil {
		return err
	}

	// Cancel requests arrive as SIGTERM; treat SIGINT and SIGHUP the same way.
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	defer signal.Stop(sigs)

	cf, err := os.OpenFile(filepath.Join(runDir, ConsoleFile), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer cf.Close()
	con := &console{f: cf}
	// Adopt the task's orphans, so that none outlive the run (leftovers.go).
	if err := becomeSubreaper(); err != nil {
		con.notef("cannot track background processes that leave the task's process group: %v", err)
	}

	finish := func(state State, exitCode *int, msg string) error {
		ended := time.Now().UTC()
		m.State, m.ExitCode, m.Error, m.EndedAt = state, exitCode, msg, &ended
		removeIfEmpty(m.ArtifactDir)
		return writeMeta(runDir, m)
	}

	outR, outW, err := os.Pipe()
	if err != nil {
		return err
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		return err
	}
	cmd := exec.Command("/bin/bash", "-c", launcherScript, "admingui-launcher")
	cmd.Dir = runDir // the launcher changes to the task's workdir
	cmd.Stdout, cmd.Stderr = outW, errW
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	started := time.Now().UTC()
	m.Supervisor, m.StartedAt = self, &started
	startErr := cmd.Start()
	outW.Close()
	errW.Close()
	if startErr != nil {
		outR.Close()
		errR.Close()
		m.StartedAt = nil
		con.notef("cannot start the task: %v", startErr)
		return finish(StateFailed, nil, "cannot start the task: "+startErr.Error())
	}
	m.State, m.TaskPGID = StateRunning, cmd.Process.Pid
	if err := writeMeta(runDir, m); err != nil {
		_ = syscall.Kill(-m.TaskPGID, syscall.SIGKILL)
		return err
	}

	var readers sync.WaitGroup
	readers.Add(2)
	go func() { defer readers.Done(); con.copyLines("stdout", outR) }()
	go func() { defer readers.Done(); con.copyLines("stderr", errR) }()

	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()

	var timeout <-chan time.Time
	if m.TimeoutMS > 0 {
		t := time.NewTimer(time.Duration(m.TimeoutMS) * time.Millisecond)
		defer t.Stop()
		timeout = t.C
	}
	var kill <-chan time.Time
	var reason State // set when admingui stops the task
	var reasonMsg string
	terminate := func() {
		_ = syscall.Kill(-m.TaskPGID, syscall.SIGTERM)
		kill = time.After(time.Duration(m.GraceMS) * time.Millisecond)
	}

loop:
	for {
		select {
		case <-exited: // the exit status is in cmd.ProcessState
			break loop
		case <-timeout:
			timeout = nil
			if reason == "" {
				reason = StateFailed
				reasonMsg = fmt.Sprintf("timed out after %s", time.Duration(m.TimeoutMS)*time.Millisecond)
				con.notef("%s; stopping the task", reasonMsg)
				terminate()
			}
		case s := <-sigs:
			if reason == "" {
				reason, reasonMsg = StateCancelled, "cancelled"
				con.notef("cancel requested (%s); stopping the task", s)
				terminate()
			}
		case <-kill:
			kill = nil
			con.notef("the task did not stop within %s; killing it", time.Duration(m.GraceMS)*time.Millisecond)
			_ = syscall.Kill(-m.TaskPGID, syscall.SIGKILL)
		}
	}

	// Stop what the task left running, then read what is left of the output. A process
	// that escaped (started through systemd-run, say) may still hold the pipes.
	stopLeftovers(con, self.PID, m.TaskPGID, time.Duration(m.GraceMS)*time.Millisecond)
	drained := make(chan struct{})
	go func() { readers.Wait(); close(drained) }()
	select {
	case <-drained:
	case <-time.After(drainWait):
		con.notef("output still open after the task and its background processes were stopped; no longer reading it")
		outR.Close()
		errR.Close()
		<-drained
	}

	code := exitCode(cmd.ProcessState)
	switch {
	case reason != "":
		return finish(reason, code, reasonMsg)
	case code != nil && *code == 0:
		return finish(StateSuccess, code, "")
	case code != nil && *code == exitLauncherFailed:
		return finish(StateFailed, code, "the launcher could not prepare the task (see console output)")
	default:
		return finish(StateFailed, code, "")
	}
}

// exitCode returns the shell-style exit status: the exit code, or 128+signal.
func exitCode(ps *os.ProcessState) *int {
	if ps == nil {
		return nil
	}
	code := ps.ExitCode()
	if ws, ok := ps.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		code = 128 + int(ws.Signal())
	}
	return &code
}

// removeIfEmpty removes the per-run artifact directory if the task wrote nothing to it.
func removeIfEmpty(dir string) {
	if dir == "" {
		return
	}
	if entries, err := os.ReadDir(dir); err == nil && len(entries) == 0 {
		_ = os.Remove(dir)
	}
}
