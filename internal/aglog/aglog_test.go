package aglog

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

type fixture struct {
	t              *testing.T
	env            Env
	stdout, stderr *bytes.Buffer
	now            time.Time
}

func newFixture(t *testing.T, stages string) *fixture {
	dir := t.TempDir()
	f := &fixture{t: t, stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{},
		now: time.Date(2026, 12, 18, 14, 2, 11, 123456789, time.UTC)}
	f.env = Env{
		LogFile:    filepath.Join(dir, "logging.jsonl"),
		StatusFile: filepath.Join(dir, "status.json"),
		Stages:     stages,
		Now: func() time.Time {
			f.now = f.now.Add(time.Second)
			return f.now
		},
		Stdout: f.stdout,
		Stderr: f.stderr,
	}
	return f
}

// run runs aglog and fails the test unless it exits with want.
func (f *fixture) run(want int, args ...string) {
	f.t.Helper()
	f.stderr.Reset()
	if got := Main(args, f.env); got != want {
		f.t.Fatalf("aglog %q: exit %d, want %d; stderr %q", args, got, want, f.stderr)
	}
}

func (f *fixture) records() []map[string]any {
	f.t.Helper()
	b, err := os.ReadFile(f.env.LogFile)
	if err != nil {
		f.t.Fatal(err)
	}
	var out []map[string]any
	for line := range strings.SplitSeq(strings.TrimSuffix(string(b), "\n"), "\n") {
		dec := json.NewDecoder(strings.NewReader(line))
		dec.UseNumber()
		var m map[string]any
		if err := dec.Decode(&m); err != nil {
			f.t.Fatalf("%v: %s", err, line)
		}
		out = append(out, m)
	}
	return out
}

type stage struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	State     string   `json:"state"`
	StartedAt string   `json:"started_at"`
	EndedAt   string   `json:"ended_at"`
	Message   string   `json:"message"`
	Progress  *float64 `json:"progress"`
}

type statusFile struct {
	SchemaVersion int      `json:"schema_version"`
	UpdatedAt     string   `json:"updated_at"`
	Message       string   `json:"message"`
	Progress      *float64 `json:"progress"`
	Stages        []stage  `json:"stages"`
}

func (f *fixture) status() (statusFile, string) {
	f.t.Helper()
	b, err := os.ReadFile(f.env.StatusFile)
	if err != nil {
		f.t.Fatal(err)
	}
	var s statusFile
	if err := json.Unmarshal(b, &s); err != nil {
		f.t.Fatalf("%v: %s", err, b)
	}
	return s, string(b)
}

func (s statusFile) states() string {
	var out []string
	for _, st := range s.Stages {
		out = append(out, st.ID+"="+st.State)
	}
	return strings.Join(out, " ")
}

func TestLogRecord(t *testing.T) {
	f := newFixture(t, "")
	f.run(0, "info", "--", "Fetched <invoices> & more", "count=1243", "ratio=0.5", "neg=-3", "ok=true", "off=false",
		"ver=1.2.3", "lead=007", "empty=", "bare", "quoted key=x=y")
	f.run(0, "warn", "--", "-x starts with a dash")
	recs := f.records()
	if len(recs) != 2 {
		t.Fatalf("%d records", len(recs))
	}
	r := recs[0]
	if r["time"] != "2026-12-18T14:02:12.123456Z" || r["severity_text"] != "INFO" || r["body"] != "Fetched <invoices> & more" {
		t.Errorf("record = %v", r)
	}
	if _, ok := r["stage"]; ok {
		t.Errorf("tagged without a stage: %v", r)
	}
	want := map[string]any{"count": json.Number("1243"), "ratio": json.Number("0.5"), "neg": json.Number("-3"), "ok": true,
		"off": false, "ver": "1.2.3", "lead": "007", "empty": "", "bare": "", "quoted key": "x=y"}
	attrs, _ := r["attributes"].(map[string]any)
	for k, v := range want {
		if attrs[k] != v {
			t.Errorf("attribute %q = %#v, want %#v", k, attrs[k], v)
		}
	}
	b, _ := os.ReadFile(f.env.LogFile)
	if !strings.Contains(string(b), `"body":"Fetched <invoices> & more"`) {
		t.Errorf("HTML-escaped: %s", b)
	}
	if recs[1]["body"] != "-x starts with a dash" || recs[1]["severity_text"] != "WARN" {
		t.Errorf("record 1 = %v", recs[1])
	}
}

func TestLogSeveritiesAndStageTag(t *testing.T) {
	f := newFixture(t, "")
	f.run(0, "stage", "start", "outer")
	f.run(0, "debug", "in outer")
	f.run(0, "stage", "start", "inner")
	f.run(0, "trace", "in inner")
	f.run(0, "error", "--stage", "other", "explicit")
	f.run(0, "fatal", "--stage=", "explicitly none")
	f.run(0, "stage", "current")
	if f.stdout.String() != "inner\n" {
		t.Errorf("stage current = %q", f.stdout)
	}
	f.run(0, "stage", "end", "inner")
	f.run(0, "info", "back in outer")
	f.run(0, "stage", "end", "outer", "FAILED")
	f.run(0, "warn", "after")
	var got []string
	for _, r := range f.records() {
		s, _ := r["stage"].(string)
		got = append(got, fmt.Sprintf("%s:%s", r["severity_text"], s))
	}
	if j := strings.Join(got, " "); j != "DEBUG:outer TRACE:inner ERROR:other FATAL: INFO:outer WARN:" {
		t.Errorf("records = %s", j)
	}
}

// Any string the command line can hold round-trips through the log file.
func TestLogRoundTrip(t *testing.T) {
	f := newFixture(t, "")
	rng := rand.New(rand.NewPCG(1, 2))
	pool := []rune("aZ09 \"\\/'`$!{}[]<>&=\n\r\t\x01\x02\x1b\x1f\x7fé✓🚀\u2028\u00a0")
	var inputs []string
	for range 300 {
		var b strings.Builder
		for range rng.IntN(40) {
			b.WriteRune(pool[rng.IntN(len(pool))])
		}
		inputs = append(inputs, b.String())
		f.run(0, "info", "--", b.String(), "k="+b.String())
	}
	b, _ := os.ReadFile(f.env.LogFile)
	if !utf8.Valid(b) {
		t.Error("invalid UTF-8 in the log file")
	}
	for i, r := range f.records() {
		attrs, _ := r["attributes"].(map[string]any)
		if r["body"] != inputs[i] {
			t.Errorf("body %q, want %q", r["body"], inputs[i])
		}
		if _, isNum := attrs["k"].(json.Number); !isNum && attrs["k"] != inputs[i] {
			t.Errorf("attribute %q, want %q", attrs["k"], inputs[i])
		}
	}
}

func TestStatusLifecycle(t *testing.T) {
	f := newFixture(t, "fetch build upload")
	f.run(0, "message", "Starting")
	s, _ := f.status()
	if s.SchemaVersion != 1 || s.Message != "Starting" || s.states() != "fetch=PENDING build=PENDING upload=PENDING" {
		t.Errorf("initial status = %+v", s)
	}
	f.run(0, "stage", "start", "fetch", "Fetch data")
	f.run(0, "stage", "progress", "fetch", "40%")
	f.run(0, "stage", "message", "fetch", "page 12/30")
	f.run(0, "stage", "end", "fetch", "SUCCESS", "fetched")
	f.run(0, "stage", "start", "extra", "Not declared")
	f.run(0, "stage", "progress", "extra", ".25")
	f.run(0, "stage", "end", "extra", "FAILED", "it broke")
	f.run(0, "stage", "skip", "upload", "dry run")
	f.run(0, "progress", "45%")
	s, raw := f.status()
	if s.states() != "fetch=SUCCESS build=PENDING upload=SKIPPED extra=FAILED" {
		t.Errorf("stages = %s", s.states())
	}
	if s.Progress == nil || *s.Progress != 0.45 || s.UpdatedAt == "" {
		t.Errorf("status = %+v", s)
	}
	fetch := s.Stages[0]
	if fetch.Name != "Fetch data" || fetch.Message != "fetched" || fetch.Progress != nil ||
		fetch.StartedAt == "" || fetch.EndedAt <= fetch.StartedAt {
		t.Errorf("fetch = %+v", fetch)
	}
	if e := s.Stages[3]; e.Name != "Not declared" || e.Message != "it broke" || e.Progress == nil || *e.Progress != 0.25 {
		t.Errorf("extra = %+v", e)
	}
	if !strings.HasPrefix(raw, `{"schema_version":1,`) || !strings.HasSuffix(raw, "}\n") {
		t.Errorf("status.json = %s", raw)
	}
	// Restarting a stage clears its end and progress.
	f.run(0, "stage", "start", "extra")
	s, _ = f.status()
	if e := s.Stages[3]; e.State != "RUNNING" || e.EndedAt != "" || e.Progress != nil || e.Name != "Not declared" {
		t.Errorf("restarted extra = %+v", e)
	}
	entries, _ := os.ReadDir(filepath.Dir(f.env.StatusFile))
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Errorf("temporary file left behind: %s", e.Name())
		}
	}
}

// Fields aglog does not know, and the key order, survive an update.
func TestStatusKeepsUnknownFields(t *testing.T) {
	f := newFixture(t, "ignored-once-the-file-exists")
	orig := `{"schema_version":1,"custom":{"a":[1,2]},"stages":[{"id":"a","state":"PENDING","x-owner":"me"}]}`
	if err := os.WriteFile(f.env.StatusFile, []byte(orig), 0o644); err != nil {
		t.Fatal(err)
	}
	f.run(0, "stage", "start", "a")
	_, raw := f.status()
	for _, want := range []string{`{"schema_version":1,"custom":{"a":[1,2]},"stages":[{"id":"a","state":"RUNNING","x-owner":"me","started_at":`, `"updated_at":`} {
		if !strings.Contains(raw, want) {
			t.Errorf("status.json lacks %s:\n%s", want, raw)
		}
	}
	if strings.Contains(raw, "ignored-once") {
		t.Errorf("declared stages added to an existing file:\n%s", raw)
	}
}

func TestStatusConcurrentUpdates(t *testing.T) {
	f := newFixture(t, "")
	f.env.Stderr = &lockedBuffer{}
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Go(func() {
			if code := Main([]string{"stage", "start", fmt.Sprintf("s%02d", i)}, f.env); code != 0 {
				t.Errorf("s%02d: exit %d", i, code)
			}
		})
	}
	wg.Wait()
	s, _ := f.status()
	if len(s.Stages) != 40 {
		t.Errorf("%d stages after 40 concurrent starts: %s", len(s.Stages), s.states())
	}
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func TestErrors(t *testing.T) {
	f := newFixture(t, "")
	for _, c := range []struct {
		args []string
		err  string
	}{
		{nil, "no command"},
		{[]string{"nope"}, "unknown command"},
		{[]string{"info"}, "no message"},
		{[]string{"info", "--bogus", "x"}, "unknown option"},
		{[]string{"progress", "1.5"}, "between 0 and 1"},
		{[]string{"progress", "101%"}, "between 0 and 1"},
		{[]string{"stage", "progress", "s", "abc"}, "between 0 and 1"},
		{[]string{"stage", "start", "--", "bad id"}, "invalid stage ID"},
		{[]string{"stage", "start", "--", "-x"}, "invalid stage ID"},
		{[]string{"stage", "start", "-x"}, "unknown option"},
		{[]string{"stage", "end", "s", "DONE"}, "must be SUCCESS"},
		{[]string{"stage", "end"}, "operands"},
		{[]string{"stage", "skip", "s", "a", "b"}, "operands"},
		{[]string{"stage", "bogus", "s"}, "unknown stage subcommand"},
	} {
		f.run(2, c.args...)
		if !strings.Contains(f.stderr.String(), c.err) {
			t.Errorf("aglog %q: stderr %q, want %q", c.args, f.stderr, c.err)
		}
	}
	if _, err := os.Stat(f.env.StatusFile); err == nil {
		t.Error("a failed command wrote status.json")
	}
	if err := os.WriteFile(f.env.StatusFile, []byte("not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.run(1, "stage", "start", "s")
	f.run(1, "info", "needs the stage from a broken file")
}

// Outside admingui: readable lines on stderr, and no files.
func TestStandalone(t *testing.T) {
	f := newFixture(t, "a")
	dir := filepath.Dir(f.env.LogFile)
	f.env.LogFile, f.env.StatusFile = "", ""
	f.run(0, "stage", "start", "a")
	f.run(0, "info", "hello", "k=v")
	if got := f.stderr.String(); got != "14:02:12.123 INFO  hello k=v\n" {
		t.Errorf("stderr = %q", got)
	}
	f.run(2, "stage", "start", "--", "bad id")
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("files written: %v", entries)
	}
}

func TestHelp(t *testing.T) {
	f := newFixture(t, "")
	f.run(0, "help")
	if !strings.Contains(f.stdout.String(), "aglog stage start") {
		t.Errorf("help = %q", f.stdout)
	}
}
