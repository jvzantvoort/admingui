package runlog

import (
	"path/filepath"
	"slices"
	"time"

	"github.com/jvzantvoort/admingui/internal/watch"
)

// File names in a run directory (kept in step with package runner).
const (
	LogFile     = "logging.jsonl"
	ConsoleFile = "console.jsonl"
)

// maxReadPerPoll caps how much of each file one Poll reads, so a large log is loaded
// over several polls and a caller on a UI thread stays responsive.
const maxReadPerPoll = 4 << 20

// Follower reads new records from a run's logging.jsonl and console.jsonl.
type Follower struct {
	// TraceID is given to records without a trace ID: normally the run's trace ID.
	TraceID string
	// Now returns the current time. Default: time.Now.
	Now func() time.Time

	log, console watch.Tailer
}

// NewFollower follows the log files of a run directory.
func NewFollower(runDir, traceID string) *Follower {
	return &Follower{
		TraceID: traceID,
		log:     watch.Tailer{Path: filepath.Join(runDir, LogFile), MaxRead: maxReadPerPoll},
		console: watch.Tailer{Path: filepath.Join(runDir, ConsoleFile), MaxRead: maxReadPerPoll},
	}
}

// Poll returns the records written since the previous call, ordered by time. Records
// from different polls are not reordered: a record that arrives late with an early time
// comes in a later batch.
func (f *Follower) Poll() ([]Record, error) {
	now := time.Now
	if f.Now != nil {
		now = f.Now
	}
	t := now()
	logLines, err := f.log.Poll()
	if err != nil {
		return nil, err
	}
	consoleLines, err := f.console.Poll()
	if err != nil {
		return nil, err
	}
	return f.records(logLines, consoleLines, t), nil
}

// Flush returns records for partial last lines. Call it once the run has ended, since
// a task may end without writing a final newline.
func (f *Follower) Flush() []Record {
	var logLines, consoleLines []string
	if s, ok := f.log.Flush(); ok {
		logLines = append(logLines, s)
	}
	if s, ok := f.console.Flush(); ok {
		consoleLines = append(consoleLines, s)
	}
	t := time.Now()
	if f.Now != nil {
		t = f.Now()
	}
	return f.records(logLines, consoleLines, t)
}

func (f *Follower) records(logLines, consoleLines []string, observed time.Time) []Record {
	out := make([]Record, 0, len(logLines)+len(consoleLines))
	for _, l := range logLines {
		if l != "" {
			out = append(out, ParseLine(l, observed))
		}
	}
	for _, l := range consoleLines {
		if l != "" {
			out = append(out, ParseConsoleLine(l, observed))
		}
	}
	for i := range out {
		if out[i].TraceID == "" {
			out[i].TraceID = f.TraceID
		}
	}
	slices.SortStableFunc(out, func(a, b Record) int { return a.Time.Compare(b.Time) })
	return out
}

// ReadAll reads every record of a finished run, ordered by time.
func ReadAll(runDir, traceID string) ([]Record, error) {
	f := NewFollower(runDir, traceID)
	f.log.MaxRead, f.console.MaxRead = 0, 0
	recs, err := f.Poll()
	if err != nil {
		return nil, err
	}
	recs = append(recs, f.Flush()...)
	slices.SortStableFunc(recs, func(a, b Record) int { return a.Time.Compare(b.Time) })
	return recs, nil
}
