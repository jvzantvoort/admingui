// Package copier runs the Copier executable used for task templates.
package copier

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jvzantvoort/admingui/internal/xdg"
)

// The answers the GUI knows itself. Task ID, name and description are asked of
// every source; the project name is filled in for templates that ask for it.
// Every other answer comes from the template's own questions (see ReadQuestions).
const (
	AnswerProject     = "project_name"
	AnswerTaskID      = "task_id"
	AnswerTaskName    = "task_name"
	AnswerDescription = "task_description"
)

// Runner invokes Copier. Command and Git may be overridden by tests or
// distributions; an empty Git means "git" from PATH.
type Runner struct {
	Command string
	Git     string
	Environ []string
}

// New returns a Runner using the admingui cache virtual environment.
func New(dirs xdg.Dirs) *Runner {
	return &Runner{Command: filepath.Join(dirs.Cache, "venv", "bin", "copier")}
}

// Copy renders source into destination without prompting. Every answer is
// passed; questions without an answer get their default.
func (r *Runner) Copy(ctx context.Context, source, destination string, answers map[string]string) error {
	if strings.TrimSpace(source) == "" {
		return errors.New("copier source is empty")
	}
	if r == nil || r.Command == "" {
		return errors.New("copier is not configured")
	}
	if _, err := os.Stat(r.Command); err != nil {
		return fmt.Errorf("copier executable %s is unavailable: %w", r.Command, err)
	}
	args := []string{"copy", "--defaults"}
	for _, key := range slices.Sorted(maps.Keys(answers)) {
		args = append(args, "--data", key+"="+answers[key])
	}
	args = append(args, source, destination)
	cmd := exec.CommandContext(ctx, r.Command, args...)
	cmd.Env = r.Environ
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("copier: %w: %s", err, msg)
		}
		return fmt.Errorf("copier: %w", err)
	}
	return nil
}
