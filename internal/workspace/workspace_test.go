package workspace

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jvzantvoort/admingui/internal/xdg"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLoad(t *testing.T) {
	home := t.TempDir()
	dirs, _ := xdg.ResolveFrom(func(k string) string {
		if k == "HOME" {
			return home
		}
		return ""
	})
	write(t, filepath.Join(dirs.Config, "billing", "settings.cfg"), "display_name: Billing\n")
	write(t, filepath.Join(dirs.Config, "billing", "tasks", "report", "task.yaml"), "command: echo\n")
	write(t, filepath.Join(dirs.Config, "billing", "tasks", "broken", "task.yaml"), "name: x\n")
	write(t, filepath.Join(dirs.Config, "infra", "settings.cfg"), "artifacts: relative\n")

	w, err := Load(dirs, map[string]string{"HOME": home}, func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if len(w.Projects) != 2 || len(w.Loaded()) != 1 {
		t.Fatalf("projects = %d, loaded = %d", len(w.Projects), len(w.Loaded()))
	}
	billing, ok := w.Project("billing")
	if !ok || billing.Err != nil || billing.DisplayName() != "Billing" {
		t.Fatalf("billing = %+v", billing)
	}
	if _, ok := billing.Task("report"); !ok || len(billing.Tasks) != 1 {
		t.Errorf("tasks = %v", billing.Tasks)
	}
	if te := billing.TaskErrs["broken"]; te == nil || te.Field != "command" {
		t.Errorf("TaskErrs = %v", billing.TaskErrs)
	}
	infra, _ := w.Project("infra")
	if infra.Err == nil || infra.Project != nil || infra.DisplayName() != "infra" {
		t.Errorf("infra = %+v", infra)
	}
	if _, ok := w.Project("nope"); ok {
		t.Error("unknown project found")
	}
}
