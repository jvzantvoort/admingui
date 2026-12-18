// Package status reads the stage status a task writes to status.json and turns it into
// what the Status tab shows (docs/DESIGN.md section 9).
package status

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"time"

	"github.com/jvzantvoort/admingui/internal/task"
	"github.com/jvzantvoort/admingui/internal/watch"
)

// State is a stage state.
type State string

// Stage states.
const (
	Pending State = "PENDING"
	Running State = "RUNNING"
	Failed  State = "FAILED"
	Success State = "SUCCESS"
	Unknown State = "UNKNOWN"
	Skipped State = "SKIPPED"
)

func (s State) valid() bool {
	switch s {
	case Pending, Running, Failed, Success, Unknown, Skipped:
		return true
	}
	return false
}

// Stage is one stage in status.json.
type Stage struct {
	ID        string     `json:"id"`
	Name      string     `json:"name,omitempty"`
	State     State      `json:"state"`
	StartedAt *time.Time `json:"started_at,omitempty"`
	EndedAt   *time.Time `json:"ended_at,omitempty"`
	Message   string     `json:"message,omitempty"`
	Progress  *float64   `json:"progress,omitempty"`
}

// Status is the content of status.json. Fields a task schema adds are ignored here.
type Status struct {
	SchemaVersion int        `json:"schema_version"`
	UpdatedAt     *time.Time `json:"updated_at,omitempty"`
	Message       string     `json:"message,omitempty"`
	Progress      *float64   `json:"progress,omitempty"`
	Stages        []Stage    `json:"stages"`
}

var stageIDRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// Parse decodes and checks status.json. The checks are the structural rules of the base
// schema; a task's own status.schema is checked by ValidateAgainstSchema.
func Parse(b []byte) (*Status, error) {
	var s Status
	dec := json.NewDecoder(bytes.NewReader(b))
	if err := dec.Decode(&s); err != nil {
		return nil, fmt.Errorf("status: %w", err)
	}
	if dec.More() {
		return nil, errors.New("status: unexpected data after the JSON object")
	}
	if err := s.Validate(); err != nil {
		return nil, err
	}
	return &s, nil
}

// Read reads and checks a status.json file.
func Read(path string) (*Status, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(b)
}

// Validate applies the structural rules: a known schema version, stages with valid,
// unique IDs and known states, and progress between 0 and 1.
func (s *Status) Validate() error {
	if s.SchemaVersion != 1 {
		return fmt.Errorf("status: schema_version must be 1, not %d", s.SchemaVersion)
	}
	if err := checkProgress("progress", s.Progress); err != nil {
		return err
	}
	seen := map[string]bool{}
	for i, st := range s.Stages {
		where := fmt.Sprintf("status: stages[%d]", i)
		switch {
		case !stageIDRE.MatchString(st.ID):
			return fmt.Errorf("%s: invalid id %q", where, st.ID)
		case seen[st.ID]:
			return fmt.Errorf("%s: id %q is used twice", where, st.ID)
		case !st.State.valid():
			return fmt.Errorf("%s (%s): unknown state %q", where, st.ID, st.State)
		}
		seen[st.ID] = true
		if err := checkProgress(where+" ("+st.ID+"): progress", st.Progress); err != nil {
			return err
		}
	}
	return nil
}

func checkProgress(where string, p *float64) error {
	if p != nil && (*p < 0 || *p > 1) {
		return fmt.Errorf("%s must be between 0 and 1, not %g", where, *p)
	}
	return nil
}

// View returns the stages to show. The status file's stages are authoritative when it
// has any; before that, the stages declared in task.yaml are shown as PENDING. Names
// missing from the status file come from the declaration, or else the ID. Once the run
// has ended, stages still RUNNING are shown as UNKNOWN and stages still PENDING as
// SKIPPED; the file itself is not changed.
func View(declared []task.Stage, st *Status, runEnded bool) []Stage {
	names := map[string]string{}
	for _, d := range declared {
		names[d.ID] = d.Name
	}
	var out []Stage
	if st != nil && len(st.Stages) > 0 {
		out = append(out, st.Stages...)
	} else {
		for _, d := range declared {
			out = append(out, Stage{ID: d.ID, Name: d.Name, State: Pending})
		}
	}
	for i := range out {
		if out[i].Name == "" {
			if out[i].Name = names[out[i].ID]; out[i].Name == "" {
				out[i].Name = out[i].ID
			}
		}
		if runEnded {
			switch out[i].State {
			case Running:
				out[i].State = Unknown
			case Pending:
				out[i].State = Skipped
			}
		}
	}
	return out
}

// Tracker follows a status.json file. It keeps the last valid status, so that a broken
// or half-written file does not blank the Status tab: Err says what is wrong instead.
type Tracker struct {
	Path string

	Last *Status // last valid status; nil before the first one
	Err  error   // problem with the current file, if any

	state watch.FileState
}

// Poll re-reads the file if it changed and reports whether Last or Err changed.
func (t *Tracker) Poll() bool {
	changed, err := t.state.Changed(t.Path)
	if err != nil {
		t.Err = err
		return true
	}
	if !changed {
		return false
	}
	st, err := Read(t.Path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		t.Err = nil // removed: keep showing the last status
	case err != nil:
		t.Err = err
	default:
		t.Last, t.Err = st, nil
	}
	return true
}
