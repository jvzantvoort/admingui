package ui

import (
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/jvzantvoort/admingui/internal/status"
	"github.com/jvzantvoort/admingui/internal/store"
)

// statusView is the Status tab: the overall message and progress, and the ordered
// stages with their state, duration and message.
type statusView struct {
	stages []status.Stage
	now    time.Time
	cols   *columns

	message  *widget.Label
	progress *widget.ProgressBar
	problem  *widget.Label
	empty    *widget.Label
	list     *widget.List
	obj      fyne.CanvasObject
}

func newStatusView() *statusView {
	mono := fyne.TextStyle{Monospace: true}
	v := &statusView{cols: &columns{widths: []float32{
		theme.IconInlineSize() + 2*theme.InnerPadding(), 0, textWidth("RUNNING 100%", mono), textWidth("00h00m", mono)}}}
	v.message = widget.NewLabel("")
	v.message.Wrapping = fyne.TextWrapWord
	v.progress = widget.NewProgressBar()
	v.problem = widget.NewLabel("")
	v.problem.Importance = widget.WarningImportance
	v.problem.Wrapping = fyne.TextWrapWord
	v.empty = widget.NewLabel("This task reports no stages.")
	v.list = widget.NewList(func() int { return len(v.stages) }, func() fyne.CanvasObject {
		name := widget.NewLabel("stage")
		name.TextStyle = fyne.TextStyle{Bold: true}
		name.Truncation = fyne.TextTruncateEllipsis
		msg := widget.NewLabel("")
		msg.Truncation = fyne.TextTruncateEllipsis
		dur := monoLabel("")
		dur.Alignment = fyne.TextAlignTrailing
		return container.New(v.cols, container.NewCenter(widget.NewIcon(iconNone())), name, monoLabel(""), dur, msg)
	}, func(id widget.ListItemID, o fyne.CanvasObject) {
		if id >= len(v.stages) {
			return
		}
		s := v.stages[id]
		row := o.(*fyne.Container)
		relayout(row)
		row.Objects[0].(*fyne.Container).Objects[0].(*widget.Icon).SetResource(stageIcon(s.State))
		row.Objects[1].(*widget.Label).SetText(s.Name)
		state := string(s.State)
		if s.Progress != nil && s.State == status.Running {
			state += fmt.Sprintf(" %d%%", int(*s.Progress*100))
		}
		row.Objects[2].(*widget.Label).SetText(state)
		dur := ""
		if s.StartedAt != nil {
			end := v.now
			if s.EndedAt != nil {
				end = *s.EndedAt
			}
			dur = formatDuration(end.Sub(*s.StartedAt))
		}
		row.Objects[3].(*widget.Label).SetText(dur)
		row.Objects[4].(*widget.Label).SetText(s.Message)
	})
	v.obj = container.NewBorder(container.NewVBox(v.problem, v.message, v.progress, v.empty), nil, nil, nil, v.list)
	v.Set(nil, nil, nil, time.Now())
	return v
}

// Set shows stages (from status.View), the overall status and any problem reading it.
func (v *statusView) Set(stages []status.Stage, st *status.Status, problem error, now time.Time) {
	v.stages, v.now = stages, now
	// The name column fits the longest stage name, up to 30 characters.
	var longest float32
	for _, s := range stages {
		name := s.Name
		if len(name) > 30 {
			name = name[:30]
		}
		longest = max(longest, textWidth(name, fyne.TextStyle{Bold: true}))
	}
	v.cols.widths[1] = longest
	show := func(o fyne.CanvasObject, visible bool) {
		if visible {
			o.Show()
		} else {
			o.Hide()
		}
	}
	if problem != nil {
		v.problem.SetText("The status file is invalid; showing the last valid status.\n" + problem.Error())
	}
	show(v.problem, problem != nil)
	msg := ""
	if st != nil {
		msg = st.Message
	}
	v.message.SetText(msg)
	show(v.message, msg != "")
	if st != nil && st.Progress != nil {
		v.progress.SetValue(*st.Progress)
	}
	show(v.progress, st != nil && st.Progress != nil)
	show(v.empty, len(stages) == 0)
	v.list.Refresh()
}

// historyView is the History tab: the task's runs, newest first.
type historyView struct {
	runs     []store.Run
	current  string // run ID shown in the panel
	selected int
	syncing  bool // selecting programmatically; do not call onOpen

	onOpen      func(store.Run)
	onUseParams func(map[string]string)

	list      *widget.List
	useParams *widget.Button
	empty     *widget.Label
	obj       fyne.CanvasObject
}

func newHistoryView(onOpen func(store.Run), onUseParams func(map[string]string)) *historyView {
	v := &historyView{onOpen: onOpen, onUseParams: onUseParams, selected: -1}
	v.list = widget.NewList(func() int { return len(v.runs) }, func() fyne.CanvasObject {
		l := monoLabel("")
		l.Truncation = fyne.TextTruncateEllipsis
		return container.NewBorder(nil, nil, widget.NewIcon(iconNone()), nil, l)
	}, func(id widget.ListItemID, o fyne.CanvasObject) {
		if id >= len(v.runs) {
			return
		}
		r := v.runs[id]
		row := o.(*fyne.Container)
		row.Objects[1].(*widget.Icon).SetResource(runIcon(r.State))
		row.Objects[0].(*widget.Label).SetText(historyLine(r, time.Now()))
	})
	v.list.OnSelected = func(id widget.ListItemID) {
		v.selected = id
		v.useParams.Enable()
		if !v.syncing && id < len(v.runs) && v.onOpen != nil {
			v.onOpen(v.runs[id])
		}
	}
	v.useParams = widget.NewButton("Use these parameters", func() {
		if v.selected >= 0 && v.selected < len(v.runs) && v.onUseParams != nil {
			v.onUseParams(v.runs[v.selected].Parameters)
		}
	})
	v.useParams.Disable()
	v.empty = widget.NewLabel("No runs yet.")
	v.obj = container.NewBorder(v.empty, container.NewHBox(v.useParams), nil, nil, v.list)
	return v
}

func historyLine(r store.Run, now time.Time) string {
	exit := "   "
	if r.ExitCode != nil {
		exit = fmt.Sprintf("%3d", *r.ExitCode)
	}
	dur := ""
	switch {
	case r.EndedAt != nil && r.StartedAt != nil:
		dur = formatDuration(r.EndedAt.Sub(*r.StartedAt))
	case r.StartedAt != nil:
		dur = formatDuration(now.Sub(*r.StartedAt)) + "…"
	}
	var ps []string
	for k, val := range r.Parameters {
		ps = append(ps, k+"="+val)
	}
	sort.Strings(ps)
	return fmt.Sprintf("%s  %-9s %s  %8s  %s", r.CreatedAt.Local().Format("2006-01-02 15:04:05"), r.State, exit, dur, strings.Join(ps, " "))
}

// Set shows runs and marks the one displayed in the panel.
func (v *historyView) Set(runs []store.Run, current string) {
	v.runs, v.current = runs, current
	if len(runs) == 0 {
		v.empty.Show()
	} else {
		v.empty.Hide()
	}
	v.syncing = true
	v.list.UnselectAll()
	v.selected = -1
	v.useParams.Disable()
	for i, r := range runs {
		if r.RunID == current {
			v.list.Select(i)
		}
	}
	v.syncing = false
	v.list.Refresh()
}

// artifactFile is a file in a run's artifact directory.
type artifactFile struct {
	rel  string
	size int64
}

// artifactsView is the Artifacts tab: the files a run wrote to its artifact directory.
type artifactsView struct {
	dir      string
	files    []artifactFile
	selected int
	openURL  func(*url.URL) error
	onError  func(error)

	note       *widget.Label
	list       *widget.List
	open       *widget.Button
	openFolder *widget.Button
	obj        fyne.CanvasObject
}

func newArtifactsView(openURL func(*url.URL) error, onError func(error)) *artifactsView {
	v := &artifactsView{openURL: openURL, onError: onError, selected: -1}
	v.note = widget.NewLabel("")
	v.note.Wrapping = fyne.TextWrapWord
	v.list = widget.NewList(func() int { return len(v.files) }, func() fyne.CanvasObject {
		return container.NewBorder(nil, nil, nil, monoLabel("000.0 KiB"), widget.NewLabel("file"))
	}, func(id widget.ListItemID, o fyne.CanvasObject) {
		if id >= len(v.files) {
			return
		}
		row := o.(*fyne.Container)
		row.Objects[0].(*widget.Label).SetText(v.files[id].rel)
		row.Objects[1].(*widget.Label).SetText(formatSize(v.files[id].size))
	})
	v.list.OnSelected = func(id widget.ListItemID) { v.selected = id; v.open.Enable() }
	v.open = widget.NewButton("Open", func() {
		if v.selected >= 0 && v.selected < len(v.files) {
			v.launch(filepath.Join(v.dir, v.files[v.selected].rel))
		}
	})
	v.openFolder = widget.NewButton("Open folder", func() { v.launch(v.dir) })
	v.obj = container.NewBorder(v.note, container.NewHBox(v.open, v.openFolder), nil, nil, v.list)
	v.Set("")
	return v
}

func (v *artifactsView) launch(path string) {
	if err := v.openURL(&url.URL{Scheme: "file", Path: path}); err != nil && v.onError != nil {
		v.onError(err)
	}
}

// Set lists the files in dir ("" for no run).
func (v *artifactsView) Set(dir string) {
	v.dir = dir
	v.files = nil
	if dir != "" {
		_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return nil
			}
			rel, _ := filepath.Rel(dir, path)
			v.files = append(v.files, artifactFile{rel: rel, size: info.Size()})
			return nil
		})
	}
	_, statErr := os.Stat(dir)
	switch {
	case dir == "":
		v.note.SetText("No run selected.")
	case len(v.files) == 0 && statErr != nil:
		v.note.SetText("This run left no artifacts.")
	case len(v.files) == 0:
		v.note.SetText("No artifacts yet in " + dir)
	default:
		v.note.SetText(dir)
	}
	if dir == "" || statErr != nil {
		v.openFolder.Disable()
	} else {
		v.openFolder.Enable()
	}
	v.selected = -1
	v.open.Disable()
	v.list.UnselectAll()
	v.list.Refresh()
}

func formatSize(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KiB", float64(n)/1024)
	default:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1024*1024))
	}
}
