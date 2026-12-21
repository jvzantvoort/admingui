package assets_test

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jvzantvoort/admingui/assets"
	"github.com/jvzantvoort/admingui/internal/runlog"
	"github.com/jvzantvoort/admingui/internal/status"
)

// runLib runs script with the library sourced under strict mode. env adds variables; with
// files set, the log and status files are in dir.
type libRun struct {
	dir            string
	stdout, stderr string
	code           int
}

func runLib(t *testing.T, script string, files bool, env ...string) libRun {
	t.Helper()
	dir := t.TempDir()
	lib := filepath.Join(dir, "admingui.sh")
	if err := os.WriteFile(lib, assets.Lib(), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("/bin/bash", "-c", "set -euo pipefail\n. \"$ADMINGUI_LIB\"\n"+script)
	cmd.Env = append([]string{"PATH=/usr/bin:/bin", "ADMINGUI_LIB=" + lib, "ADMINGUI_AGLOG=" + aglogPath, "LC_ALL=C.UTF-8"}, env...)
	if files {
		cmd.Env = append(cmd.Env, "ADMINGUI_LOG_FILE="+dir+"/logging.jsonl", "ADMINGUI_STATUS_FILE="+dir+"/status.json")
	}
	var out, errb strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	r := libRun{dir: dir, stdout: out.String(), stderr: errb.String()}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		r.code = ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return r
}

func (r libRun) records(t *testing.T) []runlog.Record {
	t.Helper()
	f, err := os.Open(filepath.Join(r.dir, "logging.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []runlog.Record
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if !json.Valid(sc.Bytes()) {
			t.Fatalf("not JSON: %s", sc.Text())
		}
		out = append(out, runlog.ParseLine(sc.Text(), time.Now()))
	}
	return out
}

func (r libRun) status(t *testing.T) *status.Status {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(r.dir, "status.json"))
	if err != nil {
		t.Fatal(err)
	}
	// Valid against the base schema, through a task schema that $refs it.
	schema := filepath.Join(r.dir, "status.schema")
	if err := os.WriteFile(schema, []byte(`{"$ref": "`+status.BaseSchemaID+`"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := status.ValidateAgainstSchema(b, schema); err != nil {
		t.Fatalf("status.json against the schema: %v\n%s", err, b)
	}
	st, err := status.Parse(b)
	if err != nil {
		t.Fatalf("%v\n%s", err, b)
	}
	return st
}

const nasty = "quote \" backslash \\ newline\nsecond line\ttab \x01\x1f\x7f $(rm -rf /) `id` ${HOME} 'single' é ✓ 🚀"

func TestLibLogging(t *testing.T) {
	r := runLib(t, `
log_info "$NASTY"
stage_start fetch "Fetch data"
log_warn "in a stage" count=1243 ratio=0.5 neg=-3 ok=true off=false ver=1.2.3 lead=007 empty= bare "quoted key=x"=y "$NASTY=v"
stage_end fetch
log_debug "after the stage"
log_trace t; log_error e; log_fatal f
`, true, "NASTY="+nasty)
	if r.code != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.code, r.stderr)
	}
	recs := r.records(t)
	if len(recs) != 6 {
		t.Fatalf("%d records", len(recs))
	}
	if recs[0].Body != nasty || recs[0].Severity.Class() != runlog.SeverityInfo || recs[0].Stage != "" || recs[0].TimeObserved {
		t.Errorf("record 0 = %+v", recs[0])
	}
	if d := time.Since(recs[0].Time); d < 0 || d > time.Minute {
		t.Errorf("time %v is off by %v", recs[0].Time, d)
	}
	w := recs[1]
	if w.Stage != "fetch" || w.Severity.Class() != runlog.SeverityWarn {
		t.Errorf("record 1 = %+v", w)
	}
	// Numbers come back as json.Number, which keeps their exact text.
	want := map[string]any{"count": json.Number("1243"), "ratio": json.Number("0.5"), "neg": json.Number("-3"), "ok": true, "off": false, "ver": "1.2.3",
		"lead": "007", "empty": "", "bare": "", "quoted key": "x=y", nasty: "v"}
	for k, v := range want {
		if got, ok := w.Attributes[k]; !ok || got != v {
			t.Errorf("attribute %q = %#v (%T), want %#v", k, got, got, v)
		}
	}
	if recs[2].Stage != "" {
		t.Error("records after stage_end are still tagged")
	}
	for i, c := range []runlog.Severity{runlog.SeverityTrace, runlog.SeverityError, runlog.SeverityFatal} {
		if recs[3+i].Severity.Class() != c {
			t.Errorf("record %d severity %v", 3+i, recs[3+i].Severity)
		}
	}
}

func TestLibStatus(t *testing.T) {
	r := runLib(t, `
st() { cat "$ADMINGUI_STATUS_FILE" >/dev/null; }
set_message "Starting $NASTY"
stage_start fetch
stage_progress fetch 40%
stage_message fetch "page 12/30"
stage_end fetch SUCCESS "fetched"
stage_start extra "Not declared"
stage_progress extra .25
stage_end extra FAILED "it broke"
stage_skip upload "dry run"
set_progress 100%
set_progress 1
ls "$(dirname "$ADMINGUI_STATUS_FILE")"
`, true, "ADMINGUI_STAGES=fetch build upload", "NASTY="+nasty)
	if r.code != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.code, r.stderr)
	}
	if strings.Contains(r.stdout, ".tmp") {
		t.Errorf("temporary file left behind: %s", r.stdout)
	}
	st := r.status(t)
	if st.Message != "Starting "+nasty || st.Progress == nil || *st.Progress != 1 {
		t.Errorf("message %q progress %v", st.Message, st.Progress)
	}
	var got []string
	for _, s := range st.Stages {
		got = append(got, s.ID+"="+string(s.State))
	}
	if strings.Join(got, " ") != "fetch=SUCCESS build=PENDING upload=SKIPPED extra=FAILED" {
		t.Errorf("stages = %v", got)
	}
	f := st.Stages[0]
	if f.StartedAt == nil || f.EndedAt == nil || f.EndedAt.Before(*f.StartedAt) || f.Message != "fetched" || f.Progress != nil {
		t.Errorf("fetch = %+v", f)
	}
	if e := st.Stages[3]; e.Name != "Not declared" || e.Message != "it broke" || e.Progress == nil || *e.Progress != 0.25 {
		t.Errorf("extra = %+v", e)
	}
}

func TestLibRunStageAndDie(t *testing.T) {
	r := runLib(t, `
run_stage ok "It works" true
rc=0; run_stage bad "It fails" sh -c 'exit 7' || rc=$?
log_info "run_stage returned $rc"
stage_start last
die "giving up" 4
echo "not reached"
`, true, "ADMINGUI_STAGES=ok bad last")
	if r.code != 4 || strings.Contains(r.stdout, "not reached") {
		t.Fatalf("exit %d, stdout %q, stderr %q", r.code, r.stdout, r.stderr)
	}
	st := r.status(t)
	var got []string
	for _, s := range st.Stages {
		got = append(got, s.ID+"="+string(s.State)+":"+s.Message)
	}
	if strings.Join(got, " ") != "ok=SUCCESS: bad=FAILED:exit status 7 last=FAILED:giving up" {
		t.Errorf("stages = %v", got)
	}
	recs := r.records(t)
	var bodies []string
	for _, rec := range recs {
		bodies = append(bodies, rec.Severity.Class().String()+":"+rec.Body)
	}
	if j := strings.Join(bodies, "|"); !strings.Contains(j, "run_stage returned 7") || !strings.Contains(j, "FATAL:giving up") ||
		!strings.Contains(j, "ERROR:Stage bad failed") {
		t.Errorf("records = %s", j)
	}
}

func TestLibErrors(t *testing.T) {
	for script, wantErr := range map[string]string{
		`set_progress 1.5`:     "between 0 and 1",
		`set_progress 101%`:    "between 0 and 1",
		`stage_progress s abc`: "between 0 and 1",
		`stage_start "bad id"`: "invalid stage ID",
		`stage_end s DONE`:     "must be SUCCESS",
		`stage_start -x`:       "invalid stage ID",
	} {
		r := runLib(t, script+"\necho survived", true)
		// Under set -e a failed call ends the script, with the reason on stderr.
		if r.code == 0 || strings.Contains(r.stdout, "survived") || !strings.Contains(r.stderr, wantErr) {
			t.Errorf("%s: exit %d, stdout %q, stderr %q", script, r.code, r.stdout, r.stderr)
		}
	}
}

// Outside admingui: readable lines on stderr, no files, status calls do nothing. With no
// status.json there is no stage to tag lines with.
func TestLibStandalone(t *testing.T) {
	r := runLib(t, `
stage_start s; log_info "hello" k=v; stage_end s; set_progress 50%; set_message x
run_stage t T true
echo done`, false)
	if r.code != 0 || r.stdout != "done\n" {
		t.Fatalf("exit %d, stdout %q, stderr %q", r.code, r.stdout, r.stderr)
	}
	if !strings.Contains(r.stderr, "INFO  hello k=v") {
		t.Errorf("stderr = %q", r.stderr)
	}
	entries, _ := os.ReadDir(r.dir)
	if len(entries) != 1 {
		t.Errorf("files written: %v", entries)
	}
}

// Sourcing twice is harmless.
func TestLibSourceTwice(t *testing.T) {
	r := runLib(t, `stage_start a; . "$ADMINGUI_LIB"; log_info "still in a"`, true)
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.stderr)
	}
	recs := r.records(t)
	if len(recs) != 1 || recs[0].Stage != "a" || recs[0].TimeObserved || time.Since(recs[0].Time) > time.Minute {
		t.Errorf("%+v", recs)
	}
}

// The status lives in status.json, so subshells, pipelines and background jobs change
// it too, and log records in them are tagged with the stage.
func TestLibSubshells(t *testing.T) {
	r := runLib(t, `
( stage_start sub "In a subshell" )
log_info "tagged from the parent"
echo x | { read -r _; stage_progress sub 50%; }
stage_end sub & wait $!
log_info "after"
`, true, "ADMINGUI_STAGES=sub")
	if r.code != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.code, r.stderr)
	}
	st := r.status(t)
	if len(st.Stages) != 1 || st.Stages[0].State != "SUCCESS" || st.Stages[0].Name != "In a subshell" {
		t.Errorf("stages = %+v", st.Stages)
	}
	recs := r.records(t)
	if len(recs) != 2 || recs[0].Stage != "sub" || recs[1].Stage != "" {
		t.Errorf("records = %+v", recs)
	}
}

// In a TERM trap that runs after a child died of SIGTERM ($? is 143), the functions
// return their own status, so the trap runs to its end under set -e.
func TestLibInTermTrap(t *testing.T) {
	r := runLib(t, `
trap 'log_warn "Stopping"; stage_end s FAILED stopped; echo trap done; exit 143' TERM
stage_start s
bash -c 'kill -TERM $PPID; kill -TERM $$' || true
echo not reached
`, true)
	if r.code != 143 || r.stdout != "trap done\n" {
		t.Fatalf("exit %d, stdout %q, stderr %q", r.code, r.stdout, r.stderr)
	}
	if st := r.status(t); len(st.Stages) != 1 || st.Stages[0].State != "FAILED" || st.Stages[0].Message != "stopped" {
		t.Errorf("stages = %+v", st.Stages)
	}
}

// Without aglog, log lines still reach stderr (the run's console output), with one
// warning, and the status functions do nothing.
func TestLibWithoutAglog(t *testing.T) {
	r := runLib(t, `stage_start s; log_info "hello" k=v; set_progress 50%; run_stage t T true; echo done`, true, "ADMINGUI_AGLOG=")
	if r.code != 0 || r.stdout != "done\n" {
		t.Fatalf("exit %d, stdout %q, stderr %q", r.code, r.stdout, r.stderr)
	}
	if !strings.Contains(r.stderr, "aglog not found") || !strings.Contains(r.stderr, "INFO  hello k=v") {
		t.Errorf("stderr = %q", r.stderr)
	}
	if entries, _ := os.ReadDir(r.dir); len(entries) != 1 {
		t.Errorf("files written: %v", entries)
	}
}

func TestShellcheck(t *testing.T) {
	sc, err := exec.LookPath("shellcheck")
	if err != nil {
		t.Skip("shellcheck not installed")
	}
	files := []string{"lib/admingui.sh", "templates/task/run.sh"}
	scripts, _ := filepath.Glob("examples/*/tasks/*/run.sh")
	files = append(files, scripts...)
	out, err := exec.Command(sc, append([]string{"-s", "bash", "-S", "warning"}, files...)...).CombinedOutput()
	if err != nil {
		t.Errorf("shellcheck: %v\n%s", err, out)
	}
}
