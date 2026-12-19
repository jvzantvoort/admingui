package copier

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jvzantvoort/admingui/internal/xdg"
)

func TestNewUsesCacheVirtualEnvironment(t *testing.T) {
	dirs := xdg.Dirs{Cache: "/home/example/.cache/admingui"}
	if got, want := New(dirs).Command, "/home/example/.cache/admingui/venv/bin/copier"; got != want {
		t.Fatalf("command = %q, want %q", got, want)
	}
}

func TestCopyPassesStandardAnswers(t *testing.T) {
	dir := t.TempDir()
	argsFile := filepath.Join(dir, "args")
	command := filepath.Join(dir, "copier")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" >" + shellQuote(argsFile) + "\n"
	if err := os.WriteFile(command, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	r := &Runner{Command: command}
	err := r.Copy(context.Background(), "source", filepath.Join(dir, "task"), map[string]string{
		AnswerTaskID:      "demo",
		AnswerTaskName:    "Demo",
		AnswerDescription: "Description",
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	text := string(got)
	for _, want := range []string{"copy\n", "--defaults\n", "--data\ntask_id=demo\n", "--data\ntask_name=Demo\n", "source\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("arguments missing %q:\n%s", want, text)
		}
	}
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}
