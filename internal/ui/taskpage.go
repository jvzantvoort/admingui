package ui

import (
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/jvzantvoort/admingui/internal/params"
	"github.com/jvzantvoort/admingui/internal/runlog"
	"github.com/jvzantvoort/admingui/internal/runner"
	"github.com/jvzantvoort/admingui/internal/status"
	"github.com/jvzantvoort/admingui/internal/store"
	"github.com/jvzantvoort/admingui/internal/task"
	"github.com/jvzantvoort/admingui/internal/workspace"
)

// shownRun is the run displayed in the run panel.
type shownRun struct {
	id       string
	dir      string
	meta     *runner.Meta
	follower *runlog.Follower
	tracker  *status.Tracker
	ended    bool // the run has ended and its final state is shown
	flushed  bool // the log files have been read to the end
}

// taskPage is the right-hand side for a task: its description, the parameter form and
// the run panel.
type taskPage struct {
	g       *gui
	project *workspace.Project
	task    *task.Task

	run    *shownRun
	pinned bool // the user chose an older run: do not switch to new ones
	runs   []store.Run

	form      *paramForm
	logs      *logView
	status    *statusView
	history   *historyView
	artifacts *artifactsView
	tabs      *container.AppTabs

	runBtn    *widget.Button
	runIcon   *widget.Icon
	runLabel  *widget.Label
	runError  *widget.Label
	stopBtn   *widget.Button
	latestBtn *widget.Button
	runRow    fyne.CanvasObject
	obj       fyne.CanvasObject
}

func newTaskPage(g *gui, p *workspace.Project, t *task.Task) *taskPage {
	pg := &taskPage{g: g, project: p, task: t}

	title := widget.NewLabelWithStyle(t.Name, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	title.SizeName = theme.SizeNameSubHeadingText
	title.Truncation = fyne.TextTruncateEllipsis
	pg.runBtn = widget.NewButtonWithIcon("Run", theme.MediaPlayIcon(), pg.startRun)
	pg.runBtn.Importance = widget.HighImportance
	pg.form = newParamForm(t.Parameters, g.win)
	defaults := widget.NewButton("Defaults", pg.form.Reset)
	if len(t.Parameters) == 0 {
		defaults.Hide()
	}
	header := container.NewBorder(nil, nil, nil, container.NewHBox(defaults, pg.runBtn), title)
	top := []fyne.CanvasObject{header}
	if t.Description != "" {
		desc := widget.NewLabel(t.Description)
		desc.Wrapping = fyne.TextWrapWord
		top = append(top, desc)
	}
	if len(t.Warnings) > 0 {
		w := widget.NewLabel(strings.Join(t.Warnings, "\n"))
		w.Importance = widget.WarningImportance
		w.Wrapping = fyne.TextWrapWord
		top = append(top, w)
	}
	formScroll := container.NewVScroll(pg.form.obj)
	formScroll.SetMinSize(fyne.NewSize(0, min(pg.form.obj.MinSize().Height, 220)))
	top = append(top, formScroll, widget.NewSeparator())

	pg.runIcon = widget.NewIcon(iconNone())
	pg.runLabel = widget.NewLabel("No runs yet.")
	pg.runError = widget.NewLabel("")
	pg.runError.Importance = widget.DangerImportance
	pg.runError.Truncation = fyne.TextTruncateEllipsis
	pg.runError.Hide()
	pg.stopBtn = widget.NewButtonWithIcon("Stop", theme.MediaStopIcon(), pg.stopRun)
	pg.stopBtn.Importance = widget.DangerImportance
	pg.stopBtn.Hide()
	pg.latestBtn = widget.NewButtonWithIcon("Show latest run", theme.MediaSkipNextIcon(), func() {
		pg.pinned = false
		pg.openLatest()
	})
	pg.latestBtn.Hide()
	pg.runRow = container.NewBorder(nil, nil, container.NewHBox(pg.runIcon, pg.runLabel),
		container.NewHBox(pg.latestBtn, pg.stopBtn), pg.runError)
	top = append(top, pg.runRow)

	pg.logs = newLogView(g.ws.Config.UI.LogMaxLines)
	pg.status = newStatusView()
	pg.history = newHistoryView(pg.openHistoryRun, func(values map[string]string) {
		pg.form.SetValues(values)
		if hasSensitive(t.Parameters) {
			dialog.ShowInformation("Parameters copied", "Secrets are not stored with a run: enter them again before running.", g.win)
		}
	})
	pg.artifacts = newArtifactsView(g.app.OpenURL, func(err error) { dialog.ShowError(err, g.win) })
	pg.tabs = container.NewAppTabs(
		container.NewTabItemWithIcon("Logging", theme.DocumentIcon(), pg.logs.obj),
		container.NewTabItemWithIcon("Status", theme.ListIcon(), pg.status.obj),
		container.NewTabItemWithIcon("History", theme.HistoryIcon(), pg.history.obj),
		container.NewTabItemWithIcon("Artifacts", theme.FolderOpenIcon(), pg.artifacts.obj),
	)
	pg.tabs.OnSelected = func(ti *container.TabItem) {
		if ti.Text == "Artifacts" && pg.run != nil && pg.run.meta != nil {
			pg.artifacts.Set(pg.run.meta.ArtifactDir) // pick up files written meanwhile
		}
	}
	pg.obj = container.NewPadded(container.NewBorder(container.NewVBox(top...), nil, nil, nil, pg.tabs))
	pg.refreshHistory()
	pg.showRun(g.now())
	return pg
}

// refreshHistory re-reads the task's runs from the index.
func (pg *taskPage) refreshHistory() {
	runs, err := pg.g.db.Runs(pg.project.Name(), pg.task.ID, pg.g.ws.Config.UI.HistoryKeep)
	if err != nil {
		fyne.LogError("reading the run index", err)
		return
	}
	pg.runs = runs
	cur := ""
	if pg.run != nil {
		cur = pg.run.id
	}
	pg.history.Set(runs, cur)
}

// openLatest shows the task's newest run, if any.
func (pg *taskPage) openLatest() {
	if len(pg.runs) > 0 {
		pg.open(pg.runs[0].RunID, pg.runs[0].RunDir)
		return
	}
	// No runs yet: show the declared stages as PENDING.
	pg.status.Set(status.View(pg.task.Stages, nil, false), nil, nil, pg.g.now())
	pg.showRun(pg.g.now())
}

// followLatest switches to a newer run (one started elsewhere, for example) unless
// the user pinned an older run.
func (pg *taskPage) followLatest() {
	if pg.pinned || len(pg.runs) == 0 {
		return
	}
	if pg.run == nil || pg.runs[0].RunID > pg.run.id {
		pg.open(pg.runs[0].RunID, pg.runs[0].RunDir)
	}
}

func (pg *taskPage) openHistoryRun(r store.Run) {
	pg.pinned = len(pg.runs) > 0 && r.RunID != pg.runs[0].RunID
	pg.open(r.RunID, r.RunDir)
}

// open shows a run in the run panel.
func (pg *taskPage) open(id, dir string) {
	if pg.run != nil && pg.run.id == id {
		pg.showRun(pg.g.now())
		return
	}
	traceID := ""
	if rid, err := runner.ParseRunID(id); err == nil {
		traceID = rid.TraceID()
	}
	r := &shownRun{id: id, dir: dir, follower: runlog.NewFollower(dir, traceID),
		tracker: &status.Tracker{Path: filepath.Join(dir, runner.StatusFile)}}
	r.meta, _ = runner.Inspect(dir)
	r.ended = r.meta == nil || r.meta.State.Done()
	pg.run = r
	// The run may have moved on (even ended) since it was indexed, for example a quick
	// run that finished before the panel opened it: record its current state.
	if r.meta != nil {
		indexed := runner.State("")
		for _, ir := range pg.runs {
			if ir.RunID == id {
				indexed = ir.State
			}
		}
		if indexed != r.meta.State {
			pg.runStateChanged(r.meta)
		}
	}
	pg.logs.Reset()
	pg.status.Set(status.View(pg.task.Stages, nil, r.ended), nil, nil, pg.g.now())
	artifactDir := ""
	if r.meta != nil {
		artifactDir = r.meta.ArtifactDir
	}
	pg.artifacts.Set(artifactDir)
	pg.history.Set(pg.runs, id)
	pg.poll(pg.g.now())
}

// poll reads what the shown run wrote since the previous poll.
func (pg *taskPage) poll(now time.Time) {
	r := pg.run
	if r == nil {
		return
	}
	justEnded := false
	if !r.ended {
		if m, err := runner.Inspect(r.dir); err == nil {
			changed := r.meta == nil || m.State != r.meta.State
			r.meta = m
			if changed {
				pg.runStateChanged(m)
			}
			if m.State.Done() {
				r.ended, justEnded = true, true
			}
		}
	}
	recs, err := r.follower.Poll()
	if err != nil {
		fyne.LogError("reading the run's logs", err)
	}
	pg.logs.Append(recs)
	if len(recs) == 0 && r.ended && !r.flushed {
		pg.logs.Append(r.follower.Flush())
		r.flushed = true
	}
	if r.tracker.Poll() || !r.ended || justEnded {
		pg.status.Set(status.View(pg.task.Stages, r.tracker.Last, r.ended), r.tracker.Last, r.tracker.Err, now)
	}
	pg.showRun(now)
}

// runStateChanged records a state change of the shown run.
func (pg *taskPage) runStateChanged(m *runner.Meta) {
	g := pg.g
	if err := g.db.Put(m, pg.run.dir); err != nil {
		fyne.LogError("updating the run index", err)
	}
	g.active[m.RunID] = m.State
	g.refreshLatest(pg.project.Name())
	g.tree.Refresh()
	g.updateStatusBar()
	pg.refreshHistory()
	if m.State.Done() {
		pg.artifacts.Set(m.ArtifactDir)
	}
}

// showRun updates the line above the tabs.
func (pg *taskPage) showRun(now time.Time) {
	r := pg.run
	relayout := false
	defer func() {
		if relayout {
			pg.runRow.Refresh() // a shown or hidden button changes the row's layout
		}
	}()
	vis := func(o fyne.CanvasObject, visible bool) {
		if setVisible(o, visible) {
			relayout = true
		}
	}
	if r == nil {
		pg.runIcon.SetResource(iconNone())
		pg.runLabel.Importance = widget.MediumImportance
		pg.runLabel.SetText("No runs yet.")
		vis(pg.stopBtn, false)
		vis(pg.latestBtn, false)
		vis(pg.runError, false)
		return
	}
	vis(pg.latestBtn, pg.pinned)
	m := r.meta
	if m == nil {
		pg.runIcon.SetResource(iconBroken())
		pg.runLabel.SetText(fmt.Sprintf("Run %s · cannot read run.json", short(r.id)))
		vis(pg.stopBtn, false)
		return
	}
	parts := []string{"Run " + short(r.id), string(m.State)}
	if d := m.Duration(now); d > 0 {
		parts = append(parts, formatDuration(d))
	}
	if m.StartedAt != nil {
		parts = append(parts, "started "+m.StartedAt.Local().Format("2006-01-02 15:04:05"))
	}
	if m.ExitCode != nil {
		parts = append(parts, fmt.Sprintf("exit %d", *m.ExitCode))
	}
	pg.runIcon.SetResource(runIcon(m.State))
	pg.runLabel.Importance = runImportance(m.State)
	pg.runLabel.SetText(strings.Join(parts, " · "))
	pg.runError.SetText(m.Error)
	vis(pg.runError, m.Error != "")
	vis(pg.stopBtn, !m.State.Done())
}

func short(runID string) string {
	if id, err := runner.ParseRunID(runID); err == nil {
		return id.Short()
	}
	return runID
}

func (pg *taskPage) startRun() {
	g := pg.g
	values := pg.form.Values()
	if _, err := params.Resolve(pg.task.Parameters, values); err != nil {
		var ve *params.ValueError
		if errors.As(err, &ve) {
			var lines []string
			for _, d := range pg.task.Parameters {
				if msg, ok := ve.Problems[d.Name]; ok {
					lines = append(lines, d.Label+": "+msg)
				}
			}
			sort.Strings(lines)
			err = errors.New(strings.Join(lines, "\n"))
		}
		dialog.ShowError(err, g.win)
		return
	}
	pg.runBtn.Disable()
	pg.runBtn.SetText("Starting…")
	req := runner.Request{Project: pg.project.Project, Task: pg.task, Params: values}
	starter, do := g.starter, g.do
	go func() {
		r, err := starter.Start(req) // waits until the supervisor has started the task
		do(func() { pg.started(r, err) })
	}()
}

func (pg *taskPage) started(r *runner.Run, err error) {
	g := pg.g
	pg.runBtn.SetText("Run")
	pg.runBtn.Enable()
	if errors.Is(err, runner.ErrAlreadyRunning) {
		dialog.ShowInformation("Already running", pg.task.Name+" allows one run at a time, and a run is still active.", g.win)
		return
	}
	if err != nil {
		dialog.ShowError(err, g.win)
		return
	}
	if m, err := runner.Inspect(r.Dir); err == nil {
		if err := g.db.Put(m, r.Dir); err != nil {
			fyne.LogError("updating the run index", err)
		}
		g.active[m.RunID] = m.State
	}
	g.refreshLatest(pg.project.Name())
	g.tree.Refresh()
	g.updateStatusBar()
	if g.page != pg {
		return // the user moved on to another task meanwhile
	}
	pg.pinned = false
	pg.refreshHistory()
	pg.open(r.ID.String(), r.Dir)
	pg.tabs.SelectIndex(0)
}

func (pg *taskPage) stopRun() {
	r := pg.run
	if r == nil || r.ended {
		return
	}
	dialog.ShowConfirm("Stop this run?",
		"The task's processes get SIGTERM, and SIGKILL if they have not exited after the grace period.",
		func(ok bool) {
			if !ok {
				return
			}
			if err := runner.Cancel(r.dir); err != nil {
				dialog.ShowError(err, pg.g.win)
			}
		}, pg.g.win)
}

func hasSensitive(defs []params.Definition) bool {
	for _, d := range defs {
		if params.IsSensitive(d) {
			return true
		}
	}
	return false
}
