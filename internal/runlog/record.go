// Package runlog reads task logging: the structured logging.jsonl a task writes and the
// console.jsonl the supervisor captures (docs/DESIGN.md section 8).
//
// Parsing is best effort. Field names follow the OTLP log data model, flattened, but
// common aliases are accepted so that existing loggers work unchanged (msg, message,
// level, ts, @timestamp, traceId, ...). Lines that are not JSON become plain records.
package runlog

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Severity is an OTLP severity number: 0 (unspecified) or 1-24.
type Severity int

// Base numbers of the OTLP severity ranges. Each range has four steps (e.g. INFO..INFO4).
const (
	SeverityUnspecified Severity = 0
	SeverityTrace       Severity = 1
	SeverityDebug       Severity = 5
	SeverityInfo        Severity = 9
	SeverityWarn        Severity = 13
	SeverityError       Severity = 17
	SeverityFatal       Severity = 21
)

var severityNames = []string{"TRACE", "DEBUG", "INFO", "WARN", "ERROR", "FATAL"}

// Class returns the base of the severity's range (TRACE, DEBUG, ..., FATAL), which is
// what colouring and filtering use.
func (s Severity) Class() Severity {
	if s < 1 || s > 24 {
		return SeverityUnspecified
	}
	return (s-1)/4*4 + 1
}

// String returns the OTLP short name, such as INFO or WARN2.
func (s Severity) String() string {
	if s < 1 || s > 24 {
		return "UNSPECIFIED"
	}
	name := severityNames[(s-1)/4]
	if step := (s-1)%4 + 1; step > 1 {
		name += strconv.Itoa(int(step))
	}
	return name
}

// ParseSeverity maps a level name to a severity. It knows the OTLP names (with optional
// step: INFO2), syslog names and common abbreviations.
func ParseSeverity(s string) (Severity, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	step := 0
	if n := len(s); n > 1 && s[n-1] >= '2' && s[n-1] <= '4' {
		step = int(s[n-1]-'0') - 1
		s = s[:n-1]
	}
	var base Severity
	switch s {
	case "trace", "trc", "finest":
		base = SeverityTrace
	case "debug", "dbg", "fine", "verbose":
		base = SeverityDebug
	case "info", "inf", "information", "informational", "notice":
		base = SeverityInfo
	case "warn", "wrn", "warning":
		base = SeverityWarn
	case "error", "err", "eror":
		base = SeverityError
	case "fatal", "ftl", "critical", "crit", "alert", "emerg", "emergency", "panic", "dpanic":
		base = SeverityFatal
	default:
		return SeverityUnspecified, false
	}
	return base + Severity(step), true
}

// severityFromNumber interprets a numeric level: pino/bunyan levels (10..60) or an OTLP
// severity number (1..24).
func severityFromNumber(n float64) (Severity, bool) {
	switch n {
	case 10:
		return SeverityTrace, true
	case 20:
		return SeverityDebug, true
	case 30:
		return SeverityInfo, true
	case 40:
		return SeverityWarn, true
	case 50:
		return SeverityError, true
	case 60:
		return SeverityFatal, true
	}
	if n >= 1 && n <= 24 && n == math.Trunc(n) {
		return Severity(n), true
	}
	return SeverityUnspecified, false
}

// Source says which file a record came from.
type Source string

// Record sources.
const (
	SourceLog     Source = "log"     // logging.jsonl, written by the task
	SourceConsole Source = "console" // console.jsonl, captured by the supervisor
)

// Record is one log record.
type Record struct {
	Time         time.Time
	TimeObserved bool // Time is when admingui read the line: the record had no usable time
	Severity     Severity
	Body         string
	TraceID      string
	SpanID       string
	ParentSpanID string
	Stage        string
	Attributes   map[string]any
	Resource     map[string]any

	Source Source
	Stream string // console records: stdout, stderr or admingui
	Raw    string // the line as read
}

var (
	traceIDRE = regexp.MustCompile(`^[0-9a-f]{32}$`)
	spanIDRE  = regexp.MustCompile(`^[0-9a-f]{16}$`)
)

// Field aliases, in order of preference.
var (
	timeKeys     = []string{"time", "timestamp", "ts", "@timestamp", "time_unix_nano", "timeUnixNano", "asctime"}
	severityKeys = []string{"severity_text", "severityText", "level", "lvl", "severity", "levelname", "loglevel", "log.level"}
	sevNumKeys   = []string{"severity_number", "severityNumber"}
	bodyKeys     = []string{"body", "msg", "message"}
	traceKeys    = []string{"trace_id", "traceId", "traceid", "trace.id"}
	spanKeys     = []string{"span_id", "spanId", "spanid", "span.id"}
	parentKeys   = []string{"parent_span_id", "parentSpanId"}
	stageKeys    = []string{"stage"}
	attrKeys     = []string{"attributes"}
	resourceKeys = []string{"resource"}
)

// ParseLine parses one line of logging.jsonl. observed is used as the time when the
// record has none. It never fails: a line that is not a JSON object becomes a record
// with the line as body.
func ParseLine(line string, observed time.Time) Record {
	r, ok := parseObject(line, observed)
	if !ok {
		r = Record{Time: observed, TimeObserved: true, Body: line}
	}
	r.Source, r.Raw = SourceLog, line
	return r
}

// parseObject parses a JSON object log record. ok is false if line is not a JSON object.
func parseObject(line string, observed time.Time) (Record, bool) {
	trimmed := strings.TrimSpace(line)
	if !strings.HasPrefix(trimmed, "{") {
		return Record{}, false
	}
	var obj map[string]any
	dec := json.NewDecoder(strings.NewReader(trimmed))
	dec.UseNumber()
	if err := dec.Decode(&obj); err != nil || dec.More() {
		return Record{}, false
	}

	r := Record{Time: observed, TimeObserved: true}
	used := map[string]bool{}
	take := func(keys []string) (any, bool) {
		for _, k := range keys {
			if v, ok := obj[k]; ok {
				used[k] = true
				return v, true
			}
		}
		return nil, false
	}
	takeString := func(keys []string) string {
		v, ok := take(keys)
		if !ok {
			return ""
		}
		s, _ := v.(string)
		return s
	}

	if v, ok := take(timeKeys); ok {
		if t, ok := parseTime(v); ok {
			r.Time, r.TimeObserved = t, false
		}
	}
	if v, ok := take(sevNumKeys); ok {
		if n, err := toFloat(v); err == nil {
			r.Severity, _ = severityFromNumber(n)
		}
	}
	if v, ok := take(severityKeys); ok {
		switch x := v.(type) {
		case string:
			if s, ok := ParseSeverity(x); ok {
				r.Severity = s
			}
		case json.Number:
			if n, err := x.Float64(); err == nil && r.Severity == SeverityUnspecified {
				r.Severity, _ = severityFromNumber(n)
			}
		}
	}
	if v, ok := take(bodyKeys); ok {
		r.Body = renderValue(v)
	}
	r.TraceID = normaliseID(takeString(traceKeys), traceIDRE)
	r.SpanID = normaliseID(takeString(spanKeys), spanIDRE)
	r.ParentSpanID = normaliseID(takeString(parentKeys), spanIDRE)
	r.Stage = takeString(stageKeys)
	if v, ok := take(attrKeys); ok {
		r.Attributes, _ = v.(map[string]any)
	}
	if v, ok := take(resourceKeys); ok {
		r.Resource, _ = v.(map[string]any)
	}
	for k, v := range obj {
		if used[k] {
			continue
		}
		if r.Attributes == nil {
			r.Attributes = map[string]any{}
		}
		if _, clash := r.Attributes[k]; !clash {
			r.Attributes[k] = v
		}
	}
	return r, true
}

// normaliseID lower-cases a hex ID and drops it if it is not a valid, non-zero ID.
func normaliseID(s string, re *regexp.Regexp) string {
	s = strings.ToLower(s)
	if !re.MatchString(s) || strings.Trim(s, "0") == "" {
		return ""
	}
	return s
}

// renderValue turns a JSON value into display text: strings as they are, OTLP
// {"stringValue": …} unwrapped, everything else as compact JSON.
func renderValue(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	if m, ok := v.(map[string]any); ok && len(m) == 1 {
		if s, ok := m["stringValue"].(string); ok {
			return s
		}
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return fmt.Sprint(v)
	}
	return strings.TrimSuffix(buf.String(), "\n")
}

func toFloat(v any) (float64, error) {
	switch x := v.(type) {
	case json.Number:
		return x.Float64()
	case string:
		return strconv.ParseFloat(x, 64)
	}
	return 0, fmt.Errorf("not a number: %v", v)
}

var timeLayouts = []string{
	time.RFC3339Nano,
	"2006-01-02T15:04:05.999999999Z0700",
	"2006-01-02 15:04:05.999999999Z07:00",
	"2006-01-02 15:04:05.999999999",
	"2006-01-02T15:04:05.999999999",
	"2006-01-02 15:04:05,999999999", // Python logging's asctime
}

// parseTime accepts RFC 3339 and similar strings (without zone: local time) and Unix
// times in seconds, milliseconds, microseconds or nanoseconds.
func parseTime(v any) (time.Time, bool) {
	if s, ok := v.(string); ok {
		for _, layout := range timeLayouts {
			if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
				return t, true
			}
		}
	}
	// Integers are converted exactly: a float64 cannot hold nanoseconds since 1970.
	var text string
	switch x := v.(type) {
	case json.Number:
		text = x.String()
	case string:
		text = x
	}
	if i, err := strconv.ParseInt(text, 10, 64); err == nil && i > 0 {
		switch {
		case i >= 1e17:
			return time.Unix(0, i), true
		case i >= 1e14:
			return time.UnixMicro(i), true
		case i >= 1e11:
			return time.UnixMilli(i), true
		default:
			return time.Unix(i, 0), true
		}
	}
	n, err := toFloat(v)
	if err != nil || n <= 0 || math.IsInf(n, 0) || n > 1e19 {
		return time.Time{}, false
	}
	switch {
	case n >= 1e17: // nanoseconds
		return time.Unix(0, int64(n)), true
	case n >= 1e14: // microseconds
		return time.UnixMicro(int64(n)), true
	case n >= 1e11: // milliseconds
		return time.UnixMilli(int64(n)), true
	default: // seconds, possibly fractional
		sec, frac := math.Modf(n)
		return time.Unix(int64(sec), int64(frac*1e9)), true
	}
}

// consoleLine is the format of console.jsonl.
type consoleLine struct {
	Time   time.Time `json:"time"`
	Stream string    `json:"stream"`
	Body   string    `json:"body"`
}

// ParseConsoleLine parses one line of console.jsonl. Output lines that are themselves
// structured log records are parsed as such. Other stderr lines are WARN; admingui's own
// notes are INFO; plain stdout has no severity.
func ParseConsoleLine(line string, observed time.Time) Record {
	var c consoleLine
	if err := json.Unmarshal([]byte(line), &c); err != nil || c.Stream == "" {
		r := ParseLine(line, observed)
		r.Source = SourceConsole
		return r
	}
	r, structured := parseObject(c.Body, c.Time)
	if structured && r.TimeObserved {
		r.TimeObserved = false // the capture time is a real time for this line
	}
	if !structured {
		r = Record{Time: c.Time, Body: c.Body}
		switch c.Stream {
		case "stderr":
			r.Severity = SeverityWarn
		case "admingui":
			r.Severity = SeverityInfo
		}
	}
	if r.Time.IsZero() {
		r.Time, r.TimeObserved = observed, true
	}
	r.Source, r.Stream, r.Raw = SourceConsole, c.Stream, line
	return r
}
