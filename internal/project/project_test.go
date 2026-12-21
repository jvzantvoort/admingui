package project

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jvzantvoort/admingui/internal/config"
	"github.com/jvzantvoort/admingui/internal/xdg"
)

type fixture struct {
	dirs    xdg.Dirs
	environ map[string]string
}

func newFixture(t *testing.T) fixture {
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
	return fixture{dirs: d, environ: map[string]string{"HOME": home, "PATH": "/usr/bin:/bin"}}
}

func (f fixture) write(t *testing.T, rel, content string) string {
	t.Helper()
	path := rel
	if !filepath.IsAbs(rel) {
		path = filepath.Join(f.dirs.Home, rel)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// ref builds a reference to project "billing" with its default settings.cfg.
func (f fixture) ref(envFile string) config.ProjectRef {
	return config.ProjectRef{
		Name:              "billing",
		EnvironmentFile:   envFile,
		ConfigurationFile: filepath.Join(f.dirs.Config, "billing", config.SettingsFileName),
	}
}

func (f fixture) settings(t *testing.T, content string) string {
	t.Helper()
	return f.write(t, filepath.Join(f.dirs.Config, "billing", config.SettingsFileName), content)
}

func mustLoad(t *testing.T, ref config.ProjectRef, f fixture) *Project {
	t.Helper()
	p, err := Load(ref, f.dirs, f.environ)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func checkDirs(t *testing.T, p *Project, projDir, artifactDir, cacheDir string) {
	t.Helper()
	if p.ProjDir != projDir || p.ArtifactDir != artifactDir || p.CacheDir != cacheDir {
		t.Errorf("dirs = %s | %s | %s\nwant   %s | %s | %s", p.ProjDir, p.ArtifactDir, p.CacheDir, projDir, artifactDir, cacheDir)
	}
}

func TestDefaults(t *testing.T) {
	f := newFixture(t)
	f.settings(t, "")
	p := mustLoad(t, f.ref(""), f)
	h := f.dirs.Home
	checkDirs(t, p, h+"/.config/admingui/billing", h+"/Downloads/billing", h+"/.cache/admingui/billing")
	if p.DisplayName != "billing" || len(p.Warnings) != 0 || len(p.Env) != 0 {
		t.Errorf("got %+v", p)
	}
	if got, want := p.RunDir("report", "0193"), h+"/.cache/admingui/billing/report/0193"; got != want {
		t.Errorf("RunDir = %s, want %s", got, want)
	}
	if got, want := p.TaskDir("report"), h+"/.config/admingui/billing/tasks/report"; got != want {
		t.Errorf("TaskDir = %s, want %s", got, want)
	}
}

func TestMissingDefaultSettingsIsFine(t *testing.T) {
	f := newFixture(t)
	mustLoad(t, f.ref(""), f)
}

func TestEnvironmentFile(t *testing.T) {
	f := newFixture(t)
	env := f.write(t, "work/billing.env", `
export PROJDIR="$HOME/work/billing/admingui"
PROJ_ARTIFACT_DIR=${REPORT_ROOT:-$HOME/Reports}/$(basename "$PROJDIR")
PROJ_ARTIFACT_DIR=~/Reports/billing
export VAULT_TOKEN="$(pass show vault 2>/dev/null)"
[ -f ~/.local.env ] && source ~/.local.env
`)
	p := mustLoad(t, f.ref(env), f)
	h := f.dirs.Home
	checkDirs(t, p, h+"/work/billing/admingui", h+"/Reports/billing", h+"/.cache/admingui/billing")
	if len(p.Warnings) != 1 || !strings.Contains(p.Warnings[0], "billing.env:6: source") {
		t.Errorf("warnings = %v", p.Warnings)
	}
}

func TestEnvironmentFileUsesDefaults(t *testing.T) {
	f := newFixture(t)
	env := f.write(t, "billing.env", "PROJ_CACHE_DIR=$PROJ_CACHE_DIR/v2\n")
	p := mustLoad(t, f.ref(env), f)
	if want := f.dirs.Home + "/.cache/admingui/billing/v2"; p.CacheDir != want {
		t.Errorf("CacheDir = %s, want %s", p.CacheDir, want)
	}
}

func TestSettings(t *testing.T) {
	f := newFixture(t)
	env := f.write(t, "billing.env", "export REPORTS=/srv/reports\nSECRET=$(pass x)\n")
	f.settings(t, `
display_name: Billing
description: Monthly billing jobs
artifacts: ${REPORTS}/billing
cache: ~/tmp/../cache/billing
env:
  - REGION=eu-west-1
  - MixedCase=keeps case
  - URL=https://x.example/?a=b
  - LITERAL=$HOME
secrets:
  - API_TOKEN
  - DB_PASSWORD=db-password
`)
	p := mustLoad(t, f.ref(env), f)
	h := f.dirs.Home
	checkDirs(t, p, h+"/.config/admingui/billing", "/srv/reports/billing", h+"/cache/billing")
	if p.DisplayName != "Billing" || p.Description != "Monthly billing jobs" {
		t.Errorf("names: %q %q", p.DisplayName, p.Description)
	}
	want := []EnvVar{{"REGION", "eu-west-1"}, {"MixedCase", "keeps case"}, {"URL", "https://x.example/?a=b"}, {"LITERAL", "$HOME"}}
	if len(p.Env) != len(want) {
		t.Fatalf("Env = %v", p.Env)
	}
	for i := range want {
		if p.Env[i] != want[i] {
			t.Errorf("Env[%d] = %v, want %v", i, p.Env[i], want[i])
		}
	}
	if want := []SecretVar{{"API_TOKEN", "API_TOKEN"}, {"DB_PASSWORD", "db-password"}}; !slices.Equal(p.Secrets, want) {
		t.Errorf("Secrets = %v, want %v", p.Secrets, want)
	}
	if got := p.DirEnv(); got[1] != (EnvVar{VarArtifactDir, "/srv/reports/billing"}) {
		t.Errorf("DirEnv = %v", got)
	}
}

func TestSettingsOverrideUnresolvedEnvFileValue(t *testing.T) {
	// settings.cfg wins, so an unresolvable PROJ_CACHE_DIR in the env file does not matter.
	f := newFixture(t)
	env := f.write(t, "billing.env", "PROJ_CACHE_DIR=$(mktemp -d)\nunset PROJ_ARTIFACT_DIR\n")
	f.settings(t, "cache: /var/tmp/billing\nartifacts: /srv/a\n")
	p := mustLoad(t, f.ref(env), f)
	checkDirs(t, p, f.dirs.Home+"/.config/admingui/billing", "/srv/a", "/var/tmp/billing")
}

func TestUnknownSettingWarns(t *testing.T) {
	f := newFixture(t)
	f.settings(t, "artefacts: /x\n")
	p := mustLoad(t, f.ref(""), f)
	if len(p.Warnings) != 1 || !strings.Contains(p.Warnings[0], `"artefacts"`) {
		t.Errorf("warnings = %v", p.Warnings)
	}
}

func checkConfigError(t *testing.T, err error, file string, line int, contains string) {
	t.Helper()
	var ce *ConfigError
	if !errors.As(err, &ce) {
		t.Fatalf("want ConfigError, got %v", err)
	}
	if ce.Project != "billing" || ce.File != file || ce.Line != line || !strings.Contains(ce.Error(), contains) {
		t.Errorf("got %#v (%v)\nwant file %s line %d containing %q", ce, ce, file, line, contains)
	}
}

func TestErrors(t *testing.T) {
	tests := []struct {
		name     string
		envFile  string // content; empty: no environment file
		settings string
		line     int
		inEnv    bool // error is in the environment file (else settings.cfg)
		contains string
	}{
		{name: "unresolved projdir", envFile: "V=$(x)\n\nexport PROJDIR=$V/admingui\n", line: 3, inEnv: true,
			contains: "PROJDIR cannot be determined without running the file: uses $V"},
		{name: "projdir in a block", envFile: "if true; then\n  PROJDIR=/x\nfi\n", line: 2, inEnv: true, contains: "inside a block"},
		{name: "unset projdir", envFile: "unset PROJDIR\n", inEnv: true, contains: "PROJDIR is unset"},
		{name: "empty dir", envFile: "PROJ_CACHE_DIR=\n", line: 1, inEnv: true, contains: "PROJ_CACHE_DIR is empty"},
		{name: "relative dir", envFile: "PROJDIR=relative/dir\n", line: 1, inEnv: true, contains: "absolute path"},
		{name: "syntax error", envFile: "A=1\nB='open\n", line: 2, inEnv: true, contains: "unterminated single quote"},
		{name: "relative setting", settings: "artifacts: reports\n", contains: "PROJ_ARTIFACT_DIR must be an absolute path"},
		{name: "setting uses unresolved var", envFile: "R=$(x)\n", settings: "artifacts: $R/a\n", contains: "artifacts: uses $R"},
		{name: "env as map", settings: "env:\n  A: 1\n", contains: "list of NAME=value"},
		{name: "env bad entry", settings: "env:\n  - 1BAD=x\n", contains: "env[0]"},
		{name: "env no equals", settings: "env:\n  - JUSTNAME\n", contains: "env[0]"},
		{name: "bad yaml", settings: "artifacts: [\n", contains: "settings.cfg"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			var envPath string
			if tc.envFile != "" {
				envPath = f.write(t, "billing.env", tc.envFile)
			}
			settingsPath := f.settings(t, tc.settings)
			_, err := Load(f.ref(envPath), f.dirs, f.environ)
			file := settingsPath
			if tc.inEnv {
				file = envPath
			}
			checkConfigError(t, err, file, tc.line, tc.contains)
		})
	}
}

func TestMissingFiles(t *testing.T) {
	f := newFixture(t)
	missing := filepath.Join(f.dirs.Home, "nope.env")
	_, err := Load(f.ref(missing), f.dirs, f.environ)
	checkConfigError(t, err, missing, 0, "does not exist")

	ref := f.ref("")
	ref.ConfigurationFile = filepath.Join(f.dirs.Home, "custom.cfg")
	ref.ConfigurationFileSet = true
	_, err = Load(ref, f.dirs, f.environ)
	checkConfigError(t, err, ref.ConfigurationFile, 0, "does not exist")
}

func TestProcessEnvironmentIsNotModified(t *testing.T) {
	f := newFixture(t)
	env := f.write(t, "billing.env", "PROJDIR=/x\nHOME=/elsewhere\n")
	mustLoad(t, f.ref(env), f)
	if _, ok := f.environ["PROJDIR"]; ok || f.environ["HOME"] == "/elsewhere" {
		t.Errorf("environ was modified: %v", f.environ)
	}
}
