package projectadmin

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jvzantvoort/admingui/internal/config"
	"github.com/jvzantvoort/admingui/internal/workspace"
	"github.com/jvzantvoort/admingui/internal/xdg"
)

func setup(t *testing.T) (*Admin, xdg.Dirs) {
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
	return &Admin{Dirs: dirs, Getenv: func(k string) string {
		if k == "HOME" {
			return home
		}
		return ""
	}}, dirs
}

func load(t *testing.T, dirs xdg.Dirs) *workspace.Workspace {
	t.Helper()
	ws, err := workspace.Load(dirs, map[string]string{"HOME": dirs.Home}, func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	return ws
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestCreateMinimal(t *testing.T) {
	a, dirs := setup(t)
	s := Spec{Name: "billing"}
	if err := a.Check(s, true, nil); err != nil {
		t.Fatal(err)
	}
	if err := a.Create(s); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(filepath.Join(dirs.Config, "billing", "tasks")); err != nil || !fi.IsDir() {
		t.Errorf("no tasks folder: %v", err)
	}
	if _, err := os.Stat(dirs.GlobalConfigPath()); !os.IsNotExist(err) {
		t.Errorf("config.yaml written without an environment file: %v", err)
	}
	p, ok := load(t, dirs).Project("billing")
	if !ok || p.Err != nil || p.Ref.Source != config.SourceDiscovered || p.DisplayName() != "billing" {
		t.Fatalf("project: %+v", p)
	}
	if err := a.Check(s, true, nil); err == nil {
		t.Error("a second project with the same name was accepted")
	}
}

func TestCreateFull(t *testing.T) {
	a, dirs := setup(t)
	env := filepath.Join(dirs.Home, "work", "billing.env")
	write(t, env, "export PROJ_ARTIFACT_DIR=$HOME/Reports/billing\nTOKEN=$(pass show x)\n")
	s := Spec{Name: "billing", DisplayName: "Billing: monthly", Description: "Invoices\nand dunning",
		EnvironmentFile: "~/work/billing.env", Cache: "~/cache/billing", Env: []string{"REGION=eu-west-1", "A=b=c"}}
	if err := a.Check(s, true, nil); err != nil {
		t.Fatal(err)
	}
	if err := a.Create(s); err != nil {
		t.Fatal(err)
	}
	p, ok := load(t, dirs).Project("billing")
	if !ok || p.Err != nil {
		t.Fatalf("project: %+v", p)
	}
	pr := p.Project
	if p.Ref.Source != config.SourceConfig || pr.EnvironmentFile != env || pr.DisplayName != "Billing: monthly" ||
		pr.Description != "Invoices\nand dunning" || pr.ArtifactDir != filepath.Join(dirs.Home, "Reports", "billing") ||
		pr.CacheDir != filepath.Join(dirs.Home, "cache", "billing") || len(pr.Env) != 2 || pr.Env[1].Value != "b=c" {
		t.Errorf("project: %+v", pr)
	}
	got, err := a.Read(p.Ref)
	if err != nil {
		t.Fatal(err)
	}
	if got.EnvironmentFile != "~/work/billing.env" || got.Cache != "~/cache/billing" || !slices.Equal(got.Env, s.Env) ||
		got.DisplayName != s.DisplayName || got.Description != s.Description {
		t.Errorf("Read = %+v", got)
	}
}

func TestCheck(t *testing.T) {
	a, _ := setup(t)
	taken := func(n string) bool { return n == "taken" }
	for _, c := range []struct {
		spec  Spec
		field string
	}{
		{Spec{}, "Name"},
		{Spec{Name: "-x"}, "Name"},
		{Spec{Name: "a b"}, "Name"},
		{Spec{Name: "taken"}, "Name"},
		{Spec{Name: "ok", EnvironmentFile: "/no/such/file"}, "EnvironmentFile"},
		{Spec{Name: "ok", EnvironmentFile: "/"}, "EnvironmentFile"},
		{Spec{Name: "ok", Artifacts: "relative"}, "Artifacts"},
		{Spec{Name: "ok", Cache: "relative"}, "Cache"},
		{Spec{Name: "ok", Env: []string{"no-equals"}}, "Env"},
		{Spec{Name: "ok", Env: []string{"1X=y"}}, "Env"},
	} {
		var fe *FieldError
		if err := a.Check(c.spec, true, taken); !errors.As(err, &fe) || fe.Field != c.field {
			t.Errorf("%+v: got %v, want an error for %s", c.spec, err, c.field)
		}
	}
	if err := a.Check(Spec{Name: "taken"}, false, taken); err != nil {
		t.Errorf("editing an existing project: %v", err)
	}
	if err := a.Check(Spec{Name: "Ok.1_x", Artifacts: "$HOME/a", Cache: "/c"}, true, taken); err != nil {
		t.Error(err)
	}
}

func TestUpdateKeepsCommentsAndUnknownSettings(t *testing.T) {
	a, dirs := setup(t)
	settings := filepath.Join(dirs.Config, "infra", "settings.cfg")
	write(t, settings, `# Infra project
display_name: Infra # shown in the tree
description: old
custom_key: keep me
env:
  - OLD=1
`)
	write(t, dirs.GlobalConfigPath(), `# my config
ui:
  theme: dark # I like it dark
projects:
  - name: other
    environment_file: /etc/other.env
`)
	env := filepath.Join(dirs.Home, "infra.env")
	write(t, env, "")
	p, _ := load(t, dirs).Project("infra")
	s, err := a.Read(p.Ref)
	if err != nil {
		t.Fatal(err)
	}
	s.Description = ""
	s.Env = []string{"NEW=2"}
	s.EnvironmentFile = env
	if err := a.Update(p.Ref, s); err != nil {
		t.Fatal(err)
	}
	got := read(t, settings)
	for _, want := range []string{"# Infra project", "display_name: Infra # shown in the tree", "custom_key: keep me", "- NEW=2"} {
		if !strings.Contains(got, want) {
			t.Errorf("settings.cfg lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "description") || strings.Contains(got, "OLD") {
		t.Errorf("settings.cfg keeps removed values:\n%s", got)
	}
	cfg := read(t, dirs.GlobalConfigPath())
	for _, want := range []string{"# my config", "theme: dark # I like it dark", "name: other", "name: infra", "environment_file: " + env} {
		if !strings.Contains(cfg, want) {
			t.Errorf("config.yaml lacks %q:\n%s", want, cfg)
		}
	}
	p, _ = load(t, dirs).Project("infra")
	if p.Err != nil || p.Ref.Source != config.SourceConfig || p.Project.EnvironmentFile != env {
		t.Fatalf("after update: %+v", p)
	}

	// Clearing the environment file removes the entry again; the project is still found.
	s.EnvironmentFile = ""
	if err := a.Update(p.Ref, s); err != nil {
		t.Fatal(err)
	}
	if cfg := read(t, dirs.GlobalConfigPath()); strings.Contains(cfg, "infra") || !strings.Contains(cfg, "name: other") {
		t.Errorf("config.yaml:\n%s", cfg)
	}
	if p, ok := load(t, dirs).Project("infra"); !ok || p.Err != nil || p.Ref.Source != config.SourceDiscovered {
		t.Errorf("after clearing: %+v", p)
	}
	if err := a.Update(p.Ref, Spec{Name: "renamed"}); err == nil {
		t.Error("rename accepted")
	}
}

func TestEditBrokenProject(t *testing.T) {
	a, dirs := setup(t)
	write(t, filepath.Join(dirs.Config, "infra", "settings.cfg"), "artifacts: relative/path\n")
	p, _ := load(t, dirs).Project("infra")
	if p.Err == nil {
		t.Fatal("expected a broken project")
	}
	s, err := a.Read(p.Ref)
	if err != nil || s.Artifacts != "relative/path" {
		t.Fatalf("Read = %+v, %v", s, err)
	}
	s.Artifacts = "~/Reports/infra"
	if err := a.Update(p.Ref, s); err != nil {
		t.Fatal(err)
	}
	if p, _ := load(t, dirs).Project("infra"); p.Err != nil {
		t.Errorf("still broken: %v", p.Err)
	}
}

func TestRemove(t *testing.T) {
	a, dirs := setup(t)
	env := filepath.Join(dirs.Home, "b.env")
	write(t, env, "")
	if err := a.Create(Spec{Name: "billing", EnvironmentFile: env}); err != nil {
		t.Fatal(err)
	}
	task := filepath.Join(dirs.Config, "billing", "tasks", "t", "task.yaml")
	write(t, task, "command: true\n")
	if err := a.Create(Spec{Name: "infra"}); err != nil {
		t.Fatal(err)
	}

	p, _ := load(t, dirs).Project("billing")
	plan := a.RemovePlan(p.Ref)
	done, err := a.Remove(p.Ref)
	if err != nil {
		t.Fatal(err)
	}
	if len(done) != 2 || len(plan) != 2 || !strings.Contains(done[1], "settings.cfg.removed") {
		t.Errorf("plan %q, done %q", plan, done)
	}
	ws := load(t, dirs)
	if _, ok := ws.Project("billing"); ok {
		t.Error("billing is still found")
	}
	if _, ok := ws.Project("infra"); !ok {
		t.Error("infra was removed too")
	}
	for _, f := range []string{task, env, filepath.Join(dirs.Config, "billing", "settings.cfg.removed")} {
		if _, err := os.Stat(f); err != nil {
			t.Errorf("%s: %v", f, err)
		}
	}

	// A new project with the same name, removed again, does not overwrite the first.
	if err := a.Create(Spec{Name: "billing"}); err != nil {
		t.Fatal(err)
	}
	p, _ = load(t, dirs).Project("billing")
	if done, err := a.Remove(p.Ref); err != nil || len(done) != 1 || !strings.HasSuffix(done[0], "settings.cfg.removed.2") {
		t.Errorf("second remove: %q, %v", done, err)
	}
}

func TestBadConfigIsNotOverwritten(t *testing.T) {
	a, dirs := setup(t)
	write(t, dirs.GlobalConfigPath(), "projects: [unclosed\n")
	env := filepath.Join(dirs.Home, "e.env")
	write(t, env, "")
	if err := a.Create(Spec{Name: "x", EnvironmentFile: env}); err == nil {
		t.Error("invalid config.yaml accepted")
	}
	if got := read(t, dirs.GlobalConfigPath()); got != "projects: [unclosed\n" {
		t.Errorf("config.yaml changed: %q", got)
	}
}
