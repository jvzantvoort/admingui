package runlog

import (
	"fmt"
	"slices"
	"strings"
)

// FormatOptions controls Format.
type FormatOptions struct {
	Color      bool // ANSI colours by severity
	Attributes bool // append key=value attributes
}

// ANSI colours per severity class; the GUI uses its own theme colours.
var ansiColors = map[Severity]string{
	SeverityTrace: "\x1b[90m", // grey
	SeverityDebug: "\x1b[90m",
	SeverityWarn:  "\x1b[33m", // amber
	SeverityError: "\x1b[31m", // red
	SeverityFatal: "\x1b[1;31m",
}

const ansiReset = "\x1b[0m"

// Format renders a record as one line for a terminal:
//
//	15:04:05.000 INFO  fetch  Fetched 1243 invoices  invoice.count=1243
func Format(r Record, o FormatOptions) string {
	var b strings.Builder
	b.WriteString(r.Time.Local().Format("15:04:05.000"))
	b.WriteByte(' ')
	sev := "-"
	if r.Severity != SeverityUnspecified {
		sev = r.Severity.String()
	}
	fmt.Fprintf(&b, "%-5s ", sev)
	if r.Stage != "" {
		b.WriteString(r.Stage)
		b.WriteString("  ")
	}
	if r.Stream == "admingui" {
		b.WriteString("admingui: ")
	}
	b.WriteString(r.Body)
	if o.Attributes && len(r.Attributes) > 0 {
		keys := make([]string, 0, len(r.Attributes))
		for k := range r.Attributes {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		b.WriteString(" ")
		for _, k := range keys {
			fmt.Fprintf(&b, " %s=%s", k, renderValue(r.Attributes[k]))
		}
	}
	line := b.String()
	if c, ok := ansiColors[r.Severity.Class()]; ok && o.Color {
		line = c + line + ansiReset
	}
	return line
}
