package status

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jvzantvoort/admingui/internal/task"
)

const example = `{
  "schema_version": 1,
  "updated_at": "2026-12-18T14:02:30Z",
  "message": "Building report",
  "progress": 0.45,
  "invoices": 1243,
  "stages": [
    { "id": "fetch",  "name": "Fetch data", "state": "SUCCESS",
      "started_at": "2026-12-18T14:02:11Z", "ended_at": "2026-12-18T14:02:25Z" },
    { "id": "build",  "state": "RUNNING", "message": "page 12/30", "progress": 0.4 },
    { "id": "upload", "state": "PENDING" }
  ]
}`

func TestParse(t *testing.T) {
	s, err := Parse([]byte(example))
	if err != nil {
		t.Fatal(err)
	}
	if s.Message != "Building report" || *s.Progress != 0.45 || len(s.Stages) != 3 {
		t.Fatalf("got %+v", s)
	}
	fetch := s.Stages[0]
	if fetch.State != Success || fetch.EndedAt.Sub(*fetch.StartedAt) != 14*time.Second {
		t.Errorf("fetch = %+v", fetch)
	}
	if b := s.Stages[1]; b.Message != "page 12/30" || *b.Progress != 0.4 {
		t.Errorf("build = %+v", b)
	}
}

func TestParseErrors(t *testing.T) {
	for name, tc := range map[string]struct{ json, want string }{
		"not json":       {`stages: []`, "status:"},
		"trailing data":  {`{"schema_version":1,"stages":[]} {}`, "unexpected data"},
		"version":        {`{"schema_version":2,"stages":[]}`, "schema_version must be 1"},
		"missing state":  {`{"schema_version":1,"stages":[{"id":"a"}]}`, "unknown state"},
		"bad state":      {`{"schema_version":1,"stages":[{"id":"a","state":"DONE"}]}`, `unknown state "DONE"`},
		"bad id":         {`{"schema_version":1,"stages":[{"id":"a b","state":"PENDING"}]}`, "invalid id"},
		"duplicate id":   {`{"schema_version":1,"stages":[{"id":"a","state":"PENDING"},{"id":"a","state":"PENDING"}]}`, "twice"},
		"progress":       {`{"schema_version":1,"progress":1.5,"stages":[]}`, "between 0 and 1"},
		"stage progress": {`{"schema_version":1,"stages":[{"id":"a","state":"RUNNING","progress":-1}]}`, "between 0 and 1"},
		"wrong type":     {`{"schema_version":1,"stages":{}}`, "status:"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Parse([]byte(tc.json))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want %q", err, tc.want)
			}
		})
	}
}

func states(stages []Stage) string {
	var b []string
	for _, s := range stages {
		b = append(b, s.ID+":"+s.Name+":"+string(s.State))
	}
	return strings.Join(b, " ")
}

func TestView(t *testing.T) {
	declared := []task.Stage{{ID: "fetch", Name: "Fetch data"}, {ID: "build", Name: "Build report"}, {ID: "upload", Name: "Upload"}}
	st, err := Parse([]byte(example))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		st    *Status
		ended bool
		want  string
	}{
		{"declared before status", nil, false, "fetch:Fetch data:PENDING build:Build report:PENDING upload:Upload:PENDING"},
		{"declared after a run without status", nil, true, "fetch:Fetch data:SKIPPED build:Build report:SKIPPED upload:Upload:SKIPPED"},
		{"status with names filled in", st, false, "fetch:Fetch data:SUCCESS build:Build report:RUNNING upload:Upload:PENDING"},
		{"status after the run ended", st, true, "fetch:Fetch data:SUCCESS build:Build report:UNKNOWN upload:Upload:SKIPPED"},
		{"empty status uses declared", &Status{SchemaVersion: 1}, false, "fetch:Fetch data:PENDING build:Build report:PENDING upload:Upload:PENDING"},
	} {
		if got := states(View(declared, tc.st, tc.ended)); got != tc.want {
			t.Errorf("%s:\n got %s\nwant %s", tc.name, got, tc.want)
		}
	}
	// Undeclared stages fall back to their ID; the input is not modified.
	got := View(nil, st, true)
	if states(got) != "fetch:Fetch data:SUCCESS build:build:UNKNOWN upload:upload:SKIPPED" || st.Stages[1].State != Running {
		t.Errorf("got %s; input stage 1 = %s", states(got), st.Stages[1].State)
	}
	if View(nil, nil, false) != nil {
		t.Error("no stages at all should give nil")
	}
}

func TestTracker(t *testing.T) {
	path := filepath.Join(t.TempDir(), "status.json")
	tr := &Tracker{Path: path}
	if tr.Poll() || tr.Last != nil {
		t.Fatal("missing file reported a change")
	}
	write := func(s string) {
		t.Helper()
		tmp := path + ".tmp"
		if err := os.WriteFile(tmp, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(tmp, path); err != nil {
			t.Fatal(err)
		}
	}
	write(example)
	if !tr.Poll() || tr.Last == nil || tr.Err != nil {
		t.Fatalf("after first write: %+v", tr)
	}
	if tr.Poll() {
		t.Error("unchanged file reported a change")
	}
	write(`{"schema_version":1,"stages":[{"id":"x","state":"BROKEN"}]}`)
	if !tr.Poll() || tr.Err == nil || tr.Last == nil || len(tr.Last.Stages) != 3 {
		t.Errorf("broken file must keep the last good status: %+v", tr)
	}
	write(`{"schema_version":1,"stages":[]}`)
	if !tr.Poll() || tr.Err != nil || len(tr.Last.Stages) != 0 {
		t.Errorf("after repair: %+v", tr)
	}
}

func writeSchema(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "status.schema")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

const taskSchema = `{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "$ref": "https://github.com/jvzantvoort/admingui/schemas/status.schema.json",
  "required": ["invoices"],
  "properties": {
    "invoices": { "type": "integer", "minimum": 0 },
    "stages": { "items": { "properties": { "id": { "enum": ["fetch", "build", "upload"] } } } }
  }
}`

func TestValidateAgainstSchema(t *testing.T) {
	if err := ValidateAgainstSchema([]byte(example), ""); err != nil {
		t.Errorf("base schema: %v", err)
	}
	if err := ValidateAgainstSchema([]byte(`{"schema_version":1,"stages":[{"id":"a","state":"DONE"}]}`), ""); err == nil {
		t.Error("base schema accepted an unknown state")
	}

	path := writeSchema(t, taskSchema)
	if err := ValidateAgainstSchema([]byte(example), path); err != nil {
		t.Errorf("task schema: %v", err)
	}
	for name, doc := range map[string]string{
		"missing task field": `{"schema_version":1,"stages":[]}`,
		"undeclared stage":   `{"schema_version":1,"invoices":1,"stages":[{"id":"other","state":"PENDING"}]}`,
		"base rule violated": `{"schema_version":1,"invoices":1,"stages":[{"id":"fetch","state":"DONE"}]}`,
	} {
		if err := ValidateAgainstSchema([]byte(doc), path); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestCompileSchemaErrors(t *testing.T) {
	for name, content := range map[string]string{
		"not json":            `{`,
		"unresolvable ref":    `{"$ref": "status.schema.json"}`,
		"invalid keyword use": `{"type": 12}`,
	} {
		if _, err := CompileSchema(writeSchema(t, content)); err == nil {
			t.Errorf("%s: compiled", name)
		}
	}
}
