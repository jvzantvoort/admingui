package runlog

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var observed = time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

const runTrace = "01a289f0dfae74dfab39385d9a3007cf"

func TestSeverity(t *testing.T) {
	for in, want := range map[string]string{
		"info": "INFO", "INFO": "INFO", "Warning": "WARN", "err": "ERROR", "critical": "FATAL",
		"notice": "INFO", "debug2": "DEBUG2", "INFO4": "INFO4", "trace": "TRACE", "panic": "FATAL",
	} {
		s, ok := ParseSeverity(in)
		if !ok || s.String() != want {
			t.Errorf("ParseSeverity(%q) = %v %v, want %s", in, s, ok, want)
		}
	}
	if _, ok := ParseSeverity("loud"); ok {
		t.Error("unknown level accepted")
	}
	if got := Severity(15).Class(); got != SeverityWarn {
		t.Errorf("Class(15) = %v", got)
	}
	if got := Severity(0).String(); got != "UNSPECIFIED" {
		t.Errorf("String(0) = %s", got)
	}
}

// Lines as real loggers write them.
func TestParseLineRealLoggers(t *testing.T) {
	tests := []struct {
		name     string
		line     string
		time     string // RFC 3339 in UTC; empty: observed time
		severity string
		body     string
		attrs    map[string]string // expected attributes, rendered
	}{
		{name: "admingui format",
			line: `{"time":"2026-12-18T14:02:12.345678Z","severity_text":"INFO","severity_number":9,"body":"Fetched 1243 invoices","trace_id":"0193F2A85C1E7B3A9F002D1E8A7C4B10","span_id":"a1b2c3d4e5f60718","stage":"fetch","attributes":{"invoice.count":1243}}`,
			time: "2026-12-18T14:02:12.345678Z", severity: "INFO", body: "Fetched 1243 invoices",
			attrs: map[string]string{"invoice.count": "1243"}},
		{name: "go slog",
			line: `{"time":"2026-12-18T15:04:05.123456+01:00","level":"WARN","msg":"disk almost full","pct":91.5}`,
			time: "2026-12-18T14:04:05.123456Z", severity: "WARN", body: "disk almost full",
			attrs: map[string]string{"pct": "91.5"}},
		{name: "logrus",
			line: `{"level":"warning","msg":"retrying","time":"2026-12-18T15:04:05+01:00","attempt":2}`,
			time: "2026-12-18T14:04:05Z", severity: "WARN", body: "retrying", attrs: map[string]string{"attempt": "2"}},
		{name: "zap",
			line: `{"level":"error","ts":1797602645.5,"caller":"main.go:12","msg":"boom"}`,
			time: "2026-12-18T14:04:05.5Z", severity: "ERROR", body: "boom", attrs: map[string]string{"caller": "main.go:12"}},
		{name: "pino",
			line: `{"level":30,"time":1797602645123,"pid":42,"hostname":"ws01","msg":"started"}`,
			time: "2026-12-18T14:04:05.123Z", severity: "INFO", body: "started", attrs: map[string]string{"pid": "42", "hostname": "ws01"}},
		{name: "bunyan",
			line: `{"name":"app","hostname":"ws01","pid":1,"level":50,"msg":"failed","time":"2026-12-18T14:04:05.123Z","v":0}`,
			time: "2026-12-18T14:04:05.123Z", severity: "ERROR", body: "failed"},
		{name: "python json logger",
			line: `{"asctime": "2026-12-18 15:04:05,123", "levelname": "CRITICAL", "message": "out of memory", "name": "worker"}`,
			time: localAsUTC("2026-12-18 15:04:05.123"), severity: "FATAL", body: "out of memory", attrs: map[string]string{"name": "worker"}},
		{name: "elastic ecs",
			line: `{"@timestamp":"2026-12-18T14:04:05.000Z","log.level":"debug","message":"cache hit","trace.id":"0193f2a85c1e7b3a9f002d1e8a7c4b10"}`,
			time: "2026-12-18T14:04:05Z", severity: "DEBUG", body: "cache hit"},
		{name: "otlp json",
			line: `{"timeUnixNano":"1797602645123456789","severityNumber":17,"severityText":"ERROR","body":{"stringValue":"export failed"},"traceId":"0193f2a85c1e7b3a9f002d1e8a7c4b10","spanId":"a1b2c3d4e5f60718"}`,
			time: "2026-12-18T14:04:05.123456789Z", severity: "ERROR", body: "export failed"},
		{name: "otlp number only",
			line: `{"severity_number":14,"body":"x"}`, severity: "WARN2", body: "x"},
		{name: "structured body",
			line: `{"msg":{"rows":3,"table":"invoices"}}`, body: `{"rows":3,"table":"invoices"}`, severity: "UNSPECIFIED"},
		{name: "plain text",
			line: `Downloading invoices <batch 3/10>`, body: "Downloading invoices <batch 3/10>", severity: "UNSPECIFIED"},
		{name: "json array is text",
			line: `[1,2,3]`, body: "[1,2,3]", severity: "UNSPECIFIED"},
		{name: "two objects is text",
			line: `{"msg":"a"} {"msg":"b"}`, body: `{"msg":"a"} {"msg":"b"}`, severity: "UNSPECIFIED"},
		{name: "unknown level",
			line: `{"level":"loud","msg":"x"}`, body: "x", severity: "UNSPECIFIED"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := ParseLine(tc.line, observed)
			wantTime := observed
			if tc.time != "" {
				var err error
				if wantTime, err = time.Parse(time.RFC3339Nano, tc.time); err != nil {
					t.Fatal(err)
				}
			}
			if !r.Time.Equal(wantTime) || r.TimeObserved != (tc.time == "") {
				t.Errorf("time = %s (observed %v), want %s", r.Time.UTC().Format(time.RFC3339Nano), r.TimeObserved, wantTime.Format(time.RFC3339Nano))
			}
			if r.Severity.String() != tc.severity {
				t.Errorf("severity = %s, want %s", r.Severity, tc.severity)
			}
			if r.Body != tc.body {
				t.Errorf("body = %q, want %q", r.Body, tc.body)
			}
			for k, want := range tc.attrs {
				if got := renderValue(r.Attributes[k]); got != want {
					t.Errorf("attribute %s = %q, want %q", k, got, want)
				}
			}
			if r.Source != SourceLog || r.Raw != tc.line {
				t.Errorf("source/raw = %s %q", r.Source, r.Raw)
			}
		})
	}
}

func localAsUTC(s string) string {
	t, _ := time.ParseInLocation("2006-01-02 15:04:05.000", s, time.Local)
	return t.UTC().Format(time.RFC3339Nano)
}

func TestParseLineIDsAndAttributes(t *testing.T) {
	r := ParseLine(`{"msg":"x","trace_id":"0193F2A85C1E7B3A9F002D1E8A7C4B10","span_id":"zz","parent_span_id":"0000000000000000","attributes":{"a":1},"a":2,"b":true,"resource":{"host.name":"ws01"}}`, observed)
	if r.TraceID != "0193f2a85c1e7b3a9f002d1e8a7c4b10" || r.SpanID != "" || r.ParentSpanID != "" {
		t.Errorf("ids = %q %q %q", r.TraceID, r.SpanID, r.ParentSpanID)
	}
	// attributes wins over a top-level key of the same name
	if renderValue(r.Attributes["a"]) != "1" || renderValue(r.Attributes["b"]) != "true" || r.Resource["host.name"] != "ws01" {
		t.Errorf("attributes = %v, resource = %v", r.Attributes, r.Resource)
	}
}

func TestParseConsoleLine(t *testing.T) {
	ts := "2026-12-18T14:00:00Z"
	tests := []struct {
		line, stream, severity, body string
	}{
		{`{"time":"` + ts + `","stream":"stdout","body":"plain output"}`, "stdout", "UNSPECIFIED", "plain output"},
		{`{"time":"` + ts + `","stream":"stderr","body":"something odd"}`, "stderr", "WARN", "something odd"},
		{`{"time":"` + ts + `","stream":"admingui","body":"timed out"}`, "admingui", "INFO", "timed out"},
		{`{"time":"` + ts + `","stream":"stderr","body":"{\"level\":\"error\",\"msg\":\"structured on stderr\"}"}`, "stderr", "ERROR", "structured on stderr"},
		{`{"time":"` + ts + `","stream":"stdout","body":"{\"level\":\"debug\",\"msg\":\"no time\"}"}`, "stdout", "DEBUG", "no time"},
	}
	want, _ := time.Parse(time.RFC3339, ts)
	for _, tc := range tests {
		r := ParseConsoleLine(tc.line, observed)
		if r.Stream != tc.stream || r.Severity.String() != tc.severity || r.Body != tc.body || r.Source != SourceConsole {
			t.Errorf("%s: got stream %s severity %s body %q", tc.line, r.Stream, r.Severity, r.Body)
		}
		if !r.Time.Equal(want) || r.TimeObserved {
			t.Errorf("%s: time = %s observed=%v", tc.line, r.Time, r.TimeObserved)
		}
	}
	if r := ParseConsoleLine("not json", observed); r.Body != "not json" || r.Source != SourceConsole || !r.TimeObserved {
		t.Errorf("garbage console line: %+v", r)
	}
}

func TestFollower(t *testing.T) {
	dir := t.TempDir()
	write := func(name, s string) {
		f, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err := f.WriteString(s); err != nil {
			t.Fatal(err)
		}
	}
	f := NewFollower(dir, runTrace)
	f.Now = func() time.Time { return observed }
	if recs, err := f.Poll(); err != nil || len(recs) != 0 {
		t.Fatalf("empty dir: %v %v", recs, err)
	}

	write(ConsoleFile, `{"time":"2026-12-18T10:00:02Z","stream":"stdout","body":"second"}`+"\n")
	write(LogFile, `{"time":"2026-12-18T10:00:01Z","msg":"first","trace_id":"0193f2a85c1e7b3a9f002d1e8a7c4b10"}`+"\n"+`{"time":"2026-12-18T10:00:03Z","msg":"third"}`+"\n"+`{"msg":"part`)
	recs, err := f.Poll()
	if err != nil {
		t.Fatal(err)
	}
	if got := bodies(recs); got != "first,second,third" {
		t.Errorf("order = %s", got)
	}
	if recs[0].TraceID != "0193f2a85c1e7b3a9f002d1e8a7c4b10" || recs[1].TraceID != runTrace {
		t.Errorf("trace ids = %s %s", recs[0].TraceID, recs[1].TraceID)
	}

	write(LogFile, `ial"}`+"\n")
	recs, _ = f.Poll()
	if got := bodies(recs); got != "partial" {
		t.Errorf("completed line = %s", got)
	}

	write(LogFile, "no newline at the end")
	if recs, _ = f.Poll(); len(recs) != 0 {
		t.Errorf("partial line returned early: %v", recs)
	}
	if got := bodies(f.Flush()); got != "no newline at the end" {
		t.Errorf("Flush = %s", got)
	}

	all, err := ReadAll(dir, runTrace)
	if err != nil || len(all) != 5 {
		t.Errorf("ReadAll: %d records, %v", len(all), err)
	}
}

func bodies(recs []Record) string {
	var b []string
	for _, r := range recs {
		b = append(b, r.Body)
	}
	return strings.Join(b, ",")
}

func TestFormat(t *testing.T) {
	r := ParseLine(`{"time":"2026-12-18T14:02:12.345Z","level":"error","msg":"upload failed","stage":"upload","attributes":{"http.status_code":503,"url":"https://x"}}`, observed)
	plain := Format(r, FormatOptions{Attributes: true})
	wantTime := r.Time.Local().Format("15:04:05.000")
	if want := wantTime + " ERROR upload  upload failed  http.status_code=503 url=https://x"; plain != want {
		t.Errorf("Format = %q\nwant     %q", plain, want)
	}
	colored := Format(r, FormatOptions{Color: true})
	if !strings.HasPrefix(colored, "\x1b[31m") || !strings.HasSuffix(colored, ansiReset) {
		t.Errorf("colour = %q", colored)
	}
	info := Format(ParseConsoleLine(`{"time":"2026-12-18T14:00:00Z","stream":"stdout","body":"hi"}`, observed), FormatOptions{Color: true})
	if strings.Contains(info, "\x1b[") || !strings.HasSuffix(info, " -     hi") {
		t.Errorf("plain stdout = %q", info)
	}
}

func FuzzParseLine(f *testing.F) {
	for _, s := range []string{`{"msg":"x","level":30,"time":1766066645123}`, `{"body":{"stringValue":"x"}}`, "plain", `{"ts":"1e400"}`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, line string) {
		r := ParseLine(line, observed)
		if r.Severity < 0 || r.Severity > 24 {
			t.Fatalf("severity %d", r.Severity)
		}
		_ = Format(r, FormatOptions{Color: true, Attributes: true})
		_ = ParseConsoleLine(line, observed)
	})
}
