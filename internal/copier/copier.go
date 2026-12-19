// Package copier runs the Copier executable used for task templates.
package copier

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/jvzantvoort/admingui/internal/xdg"
)

// StandardAnswers are the names shared by all task templates.
const (
	AnswerProject        = "project_name"
	AnswerTaskID         = "task_id"
	AnswerTaskName       = "task_name"
	AnswerDescription    = "task_description"
	AnswerDefaultCommand = "default_command"
	AnswerDefaultTarget  = "default_target"
)

// Runner invokes Copier. Command may be overridden by tests or distributions.
type Runner struct {
	Command string
	Environ []string
}

// New returns a Runner using the admingui cache virtual environment.
func New(dirs xdg.Dirs) *Runner {
	return &Runner{Command: filepath.Join(dirs.Cache, "venv", "bin", "copier")}
}

// Copy renders source into destination without prompting.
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
	for _, key := range []string{AnswerProject, AnswerTaskID, AnswerTaskName, AnswerDescription, AnswerDefaultCommand, AnswerDefaultTarget} {
		if value, ok := answers[key]; ok {
			args = append(args, "--data", key+"="+value)
		}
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
