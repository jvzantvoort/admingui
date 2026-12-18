package ui

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"

	"github.com/jvzantvoort/admingui/internal/runlog"
)

// Severity filter choices and the minimum severity each lets through.
var severityChoices = []struct {
	label string
	min   runlog.Severity
}{
	{"All levels", runlog.SeverityUnspecified},
	{"Debug and up", runlog.SeverityDebug},
	{"Info and up", runlog.SeverityInfo},
	{"Warnings and up", runlog.SeverityWarn},
	{"Errors only", runlog.SeverityError},
}

const allStages = "All stages"

// logView is the Logging tab: a virtualised list of records, coloured by severity, with
// filters, a follow switch and a detail pane for the selected record.
type logView struct {
	max int // records kept; older ones are dropped

	all     []runlog.Record
	shown   []int // indices into all that pass the filters
	stages  []string
	dropped int

	minSev      runlog.Severity
	stage       string
	text        string
	showConsole bool
	selected    int // index into all, -1 for none
	cols        *columns

	list         *widget.List
	sevSelect    *widget.Select
	stageSelect  *widget.Select
	filter       *widget.Entry
	follow       *widget.Check
	console      *widget.Check
	detail       *widget.Label
	droppedLabel *widget.Label
	obj          fyne.CanvasObject
}

func newLogView(max int) *logView {
	v := &logView{max: max, showConsole: true, selected: -1, stage: allStages}
	mono := fyne.TextStyle{Monospace: true}
	v.cols = &columns{widths: []float32{textWidth("00:00:00.000", mono), textWidth("ERROR", mono), 0}}

	v.list = widget.NewList(func() int { return len(v.shown) }, v.createRow, v.updateRow)
	v.list.OnSelected = func(id widget.ListItemID) {
		if id >= 0 && id < len(v.shown) {
			v.selected = v.shown[id]
			v.detail.SetText(describeRecord(v.all[v.selected]))
		}
	}

	var labels []string
	for _, c := range severityChoices {
		labels = append(labels, c.label)
	}
	v.sevSelect = widget.NewSelect(labels, func(s string) {
		for _, c := range severityChoices {
			if c.label == s {
				v.minSev = c.min
			}
		}
		v.rebuild()
	})
	v.sevSelect.SetSelectedIndex(0)
	v.stageSelect = widget.NewSelect([]string{allStages}, func(s string) { v.stage = s; v.rebuild() })
	v.stageSelect.SetSelected(allStages)
	v.filter = widget.NewEntry()
	v.filter.SetPlaceHolder("Filter text…")
	v.filter.OnChanged = func(s string) { v.text = strings.ToLower(s); v.rebuild() }
	v.console = widget.NewCheck("Console output", func(b bool) { v.showConsole = b; v.rebuild() })
	v.console.SetChecked(true)
	v.follow = widget.NewCheck("Follow", func(b bool) {
		if b {
			scrollToBottom(v.list)
		}
	})
	v.follow.SetChecked(true)

	v.detail = widget.NewLabel("Select a line to see its details.")
	v.detail.Wrapping = fyne.TextWrapWord
	v.detail.TextStyle = fyne.TextStyle{Monospace: true}
	detailScroll := container.NewVScroll(v.detail)
	detailScroll.SetMinSize(fyne.NewSize(0, 110))
	v.droppedLabel = widget.NewLabel("")
	v.droppedLabel.Importance = widget.LowImportance
	v.droppedLabel.Hide()

	bar := container.NewBorder(nil, nil,
		container.NewHBox(v.sevSelect, v.stageSelect), container.NewHBox(v.console, v.follow), v.filter)
	v.obj = container.NewBorder(container.NewVBox(bar, v.droppedLabel),
		container.NewVBox(widget.NewSeparator(), detailScroll), nil, nil, v.list)
	return v
}

func (v *logView) createRow() fyne.CanvasObject {
	ts, sev, stage, body := monoLabel(""), monoLabel(""), monoLabel(""), monoLabel("")
	stage.Truncation = fyne.TextTruncateEllipsis
	body.Truncation = fyne.TextTruncateEllipsis
	return container.New(v.cols, ts, sev, stage, body)
}

func (v *logView) updateRow(id widget.ListItemID, o fyne.CanvasObject) {
	if id >= len(v.shown) {
		return
	}
	r := v.all[v.shown[id]]
	row := o.(*fyne.Container)
	ts, sev, stage, body := row.Objects[0].(*widget.Label), row.Objects[1].(*widget.Label),
		row.Objects[2].(*widget.Label), row.Objects[3].(*widget.Label)
	relayout(row)

	ts.SetText(r.Time.Local().Format("15:04:05.000"))
	sevText := "     "
	if r.Severity != runlog.SeverityUnspecified {
		sevText = fmt.Sprintf("%-5s", r.Severity.Class())
	}
	imp := severityImportance(r.Severity)
	sev.Importance, body.Importance = imp, imp
	sev.SetText(sevText)
	stage.SetText(r.Stage)
	text := strings.ReplaceAll(r.Body, "\n", " ⏎ ")
	if r.Stream == "admingui" {
		text = "admingui: " + text
	}
	body.SetText(text)
}

// scrollToBottom is List.ScrollToBottom, which panics before the list is first rendered
// (Fyne 2.8.5); ScrollToOffset checks for that and clamps the offset.
func scrollToBottom(l *widget.List) { l.ScrollToOffset(math.MaxFloat32) }

// Reset clears the view for another run.
func (v *logView) Reset() {
	v.all, v.shown, v.stages, v.dropped, v.selected = nil, nil, nil, 0, -1
	v.stageSelect.Options = []string{allStages}
	v.stageSelect.SetSelected(allStages)
	v.cols.widths[2] = 0
	v.detail.SetText("Select a line to see its details.")
	v.droppedLabel.Hide()
	v.list.UnselectAll()
	v.list.Refresh()
}

// Append adds records. When more than max are held, the oldest tenth is dropped.
func (v *logView) Append(recs []runlog.Record) {
	if len(recs) == 0 {
		return
	}
	newStage := false
	for _, r := range recs {
		v.all = append(v.all, r)
		if r.Stage != "" && !slices.Contains(v.stages, r.Stage) {
			v.stages = append(v.stages, r.Stage)
			newStage = true
		}
		if v.matches(r) {
			v.shown = append(v.shown, len(v.all)-1)
		}
	}
	if newStage {
		// The stage column fits the longest stage name, up to 16 characters.
		longest := 0
		for _, s := range v.stages {
			longest = max(longest, min(len(s), 16))
		}
		v.cols.widths[2] = textWidth(strings.Repeat("m", longest), fyne.TextStyle{Monospace: true})
		v.stageSelect.Options = append([]string{allStages}, v.stages...)
		v.stageSelect.Refresh()
	}
	if len(v.all) > v.max {
		drop := len(v.all) - v.max + v.max/10
		v.all = append([]runlog.Record(nil), v.all[drop:]...)
		v.dropped += drop
		v.selected = -1
		v.droppedLabel.SetText(fmt.Sprintf("%d older lines are not shown (ui.log_max_lines); see the log files in the run directory.", v.dropped))
		v.droppedLabel.Show()
		v.rebuild()
		return
	}
	v.list.Refresh()
	if v.follow.Checked {
		scrollToBottom(v.list)
	}
}

func (v *logView) matches(r runlog.Record) bool {
	if r.Source == runlog.SourceConsole && !v.showConsole {
		return false
	}
	sev := r.Severity
	if sev == runlog.SeverityUnspecified {
		sev = runlog.SeverityInfo // plain output counts as info
	}
	if sev < v.minSev {
		return false
	}
	if v.stage != allStages && v.stage != "" && r.Stage != v.stage {
		return false
	}
	return v.text == "" || strings.Contains(strings.ToLower(r.Body), v.text)
}

// rebuild re-applies the filters to all records.
func (v *logView) rebuild() {
	if v.obj == nil {
		return // still being constructed: the callbacks fire while the widgets are set up
	}
	v.shown = v.shown[:0]
	for i, r := range v.all {
		if v.matches(r) {
			v.shown = append(v.shown, i)
		}
	}
	v.list.UnselectAll()
	v.list.Refresh()
	if v.follow.Checked {
		scrollToBottom(v.list)
	}
}

// describeRecord is the text of the detail pane.
func describeRecord(r runlog.Record) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s  %s", r.Time.Local().Format(time.RFC3339Nano), r.Severity)
	if r.TimeObserved {
		b.WriteString("  (time of reading: the record had none)")
	}
	b.WriteString("\n")
	src := string(r.Source)
	if r.Stream != "" {
		src += "/" + r.Stream
	}
	fmt.Fprintf(&b, "source: %s", src)
	if r.Stage != "" {
		fmt.Fprintf(&b, "   stage: %s", r.Stage)
	}
	b.WriteString("\n")
	if r.TraceID != "" {
		fmt.Fprintf(&b, "trace: %s", r.TraceID)
		if r.SpanID != "" {
			fmt.Fprintf(&b, "   span: %s", r.SpanID)
		}
		if r.ParentSpanID != "" {
			fmt.Fprintf(&b, "   parent: %s", r.ParentSpanID)
		}
		b.WriteString("\n")
	}
	b.WriteString("\n" + r.Body + "\n")
	for _, group := range []struct {
		name string
		m    map[string]any
	}{{"attributes", r.Attributes}, {"resource", r.Resource}} {
		if len(group.m) == 0 {
			continue
		}
		fmt.Fprintf(&b, "\n%s:\n", group.name)
		keys := make([]string, 0, len(group.m))
		for k := range group.m {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			fmt.Fprintf(&b, "  %s = %v\n", k, group.m[k])
		}
	}
	return strings.TrimRight(b.String(), "\n")
}
