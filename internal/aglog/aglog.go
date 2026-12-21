// Package aglog implements the aglog command: it writes log records to
// $ADMINGUI_LOG_FILE and updates $ADMINGUI_STATUS_FILE for a task (TASK_CONTRACT.md
// §5, §6). The bash helper library is built on it, and tasks in any language can run it.
//
// status.json is the only state: every status command reads it, changes it and writes
// it back atomically while holding a lock on its directory, so commands run from
// subshells, background jobs or other processes of the task all see each other's
// changes. Log records are tagged with the stage started last that is still RUNNING.
//
// Outside admingui (no $ADMINGUI_LOG_FILE) log lines go to stderr, and without
// $ADMINGUI_STATUS_FILE the status commands only check their arguments.
package aglog

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Usage is the command's help text.
const Usage = `usage:
  aglog trace|debug|info|warn|error|fatal [--stage ID] [--] MESSAGE [KEY=VALUE]...
  aglog stage start [--] ID [NAME]
  aglog stage end [--] ID [SUCCESS|FAILED|SKIPPED] [MESSAGE]
  aglog stage skip [--] ID [MESSAGE]
  aglog stage message [--] ID MESSAGE
  aglog stage progress [--] ID FRACTION|PERCENT
  aglog stage current
  aglog message [--] MESSAGE
  aglog progress [--] FRACTION|PERCENT

Log records go to $ADMINGUI_LOG_FILE (stderr when it is not set), tagged with the
stage started last that is still RUNNING, or with --stage. The status commands update
$ADMINGUI_STATUS_FILE; stages in $ADMINGUI_STAGES start as PENDING. "stage current"
prints the stage log records are tagged with. Values that look like numbers or
true/false are typed. Progress is 0 to 1, or a percentage such as 40%.
`

// Env is what the command reads from its environment.
type Env struct {
	LogFile    string // $ADMINGUI_LOG_FILE
	StatusFile string // $ADMINGUI_STATUS_FILE
	Stages     string // $ADMINGUI_STAGES
	Now        func() time.Time
	Stdout     io.Writer
	Stderr     io.Writer
}

// EnvFromOS reads Env from the process environment.
func EnvFromOS() Env {
	return Env{
		LogFile:    os.Getenv("ADMINGUI_LOG_FILE"),
		StatusFile: os.Getenv("ADMINGUI_STATUS_FILE"),
		Stages:     os.Getenv("ADMINGUI_STAGES"),
		Now:        time.Now,
		Stdout:     os.Stdout,
		Stderr:     os.Stderr,
	}
}

// usageError is a mistake in the command line: exit status 2.
type usageError struct{ msg string }

func (e usageError) Error() string { return e.msg }

func usagef(format string, a ...any) error { return usageError{fmt.Sprintf(format, a...)} }

// Main runs the command and returns its exit status: 0, 1 for a failure to read or
// write a file, 2 for a bad command line.
func Main(args []string, env Env) int {
	if env.Now == nil {
		env.Now = time.Now
	}
	if env.Stdout == nil {
		env.Stdout = io.Discard
	}
	if env.Stderr == nil {
		env.Stderr = io.Discard
	}
	err := run(args, env)
	var ue usageError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &ue):
		fmt.Fprintf(env.Stderr, "aglog: %v\n", err)
		return 2
	default:
		fmt.Fprintf(env.Stderr, "aglog: %v\n", err)
		return 1
	}
}

var severities = map[string]string{
	"trace": "TRACE", "debug": "DEBUG", "info": "INFO", "warn": "WARN", "error": "ERROR", "fatal": "FATAL",
}

func run(args []string, env Env) error {
	if len(args) == 0 {
		return usagef("no command\n%s", Usage)
	}
	cmd, args := args[0], args[1:]
	if sev, ok := severities[cmd]; ok {
		return logCmd(sev, args, env)
	}
	switch cmd {
	case "help", "-h", "--help":
		_, err := io.WriteString(env.Stdout, Usage)
		return err
	case "stage":
		return stageCmd(args, env)
	case "message":
		args, err := operands(args, 1, 1)
		if err != nil {
			return err
		}
		return update(env, func(s *status) error {
			s.setString("message", args[0])
			return nil
		})
	case "progress":
		args, err := operands(args, 1, 1)
		if err != nil {
			return err
		}
		p, err := parseProgress(args[0])
		if err != nil {
			return err
		}
		return update(env, func(s *status) error {
			s.set("progress", p)
			return nil
		})
	}
	return usagef("unknown command %q\n%s", cmd, Usage)
}

// operands drops a leading "--" and checks the number of operands.
func operands(args []string, lo, hi int) ([]string, error) {
	if len(args) > 0 && args[0] == "--" {
		args = args[1:]
	} else if len(args) > 0 && strings.HasPrefix(args[0], "-") && len(args[0]) > 1 {
		return nil, usagef("unknown option %q (put -- before an operand that starts with -)", args[0])
	}
	if len(args) < lo || len(args) > hi {
		if lo == hi {
			return nil, usagef("want %d operand(s), got %d", lo, len(args))
		}
		return nil, usagef("want %d to %d operands, got %d", lo, hi, len(args))
	}
	return args, nil
}

// --- logging ---

var numberRE = regexp.MustCompile(`^-?(0|[1-9][0-9]*)(\.[0-9]+)?$`)

// typed is a value as JSON: numbers and true/false as such, anything else a string.
func typed(v string) json.RawMessage {
	if numberRE.MatchString(v) || v == "true" || v == "false" {
		return json.RawMessage(v)
	}
	return jsonString(v)
}

func jsonString(s string) json.RawMessage {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s) // a string always encodes
	return bytes.TrimSuffix(b.Bytes(), []byte("\n"))
}

func timestamp(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.000000Z")
}

func logCmd(sev string, args []string, env Env) error {
	stage, haveStage := "", false
	for len(args) > 0 {
		if args[0] == "--" {
			args = args[1:]
			break
		}
		if args[0] == "--stage" && len(args) > 1 {
			stage, haveStage, args = args[1], true, args[2:]
			continue
		}
		if v, ok := strings.CutPrefix(args[0], "--stage="); ok {
			stage, haveStage, args = v, true, args[1:]
			continue
		}
		if strings.HasPrefix(args[0], "-") && len(args[0]) > 1 {
			return usagef("unknown option %q (put -- before a message that starts with -)", args[0])
		}
		break
	}
	if len(args) == 0 {
		return usagef("no message")
	}
	msg, attrs := args[0], args[1:]
	if !haveStage {
		var err error
		if stage, err = currentStage(env); err != nil {
			return err
		}
	}
	now := env.Now()
	if env.LogFile == "" {
		line := now.UTC().Format("15:04:05.000") + " " + fmt.Sprintf("%-5s", sev)
		if stage != "" {
			line += " [" + stage + "]"
		}
		line += " " + msg
		if len(attrs) > 0 {
			line += " " + strings.Join(attrs, " ")
		}
		_, err := fmt.Fprintln(env.Stderr, line)
		return err
	}
	var b bytes.Buffer
	b.WriteString(`{"time":"` + timestamp(now) + `","severity_text":"` + sev + `","body":`)
	b.Write(jsonString(msg))
	if stage != "" {
		b.WriteString(`,"stage":`)
		b.Write(jsonString(stage))
	}
	if len(attrs) > 0 {
		b.WriteString(`,"attributes":{`)
		for i, kv := range attrs {
			key, value, _ := strings.Cut(kv, "=")
			if i > 0 {
				b.WriteByte(',')
			}
			b.Write(jsonString(key))
			b.WriteByte(':')
			b.Write(typed(value))
		}
		b.WriteByte('}')
	}
	b.WriteString("}\n")
	f, err := os.OpenFile(env.LogFile, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
	if err != nil {
		return err
	}
	// One write with O_APPEND: lines from concurrent writers do not interleave.
	_, err = f.Write(b.Bytes())
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// currentStage is the stage started last that is still RUNNING, or "".
func currentStage(env Env) (string, error) {
	if env.StatusFile == "" {
		return "", nil
	}
	s, err := readStatus(env)
	if err != nil {
		return "", err
	}
	id, last := "", ""
	for _, st := range s.stages {
		if st.str("state") != "RUNNING" {
			continue
		}
		// RFC 3339 UTC times with the same precision sort as strings; on a tie the
		// later stage in the list wins.
		if started := st.str("started_at"); id == "" || started >= last {
			id, last = st.str("id"), started
		}
	}
	return id, nil
}

// --- status ---

var stageIDRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

func checkID(id string) error {
	if !stageIDRE.MatchString(id) {
		return usagef("invalid stage ID %q (letters, digits, \".\", \"_\" and \"-\", starting with a letter or digit)", id)
	}
	return nil
}

var percentRE = regexp.MustCompile(`^([0-9]{1,3})%$`)
var fractionRE = regexp.MustCompile(`^(0(\.[0-9]+)?|1(\.0+)?|\.[0-9]+)$`)

// parseProgress reads 0.45, 1 or 45% as JSON.
func parseProgress(p string) (json.RawMessage, error) {
	if m := percentRE.FindStringSubmatch(p); m != nil {
		if n, _ := strconv.Atoi(m[1]); n <= 100 {
			return json.RawMessage(strconv.FormatFloat(float64(n)/100, 'f', -1, 64)), nil
		}
	}
	if fractionRE.MatchString(p) {
		f, err := strconv.ParseFloat(p, 64)
		if err == nil {
			return json.RawMessage(strconv.FormatFloat(f, 'f', -1, 64)), nil
		}
	}
	return nil, usagef("progress must be between 0 and 1, or a percentage: %q", p)
}

func stageCmd(args []string, env Env) error {
	if len(args) == 0 {
		return usagef("stage: no subcommand\n%s", Usage)
	}
	sub, args := args[0], args[1:]
	if sub == "current" {
		if _, err := operands(args, 0, 0); err != nil {
			return err
		}
		id, err := currentStage(env)
		if err != nil {
			return err
		}
		if id != "" {
			_, err = fmt.Fprintln(env.Stdout, id)
		}
		return err
	}
	var change func(st *object, now string) error
	switch sub {
	case "start":
		ops, err := operands(args, 1, 2)
		if err != nil {
			return err
		}
		args = ops
		change = func(st *object, now string) error {
			if len(ops) == 2 {
				st.setString("name", ops[1])
			}
			st.setString("state", "RUNNING")
			st.setString("started_at", now)
			st.del("ended_at")
			st.del("progress")
			return nil
		}
	case "end", "skip":
		lo, hi := 1, 3
		if sub == "skip" {
			hi = 2
		}
		ops, err := operands(args, lo, hi)
		if err != nil {
			return err
		}
		args = ops
		state, msg := "SUCCESS", ops[1:]
		if sub == "skip" {
			state = "SKIPPED"
		} else if len(ops) > 1 {
			state, msg = ops[1], ops[2:]
		}
		if !slices.Contains([]string{"SUCCESS", "FAILED", "SKIPPED"}, state) {
			return usagef("stage end: state must be SUCCESS, FAILED or SKIPPED, not %q", state)
		}
		change = func(st *object, now string) error {
			st.setString("state", state)
			st.setString("ended_at", now)
			if len(msg) > 0 {
				st.setString("message", msg[0])
			}
			if state == "SUCCESS" {
				st.del("progress")
			}
			return nil
		}
	case "message":
		ops, err := operands(args, 2, 2)
		if err != nil {
			return err
		}
		args = ops
		change = func(st *object, _ string) error {
			st.setString("message", ops[1])
			return nil
		}
	case "progress":
		ops, err := operands(args, 2, 2)
		if err != nil {
			return err
		}
		args = ops
		p, err := parseProgress(ops[1])
		if err != nil {
			return err
		}
		change = func(st *object, _ string) error {
			st.set("progress", p)
			return nil
		}
	default:
		return usagef("unknown stage subcommand %q\n%s", sub, Usage)
	}
	id := args[0]
	if err := checkID(id); err != nil {
		return err
	}
	return update(env, func(s *status) error {
		return change(s.stage(id), timestamp(env.Now()))
	})
}

// status is status.json, read with its key order and unknown fields kept.
type status struct {
	object
	stages []*object
}

func (s *status) stage(id string) *object {
	for _, st := range s.stages {
		if st.str("id") == id {
			return st
		}
	}
	st := &object{}
	st.setString("id", id)
	st.setString("state", "PENDING")
	s.stages = append(s.stages, st)
	return st
}

// readStatus reads status.json, or starts one with the declared stages PENDING.
func readStatus(env Env) (*status, error) {
	b, err := os.ReadFile(env.StatusFile)
	if errors.Is(err, os.ErrNotExist) {
		s := &status{}
		s.set("schema_version", json.RawMessage("1"))
		for id := range strings.FieldsSeq(env.Stages) {
			if checkID(id) == nil {
				s.stage(id)
			}
		}
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	s := &status{}
	if err := s.UnmarshalJSON(b); err != nil {
		return nil, fmt.Errorf("%s: %w", env.StatusFile, err)
	}
	if raw, ok := s.get("stages"); ok {
		var list []json.RawMessage
		if err := json.Unmarshal(raw, &list); err != nil {
			return nil, fmt.Errorf("%s: stages: %w", env.StatusFile, err)
		}
		for i, item := range list {
			st := &object{}
			if err := st.UnmarshalJSON(item); err != nil {
				return nil, fmt.Errorf("%s: stages[%d]: %w", env.StatusFile, i, err)
			}
			s.stages = append(s.stages, st)
		}
	}
	return s, nil
}

func (s *status) marshal(now string) []byte {
	s.setString("updated_at", now)
	if _, ok := s.get("schema_version"); !ok {
		s.set("schema_version", json.RawMessage("1"))
	}
	var list bytes.Buffer
	list.WriteByte('[')
	for i, st := range s.stages {
		if i > 0 {
			list.WriteByte(',')
		}
		list.Write(st.marshal())
	}
	list.WriteByte(']')
	s.set("stages", list.Bytes())
	return append(s.object.marshal(), '\n')
}

// update changes status.json under a lock on its directory, and writes it through a
// temporary file that is renamed into place. Without $ADMINGUI_STATUS_FILE it does
// nothing.
func update(env Env, change func(*status) error) error {
	if env.StatusFile == "" {
		return nil
	}
	dir := filepath.Dir(env.StatusFile)
	lock, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := flock(lock); err != nil {
		return fmt.Errorf("lock %s: %w", dir, err)
	}
	s, err := readStatus(env)
	if err != nil {
		return err
	}
	if err := change(s); err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.%d.tmp", env.StatusFile, os.Getpid())
	if err := os.WriteFile(tmp, s.marshal(timestamp(env.Now())), 0o644); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, env.StatusFile); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func flock(f *os.File) error {
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
		if !errors.Is(err, syscall.EINTR) {
			return err
		}
	}
}

// object is a JSON object that keeps its key order.
type object struct {
	keys []string
	vals map[string]json.RawMessage
}

func (o *object) get(k string) (json.RawMessage, bool) {
	v, ok := o.vals[k]
	return v, ok
}

func (o *object) str(k string) string {
	var s string
	if v, ok := o.vals[k]; ok {
		_ = json.Unmarshal(v, &s)
	}
	return s
}

func (o *object) set(k string, v json.RawMessage) {
	if o.vals == nil {
		o.vals = map[string]json.RawMessage{}
	}
	if _, ok := o.vals[k]; !ok {
		o.keys = append(o.keys, k)
	}
	o.vals[k] = v
}

func (o *object) setString(k, v string) { o.set(k, jsonString(v)) }

func (o *object) del(k string) {
	if _, ok := o.vals[k]; ok {
		delete(o.vals, k)
		o.keys = slices.DeleteFunc(o.keys, func(s string) bool { return s == k })
	}
}

func (o *object) UnmarshalJSON(b []byte) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return errors.New("not a JSON object")
	}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return err
		}
		o.set(tok.(string), v)
	}
	_, err = dec.Token()
	return err
}

func (o *object) marshal() []byte {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, k := range o.keys {
		if i > 0 {
			b.WriteByte(',')
		}
		b.Write(jsonString(k))
		b.WriteByte(':')
		b.Write(o.vals[k])
	}
	b.WriteByte('}')
	return b.Bytes()
}
