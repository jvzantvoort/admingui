package runner

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// File names in a run directory.
const (
	MetaFile       = "run.json"
	LogFile        = "logging.jsonl"
	ConsoleFile    = "console.jsonl"
	StatusFile     = "status.json"
	SupervisorFile = "supervisor.log"
	LibFile        = "admingui.sh" // the helper library, for $ADMINGUI_LIB
)

// State is the overall state of a run (docs/DESIGN.md section 7.4).
type State string

// Run states.
const (
	StateQueued    State = "QUEUED"
	StateRunning   State = "RUNNING"
	StateSuccess   State = "SUCCESS"
	StateFailed    State = "FAILED"
	StateCancelled State = "CANCELLED"
	StateLost      State = "LOST"
)

// Done reports whether the state is final.
func (s State) Done() bool { return s != StateQueued && s != StateRunning }

// Process identifies a process across PID reuse: the PID plus its start time in clock
// ticks since boot (field 22 of /proc/<pid>/stat).
type Process struct {
	PID        int    `json:"pid"`
	StartTicks uint64 `json:"start_ticks"`
}

// Meta is the content of run.json. It holds no secrets: sensitive parameter values are
// redacted.
type Meta struct {
	SchemaVersion int               `json:"schema_version"`
	RunID         string            `json:"run_id"`
	Project       string            `json:"project"`
	Task          string            `json:"task"`
	State         State             `json:"state"`
	ExitCode      *int              `json:"exit_code"`
	Error         string            `json:"error,omitempty"`
	CreatedAt     time.Time         `json:"created_at"`
	StartedAt     *time.Time        `json:"started_at,omitempty"`
	EndedAt       *time.Time        `json:"ended_at,omitempty"`
	Parameters    map[string]string `json:"parameters,omitempty"`
	ArtifactDir   string            `json:"artifact_dir"`
	Shell         string            `json:"shell"`
	Command       string            `json:"command"`
	Workdir       string            `json:"workdir"`
	TimeoutMS     int64             `json:"timeout_ms,omitempty"`
	GraceMS       int64             `json:"grace_ms"`
	Supervisor    *Process          `json:"supervisor,omitempty"`
	TaskPGID      int               `json:"task_pgid,omitempty"`
}

// Duration is the run time so far, or in total once the run has ended.
func (m *Meta) Duration(now time.Time) time.Duration {
	if m.StartedAt == nil {
		return 0
	}
	if m.EndedAt != nil {
		return m.EndedAt.Sub(*m.StartedAt)
	}
	return now.Sub(*m.StartedAt)
}

// RedactedValue replaces sensitive parameter values in run.json.
const RedactedValue = "(redacted)"

// ReadMeta reads run.json from a run directory.
func ReadMeta(runDir string) (*Meta, error) {
	b, err := os.ReadFile(filepath.Join(runDir, MetaFile))
	if err != nil {
		return nil, err
	}
	var m Meta
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("runner: %s: %w", filepath.Join(runDir, MetaFile), err)
	}
	return &m, nil
}

// writeMeta replaces run.json atomically.
func writeMeta(runDir string, m *Meta) error {
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(runDir, MetaFile), append(b, '\n'))
}

func writeFileAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// queuedTimeout is how long a run may stay QUEUED without a supervisor before it is LOST.
const queuedTimeout = time.Minute

// Inspect reads a run's metadata. A run that claims to be active but whose supervisor
// is gone, or never started, is marked LOST, and run.json is updated to say so.
func Inspect(runDir string) (*Meta, error) {
	m, err := ReadMeta(runDir)
	if err != nil {
		return nil, err
	}
	switch {
	case m.State.Done():
		return m, nil
	case m.Supervisor == nil:
		if time.Since(m.CreatedAt) < queuedTimeout {
			return m, nil
		}
	case m.Supervisor.Alive():
		return m, nil
	}
	// Re-read: the supervisor may have finished between the read and the check.
	if m, err = ReadMeta(runDir); err != nil || m.State.Done() {
		return m, err
	}
	now := time.Now().UTC()
	m.State = StateLost
	m.EndedAt = &now
	if m.Supervisor == nil {
		m.Error = "the supervisor never started"
	} else {
		m.Error = fmt.Sprintf("supervisor process %d disappeared", m.Supervisor.PID)
	}
	return m, writeMeta(runDir, m)
}

// ListRuns returns the runs of a task, newest first. taskCacheDir is
// PROJ_CACHE_DIR/<task>. Directories without a readable run.json are skipped.
func ListRuns(taskCacheDir string) ([]*Meta, error) {
	entries, err := os.ReadDir(taskCacheDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var runs []*Meta
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if _, err := ParseRunID(e.Name()); err != nil {
			continue
		}
		m, err := Inspect(filepath.Join(taskCacheDir, e.Name()))
		if err != nil {
			continue
		}
		runs = append(runs, m)
	}
	// UUIDv7 run IDs sort by creation time.
	slices.SortFunc(runs, func(a, b *Meta) int { return strings.Compare(b.RunID, a.RunID) })
	return runs, nil
}

// currentProcess describes the calling process.
func currentProcess() (*Process, error) {
	ticks, err := startTicks(os.Getpid())
	if err != nil {
		return nil, err
	}
	return &Process{PID: os.Getpid(), StartTicks: ticks}, nil
}

// Alive reports whether the process still exists and is the same process (not a new
// one that reused the PID).
func (p *Process) Alive() bool {
	ticks, err := startTicks(p.PID)
	return err == nil && ticks == p.StartTicks
}

// startTicks reads the start time of a process from /proc/<pid>/stat.
func startTicks(pid int) (uint64, error) {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0, err
	}
	// The command name (field 2) is in parentheses and may contain spaces or ')'.
	s := string(b)
	end := strings.LastIndexByte(s, ')')
	if end < 0 {
		return 0, errors.New("runner: malformed /proc stat")
	}
	fields := strings.Fields(s[end+1:]) // starts at field 3
	const startTimeField = 22
	if len(fields) < startTimeField-2 {
		return 0, errors.New("runner: malformed /proc stat")
	}
	if fields[0] == "Z" { // a zombie has exited
		return 0, errors.New("runner: process has exited")
	}
	return strconv.ParseUint(fields[startTimeField-3], 10, 64)
}
