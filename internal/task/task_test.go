package task

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jvzantvoort/admingui/internal/params"
	"github.com/jvzantvoort/admingui/internal/project"
)

func newProject(t *testing.T) *project.Project {
	t.Helper()
	root := t.TempDir()
	return &project.Project{
		Name:        "billing",
		ProjDir:     filepath.Join(root, "proj"),
		ArtifactDir: filepath.Join(root, "artifacts"),
		CacheDir:    filepath.Join(root, "cache"),
	}
}

func writeTask(t *testing.T, p *project.Project, id, yaml string) string {
	t.Helper()
	dir := p.TaskDir(id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, DefinitionFile), []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestLoadMinimal(t *testing.T) {
	p := newProject(t)
	dir := writeTask(t, p, "hello", "command: echo hello\n")
	tk, err := Load(p, "hello")
	if err != nil {
		t.Fatal(err)
	}
	if tk.ID != "hello" || tk.Name != "hello" || tk.Shell != DefaultShell || tk.Workdir != dir || tk.Dir != dir ||
		tk.Concurrency != ConcurrencySingle || tk.Timeout != 0 || tk.Command != "echo hello" || tk.StatusSchema != "" {
		t.Errorf("got %+v", tk)
	}
	if len(tk.Warnings) != 0 || len(tk.Parameters) != 0 || len(tk.Stages) != 0 || len(tk.Env) != 0 {
		t.Errorf("unexpected extras: %+v", tk)
	}
}

const fullTask = `
name: Monthly invoice report
description: Builds the invoice report for a given month.
shell: /bin/sh
command: ./run.sh "$REPORT_MONTH"
workdir: ${PROJ_CACHE_DIR}
timeout: 30m
concurrency: parallel
env:
  - FORMAT=pdf
  - MixedCase=yes
stages:
  - { id: fetch,  name: Fetch data }
  - { id: build }
parameters:
  - name: REPORT_MONTH
    label: Month
    default: "2026-11"
    required: true
    pattern: '^\d{4}-\d{2}$'
    description: Month to report on
  - name: ENVIRONMENT
    type: choice
    choices: [test, acceptance, production]
    default: test
  - name: DRY_RUN
    type: bool
  - name: BATCH
    type: int
    default: 500
  - name: TOKEN
    type: secret
    widget_hint: password
  - name: SINCE
    default: 2026-01-01
`

func TestLoadFull(t *testing.T) {
	p := newProject(t)
	if err := os.MkdirAll(p.CacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	dir := writeTask(t, p, "invoice-report", fullTask)
	if err := os.WriteFile(filepath.Join(dir, StatusSchemaFile), []byte(`{"$ref": "status.schema.json"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	tk, err := Load(p, "invoice-report")
	if err != nil {
		t.Fatal(err)
	}
	if tk.Name != "Monthly invoice report" || tk.Shell != "/bin/sh" || tk.Workdir != p.CacheDir ||
		tk.Timeout != 30*time.Minute || tk.Concurrency != ConcurrencyParallel || tk.StatusSchema == "" {
		t.Errorf("got %+v", tk)
	}
	if len(tk.Env) != 2 || tk.Env[1] != (project.EnvVar{Name: "MixedCase", Value: "yes"}) {
		t.Errorf("Env = %v", tk.Env)
	}
	if len(tk.Stages) != 2 || tk.Stages[0] != (Stage{"fetch", "Fetch data"}) || tk.Stages[1] != (Stage{"build", "build"}) {
		t.Errorf("Stages = %v", tk.Stages)
	}
	ps := map[string]params.Definition{}
	var order []string
	for _, d := range tk.Parameters {
		ps[d.Name] = d
		order = append(order, d.Name)
	}
	if got := strings.Join(order, ","); got != "REPORT_MONTH,ENVIRONMENT,DRY_RUN,BATCH,TOKEN,SINCE" {
		t.Errorf("parameter order = %s", got)
	}
	if m := ps["REPORT_MONTH"]; m.Label != "Month" || !m.Required || m.Default != "2026-11" || m.Type != params.TypeString {
		t.Errorf("REPORT_MONTH = %+v", m)
	}
	if d := ps["DRY_RUN"]; d.Default != "false" || !d.HasDefault || d.Label != "DRY_RUN" {
		t.Errorf("DRY_RUN = %+v", d)
	}
	if b := ps["BATCH"]; b.Default != "500" {
		t.Errorf("BATCH = %+v", b)
	}
	if s := ps["TOKEN"]; s.Extra["widget_hint"] != "password" || !params.IsSensitive(s) {
		t.Errorf("TOKEN = %+v", s)
	}
	if s := ps["SINCE"]; s.Default != "2026-01-01" {
		t.Errorf("SINCE default = %q (YAML dates must round-trip)", s.Default)
	}
	if len(tk.Warnings) != 0 {
		t.Errorf("warnings = %v", tk.Warnings)
	}
}

func TestUnknownKeysWarn(t *testing.T) {
	p := newProject(t)
	writeTask(t, p, "t", "command: x\ntimeot: 5m\n")
	tk, err := Load(p, "t")
	if err != nil {
		t.Fatal(err)
	}
	if len(tk.Warnings) != 1 || !strings.Contains(tk.Warnings[0], `"timeot"`) {
		t.Errorf("warnings = %v", tk.Warnings)
	}
}

func TestErrors(t *testing.T) {
	tests := []struct {
		name, yaml, field, msg string
	}{
		{"no command", "name: x\n", "command", "required"},
		{"blank command", "command: '  '\n", "command", "required"},
		{"command list", "command: [a, b]\n", "command", "must be a string"},
		{"relative shell", "command: x\nshell: bash\n", "shell", "absolute"},
		{"missing shell", "command: x\nshell: /no/such/shell\n", "shell", "not an executable"},
		{"missing workdir", "command: x\nworkdir: nope\n", "workdir", "not a directory"},
		{"unknown var in workdir", "command: x\nworkdir: ${NOPE}/x\n", "workdir", "${NOPE}"},
		{"bad timeout", "command: x\ntimeout: 30\n", "timeout", "positive duration"},
		{"negative timeout", "command: x\ntimeout: -5m\n", "timeout", "positive duration"},
		{"bad concurrency", "command: x\nconcurrency: many\n", "concurrency", "single or parallel"},
		{"env map", "command: x\nenv:\n  A: 1\n", "env", "list of NAME=value"},
		{"env reserved", "command: x\nenv:\n  - PROJDIR=/x\n", "env[0]", "cannot be set"},
		{"env path", "command: x\nenv:\n  - PATH=/opt/bin\n", "env[0]", "cannot be set"},
		{"stage id", "command: x\nstages:\n  - id: 'bad id'\n", "stages[0]", "invalid stage id"},
		{"duplicate stage", "command: x\nstages:\n  - id: a\n  - id: a\n", "stages[1]", "twice"},
		{"param name", "command: x\nparameters:\n  - name: month\n", "parameters[0] (month)", "upper-case"},
		{"param type", "command: x\nparameters:\n  - name: A\n    type: date\n", "parameters[0] (A)", "unknown type"},
		{"param default", "command: x\nparameters:\n  - name: A\n    type: int\n    default: many\n", "parameters[0] (A)", "default"},
		{"param duplicate", "command: x\nparameters:\n  - name: A\n  - name: A\n", "parameters[1] (A)", "twice"},
		{"param required", "command: x\nparameters:\n  - name: A\n    required: maybe\n", "parameters[0] (A)", "true or false"},
		{"param choices", "command: x\nparameters:\n  - name: A\n    type: choice\n    choices: a\n", "parameters[0] (A)", "must be a list"},
		{"param not a map", "command: x\nparameters:\n  - A\n", "parameters[0]", "mapping"},
		{"bad yaml", "command: [\n", "", "While parsing"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := newProject(t)
			writeTask(t, p, "t", tc.yaml)
			_, err := Load(p, "t")
			var te *Error
			if !errors.As(err, &te) {
				t.Fatalf("want *Error, got %v", err)
			}
			if te.Field != tc.field || !strings.Contains(strings.ToLower(te.Msg), strings.ToLower(tc.msg)) {
				t.Errorf("got field %q msg %q\nwant field %q msg containing %q", te.Field, te.Msg, tc.field, tc.msg)
			}
		})
	}
}

func TestStatusSchemaMustBeJSON(t *testing.T) {
	p := newProject(t)
	dir := writeTask(t, p, "t", "command: x\n")
	if err := os.WriteFile(filepath.Join(dir, StatusSchemaFile), []byte("stages: []"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Load(p, "t")
	var te *Error
	if !errors.As(err, &te) || te.File != filepath.Join(dir, StatusSchemaFile) {
		t.Errorf("got %v", err)
	}
}

func TestValidID(t *testing.T) {
	for id, want := range map[string]bool{
		"report": true, "Report": true, "NightlyBackup": true, "DB_backup.v2": true, "9-to-5": true, "ABC": true,
		"": false, "Bad Name": false, "-x": false, ".hidden": false, "_x": false, "a/b": false, "café": false, "a:b": false,
	} {
		if got := ValidID(id); got != want {
			t.Errorf("ValidID(%q) = %v", id, got)
		}
	}
}

func TestInvalidID(t *testing.T) {
	p := newProject(t)
	writeTask(t, p, "Bad Name", "command: x\n")
	if _, err := Load(p, "Bad Name"); err == nil || !strings.Contains(err.Error(), "invalid task directory name") {
		t.Errorf("got %v", err)
	}
}

func TestUpperCaseID(t *testing.T) {
	p := newProject(t)
	writeTask(t, p, "NightlyBackup", "command: x\n")
	writeTask(t, p, "nightlybackup", "command: y\n")
	tk, err := Load(p, "NightlyBackup")
	if err != nil || tk.ID != "NightlyBackup" || tk.Name != "NightlyBackup" {
		t.Fatalf("got %+v, %v", tk, err)
	}
	// IDs are case-sensitive, like the directory names.
	tasks, errs := LoadAll(p)
	if len(errs) != 0 || len(tasks) != 2 {
		t.Errorf("LoadAll: %d tasks, %v", len(tasks), errs)
	}
}

func TestLoadAll(t *testing.T) {
	p := newProject(t)
	if tasks, errs := LoadAll(p); tasks != nil || errs != nil {
		t.Fatalf("missing tasks dir: got %v %v", tasks, errs)
	}
	writeTask(t, p, "b-task", "command: b\n")
	writeTask(t, p, "a-task", "command: a\n")
	writeTask(t, p, "broken", "name: no command\n")
	if err := os.MkdirAll(filepath.Join(p.TasksDir(), "not-a-task"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p.TasksDir(), "README"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	tasks, errs := LoadAll(p)
	if len(tasks) != 2 || tasks[0].ID != "a-task" || tasks[1].ID != "b-task" {
		t.Errorf("tasks = %v", tasks)
	}
	if len(errs) != 1 || !strings.Contains(errs[0].Error(), "task broken") {
		t.Errorf("errs = %v", errs)
	}
}
