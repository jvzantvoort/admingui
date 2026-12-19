package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jvzantvoort/admingui/internal/xdg"
)

func testDirs(t *testing.T) xdg.Dirs {
	t.Helper()
	home := t.TempDir()
	d, err := xdg.ResolveFrom(func(k string) string {
		if k == "HOME" {
			return home
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func noEnv(string) string { return "" }

func TestLoadEmpty(t *testing.T) {
	cfg, err := Load(testDirs(t), noEnv)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Projects) != 0 || cfg.UI.Theme != DefaultTheme || cfg.UI.LogMaxLines != DefaultLogMaxLines {
		t.Errorf("got %+v", cfg)
	}
}

func TestDiscovery(t *testing.T) {
	d := testDirs(t)
	writeFile(t, filepath.Join(d.Config, "zeta", SettingsFileName), "")
	writeFile(t, filepath.Join(d.Config, "alpha", SettingsFileName), "")
	writeFile(t, filepath.Join(d.Config, "no-settings", "other.txt"), "")
	writeFile(t, filepath.Join(d.Config, ".hidden", SettingsFileName), "")
	writeFile(t, filepath.Join(d.Config, "config.yaml"), "")

	cfg, err := Load(d, noEnv)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, p := range cfg.Projects {
		names = append(names, p.Name)
		if p.Source != SourceDiscovered || p.EnvironmentFile != "" ||
			p.ConfigurationFile != filepath.Join(d.Config, p.Name, SettingsFileName) {
			t.Errorf("unexpected ref %+v", p)
		}
	}
	if got := strings.Join(names, ","); got != "alpha,zeta" {
		t.Errorf("projects = %s, want alpha,zeta", got)
	}
}

func TestGlobalConfig(t *testing.T) {
	d := testDirs(t)
	writeFile(t, filepath.Join(d.Config, "billing", SettingsFileName), "")
	writeFile(t, d.GlobalConfigPath(), `
projects:
  - name: billing
    environment_file: ~/work/billing/admingui.env
  - name: infra
    environment_file: ${WORK}/infra.env
    configuration_file: infra/custom.cfg
ui:
  theme: dark
  log_max_lines: 1000
  history_keep: 30
sources:
  - name: bash
    url: gh:jvzantvoort/admingui-task-bash
  - name: python
    url: gh:jvzantvoort/admingui-task-python
`)
	cfg, err := Load(d, func(k string) string {
		if k == "WORK" {
			return "/srv/work"
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Projects) != 2 {
		t.Fatalf("got %+v", cfg.Projects)
	}
	billing, infra := cfg.Projects[0], cfg.Projects[1]
	if billing.Source != SourceConfig || billing.EnvironmentFile != filepath.Join(d.Home, "work/billing/admingui.env") ||
		billing.ConfigurationFile != filepath.Join(d.Config, "billing", SettingsFileName) || billing.ConfigurationFileSet {
		t.Errorf("billing = %+v", billing)
	}
	if infra.EnvironmentFile != "/srv/work/infra.env" || infra.ConfigurationFile != filepath.Join(d.Config, "infra/custom.cfg") ||
		!infra.ConfigurationFileSet {
		t.Errorf("infra = %+v", infra)
	}
	if cfg.UI.Theme != "dark" || cfg.UI.LogMaxLines != 1000 || cfg.UI.HistoryKeep != 30 || len(cfg.Warnings) != 0 {
		t.Errorf("ui = %+v, warnings %v", cfg.UI, cfg.Warnings)
	}
	if len(cfg.Sources) != 2 || cfg.Sources[0].Name != "bash" ||
		cfg.Sources[0].URL != "gh:jvzantvoort/admingui-task-bash" ||
		cfg.Sources[1].Name != "python" {
		t.Errorf("sources = %+v", cfg.Sources)
	}
}

func TestGlobalConfigErrors(t *testing.T) {
	for name, content := range map[string]string{
		"bad yaml":            "projects: [",
		"bad name":            "projects:\n  - name: ../evil\n",
		"duplicate":           "projects:\n  - name: a\n  - name: a\n",
		"bad theme":           "ui:\n  theme: purple\n",
		"bad line count":      "ui:\n  log_max_lines: 0\n",
		"bad history":         "ui:\n  history_keep: -1\n",
		"missing source name": "sources:\n  - url: gh:example/template\n",
		"missing source url":  "sources:\n  - name: example\n",
		"duplicate source":    "sources:\n  - name: example\n    url: one\n  - name: example\n    url: two\n",
	} {
		t.Run(name, func(t *testing.T) {
			d := testDirs(t)
			writeFile(t, d.GlobalConfigPath(), content)
			if _, err := Load(d, noEnv); err == nil {
				t.Error("want error")
			}
		})
	}
}

func TestUnknownKeysWarn(t *testing.T) {
	d := testDirs(t)
	writeFile(t, d.GlobalConfigPath(), "ui:\n  themes: dark\nextra: 1\n")
	cfg, err := Load(d, noEnv)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Warnings) != 2 {
		t.Errorf("warnings = %v", cfg.Warnings)
	}
}

func TestExpandPath(t *testing.T) {
	env := func(k string) string { return map[string]string{"X": "/x"}[k] }
	for in, want := range map[string]string{
		"~":          "/h",
		"~/a/../b":   "/h/b",
		"$X/f":       "/x/f",
		"${X}/f":     "/x/f",
		"rel/f":      "/base/rel/f",
		"/abs/f":     "/abs/f",
		"~other/f":   "/base/~other/f",
		"$UNSET/abs": "/abs",
	} {
		if got := ExpandPath(in, "/h", "/base", env); got != want {
			t.Errorf("ExpandPath(%q) = %q, want %q", in, got, want)
		}
	}
}
