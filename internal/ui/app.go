// Package ui is the Fyne front end (docs/DESIGN.md section 12.3). It depends on the other
// internal packages; nothing depends on it.
//
// All widget state is changed on the Fyne thread. A ticker goroutine only schedules
// tick on that thread with fyne.Do; tick does the little file I/O a poll needs (stat
// calls and the bytes appended since the last poll, capped per poll).
package ui

import (
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/jvzantvoort/admingui/internal/bashenv"
	"github.com/jvzantvoort/admingui/internal/copier"
	"github.com/jvzantvoort/admingui/internal/runner"
	"github.com/jvzantvoort/admingui/internal/secrets"
	"github.com/jvzantvoort/admingui/internal/store"
	"github.com/jvzantvoort/admingui/internal/workspace"
	"github.com/jvzantvoort/admingui/internal/xdg"
)

// AppID is the Fyne application ID; it also names the preferences store.
const AppID = "io.github.jvzantvoort.admingui"

// Polling intervals (docs/DESIGN.md section 12.2): the visible run is polled every
// tick, background runs every slowEvery ticks.
const (
	tickInterval = 250 * time.Millisecond
	slowEvery    = 8
)

// Options configures the GUI.
type Options struct {
	Version string
}

// Run opens the main window and blocks until it is closed.
func Run(opts Options) error {
	// Fyne panics when GLFW finds no display; report it as an ordinary error instead.
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return errors.New("no graphical display (neither DISPLAY nor WAYLAND_DISPLAY is set)")
	}
	dirs, err := xdg.Resolve()
	if err != nil {
		return err
	}
	ws, err := workspace.Load(dirs, bashenv.EnvironMap(os.Environ()), os.Getenv)
	if err != nil {
		return err
	}
	db, err := store.Open(dirs.DatabasePath())
	if err != nil {
		return err
	}
	defer db.Close()

	a := app.NewWithID(AppID)
	w := a.NewWindow("admingui")
	g := newGUI(a, w, ws, db, opts)
	g.reload = func() (*workspace.Workspace, error) {
		return workspace.Load(dirs, bashenv.EnvironMap(os.Environ()), os.Getenv)
	}
	w.SetContent(g.content)
	w.Resize(fyne.NewSize(1280, 800))
	stop := g.startTicker()
	defer stop()
	w.ShowAndRun()
	return nil
}

// gui is the main window's state.
type gui struct {
	app         fyne.App
	win         fyne.Window
	ws          *workspace.Workspace
	db          *store.Store
	opts        Options
	starter     *runner.Starter
	secretStore secrets.Store
	copier      *copier.Runner
	reload      func() (*workspace.Workspace, error)
	now         func() time.Time
	// do runs a function on the Fyne thread: fyne.Do. Tests replace it, because the
	// test driver runs fyne.Do functions on the calling goroutine.
	do func(func())

	latest   map[string]map[string]store.Run // project -> task -> newest run
	active   map[string]runner.State         // run ID -> state, for runs seen active
	ticks    int
	query    string
	selected string // tree node ID

	menu menu
	help *helpWindow // the open help window

	lastProjectForm *projectForm // the newest project dialog, for the tests
	lastTaskForm    *taskForm    // the newest task dialog, for the tests

	tree      *widget.Tree
	right     *fyne.Container
	page      *taskPage
	statusBar *widget.Label
	content   fyne.CanvasObject
}

func newGUI(a fyne.App, w fyne.Window, ws *workspace.Workspace, db *store.Store, opts Options) *gui {
	g := &gui{app: a, win: w, ws: ws, db: db, opts: opts, starter: &runner.Starter{Secrets: secrets.New()}, secretStore: secrets.New(), copier: copier.New(ws.Dirs), now: time.Now, do: fyne.Do,
		latest: map[string]map[string]store.Run{}, active: map[string]runner.State{}}
	if t := themeFor(ws.Config.UI.Theme); t != nil {
		a.Settings().SetTheme(t)
	}

	g.tree = widget.NewTree(g.treeChildren, g.treeIsBranch, g.treeCreate, g.treeUpdate)
	g.tree.OnSelected = g.selectNode
	search := widget.NewEntry()
	search.SetPlaceHolder("Search tasks…")
	search.OnChanged = func(s string) {
		g.query = strings.ToLower(strings.TrimSpace(s))
		g.tree.Refresh()
		g.tree.OpenAllBranches()
	}
	reload := widget.NewButtonWithIcon("", theme.ViewRefreshIcon(), g.doReload)
	left := container.NewBorder(container.NewBorder(nil, nil, nil, reload, search), nil, nil, nil, g.tree)

	g.right = container.NewStack()
	split := container.NewHSplit(left, g.right)
	split.Offset = 0.24
	g.statusBar = widget.NewLabel("")
	g.content = container.NewBorder(nil, container.NewVBox(widget.NewSeparator(), g.statusBar), nil, nil, split)

	w.SetCloseIntercept(g.confirmClose)
	w.SetMainMenu(g.buildMenu())
	g.loadWorkspace()
	return g
}

// startTicker polls in the background until the returned function is called.
func (g *gui) startTicker() (stop func()) {
	done := make(chan struct{})
	go func() {
		t := time.NewTicker(tickInterval)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				fyne.DoAndWait(g.tick)
			}
		}
	}()
	return func() { close(done) }
}

// tick polls the visible run and, every slowEvery ticks, the other active runs.
func (g *gui) tick() {
	g.ticks++
	if g.page != nil {
		g.page.poll(g.now())
	}
	if g.ticks%slowEvery == 0 {
		g.checkActive()
	}
}

// loadWorkspace (re)builds everything that depends on the configuration.
func (g *gui) loadWorkspace() {
	g.latest = map[string]map[string]store.Run{}
	for _, p := range g.ws.Projects {
		if p.Project == nil {
			continue
		}
		for _, t := range p.Tasks {
			if err := g.db.SyncTask(p.Project, t.ID); err != nil {
				fyne.LogError("syncing the run index", err)
			}
		}
		g.refreshLatest(p.Name())
	}
	g.active = map[string]runner.State{}
	if runs, err := g.db.Active(); err == nil {
		for _, r := range runs {
			g.active[r.RunID] = r.State
		}
	}
	g.tree.Refresh()
	g.tree.OpenAllBranches()
	sel := g.selected
	g.selected = ""
	if sel != "" && g.nodeExists(sel) {
		g.tree.Select(sel)
		g.selectNode(sel)
	} else {
		g.showWelcome()
	}
	g.updateStatusBar()
	g.updateMenu()
}

func (g *gui) doReload() {
	if g.reload == nil {
		return
	}
	ws, err := g.reload()
	if err != nil {
		dialog.ShowError(err, g.win)
		return
	}
	g.ws = ws
	g.loadWorkspace()
}

func (g *gui) refreshLatest(projectName string) {
	m, err := g.db.Latest(projectName)
	if err != nil {
		fyne.LogError("reading the run index", err)
		return
	}
	g.latest[projectName] = m
}

// checkActive follows runs that are not shown: it notices them ending (and runs started
// elsewhere, which the CLI indexes when it starts them) and updates the index, the tree
// and the status bar.
func (g *gui) checkActive() {
	runs, err := g.db.Active()
	if err != nil {
		fyne.LogError("reading the run index", err)
		return
	}
	changed := map[string]bool{} // project names
	var finished []store.Run
	for _, r := range runs {
		if _, seen := g.active[r.RunID]; !seen {
			changed[r.Project] = true
		}
		g.active[r.RunID] = r.State
		m, err := runner.Inspect(r.RunDir)
		if errors.Is(err, os.ErrNotExist) {
			// The run directory is gone: let a sync drop the row.
			if p, ok := g.ws.Project(r.Project); ok && p.Project != nil {
				if err := g.db.SyncTask(p.Project, r.Task); err != nil {
					fyne.LogError("syncing the run index", err)
				}
			}
			delete(g.active, r.RunID)
			changed[r.Project] = true
			continue
		}
		if err != nil || m.State == r.State {
			continue
		}
		if err := g.db.Put(m, r.RunDir); err != nil {
			fyne.LogError("updating the run index", err)
		}
		changed[r.Project] = true
		g.active[r.RunID] = m.State
		if m.State.Done() {
			r.State, r.ExitCode, r.Error = m.State, m.ExitCode, m.Error
			finished = append(finished, r)
		}
	}
	for id, st := range g.active {
		if st.Done() {
			delete(g.active, id)
		}
	}
	for name := range changed {
		g.refreshLatest(name)
	}
	if len(changed) > 0 {
		g.tree.Refresh()
		g.updateStatusBar()
	}
	for _, r := range finished {
		if g.page == nil || g.page.run == nil || g.page.run.id != r.RunID {
			g.notify(r)
		}
	}
	if g.page != nil && changed[g.page.project.Name()] {
		g.page.refreshHistory()
		g.page.followLatest()
	}
}

func (g *gui) notify(r store.Run) {
	msg := string(r.State)
	if r.ExitCode != nil {
		msg += fmt.Sprintf(" (exit %d)", *r.ExitCode)
	}
	if r.Error != "" {
		msg += ": " + r.Error
	}
	g.app.SendNotification(fyne.NewNotification(r.Project+" / "+r.Task, msg))
}

func (g *gui) updateStatusBar() {
	running := 0
	var last *store.Run
	for _, tasks := range g.latest {
		for _, r := range tasks {
			if !r.State.Done() {
				running++
			} else if r.EndedAt != nil && (last == nil || r.EndedAt.After(*last.EndedAt)) {
				r := r
				last = &r
			}
		}
	}
	parts := []string{"admingui " + g.opts.Version}
	switch running {
	case 0:
		parts = append(parts, "no active runs")
	case 1:
		parts = append(parts, "1 run active")
	default:
		parts = append(parts, fmt.Sprintf("%d runs active", running))
	}
	if last != nil {
		parts = append(parts, fmt.Sprintf("last: %s %s %s", last.Task, last.State, formatAgo(*last.EndedAt, g.now())))
	}
	g.statusBar.SetText(strings.Join(parts, " · "))
}

// confirmClose asks what to do with active runs; leaving them running is the default.
func (g *gui) confirmClose() {
	var active []store.Run
	if runs, err := g.db.Active(); err == nil {
		for _, r := range runs {
			if m, err := runner.Inspect(r.RunDir); err == nil && !m.State.Done() {
				active = append(active, r)
			}
		}
	}
	if len(active) == 0 {
		g.app.Quit()
		return
	}
	var names []string
	for _, r := range active {
		names = append(names, "• "+r.Project+" / "+r.Task)
	}
	head := fmt.Sprintf("%d runs are still active:", len(active))
	if len(active) == 1 {
		head = "1 run is still active:"
	}
	msg := widget.NewLabel(head + "\n" + strings.Join(names, "\n") +
		"\n\nRuns left running continue in the background and show up again when admingui is reopened.")
	msg.Wrapping = fyne.TextWrapWord
	var d dialog.Dialog
	leave := widget.NewButton("Leave running and quit", func() { d.Hide(); g.app.Quit() })
	leave.Importance = widget.HighImportance
	stopAll := widget.NewButton("Stop them and quit", func() {
		d.Hide()
		for _, r := range active {
			if err := runner.Cancel(r.RunDir); err != nil {
				fyne.LogError("cancelling "+r.RunID, err)
			}
		}
		g.app.Quit()
	})
	cancel := widget.NewButton("Cancel", func() { d.Hide() })
	d = dialog.NewCustomWithoutButtons("Quit admingui?", container.NewBorder(nil,
		container.NewHBox(layoutSpacer(), cancel, stopAll, leave), nil, nil, msg), g.win)
	d.Resize(fyne.NewSize(520, 0))
	d.Show()
	g.win.Canvas().Focus(leave)
}

func layoutSpacer() fyne.CanvasObject { return container.NewStack() }

// Tree node IDs: "p:<project>", "t:<project>/<task>" and "x:<project>/<task>" (a task
// that failed to load).

func (g *gui) projectMatches(p *workspace.Project) bool {
	return g.query == "" || strings.Contains(strings.ToLower(p.Name()+" "+p.DisplayName()), g.query)
}

func (g *gui) treeChildren(id widget.TreeNodeID) []widget.TreeNodeID {
	if id == "" {
		var out []string
		for _, p := range g.ws.Projects {
			if g.projectMatches(p) || len(g.projectTaskNodes(p)) > 0 {
				out = append(out, "p:"+p.Name())
			}
		}
		return out
	}
	if p, ok := g.ws.Project(strings.TrimPrefix(id, "p:")); ok && strings.HasPrefix(id, "p:") {
		if g.projectMatches(p) {
			return g.allTaskNodes(p)
		}
		return g.projectTaskNodes(p)
	}
	return nil
}

func (g *gui) allTaskNodes(p *workspace.Project) []string {
	var out []string
	for _, t := range p.Tasks {
		out = append(out, "t:"+p.Name()+"/"+t.ID)
	}
	var broken []string
	for id := range p.TaskErrs {
		broken = append(broken, "x:"+p.Name()+"/"+id)
	}
	sort.Strings(broken)
	return append(out, broken...)
}

// projectTaskNodes are the task nodes that match the search.
func (g *gui) projectTaskNodes(p *workspace.Project) []string {
	var out []string
	for _, id := range g.allTaskNodes(p) {
		_, taskID, _ := strings.Cut(id[2:], "/")
		name := taskID
		if t, ok := p.Task(taskID); ok {
			name += " " + t.Name
		}
		if g.query == "" || strings.Contains(strings.ToLower(name), g.query) {
			out = append(out, id)
		}
	}
	return out
}

func (g *gui) treeIsBranch(id widget.TreeNodeID) bool {
	return id == "" || strings.HasPrefix(id, "p:")
}

func (g *gui) treeCreate(bool) fyne.CanvasObject {
	return container.NewHBox(widget.NewIcon(iconNone()), widget.NewLabel("task name"))
}

func (g *gui) treeUpdate(id widget.TreeNodeID, _ bool, o fyne.CanvasObject) {
	box := o.(*fyne.Container)
	icon, label := box.Objects[0].(*widget.Icon), box.Objects[1].(*widget.Label)
	label.TextStyle = fyne.TextStyle{}
	kind, rest := id[:2], id[2:]
	projectName, taskID, _ := strings.Cut(rest, "/")
	p, ok := g.ws.Project(projectName)
	if !ok {
		return
	}
	switch kind {
	case "p:":
		label.TextStyle = fyne.TextStyle{Bold: true}
		label.SetText(p.DisplayName())
		if p.Err != nil {
			icon.SetResource(iconBroken())
		} else {
			icon.SetResource(theme.FolderIcon())
		}
	case "t:":
		t, _ := p.Task(taskID)
		label.SetText(t.Name)
		if r, ok := g.latest[projectName][taskID]; ok {
			icon.SetResource(runIcon(r.State))
		} else {
			icon.SetResource(iconNone())
		}
	case "x:":
		label.SetText(taskID)
		icon.SetResource(iconBroken())
	}
}

func (g *gui) nodeExists(id string) bool {
	projectName, taskID, _ := strings.Cut(id[2:], "/")
	p, ok := g.ws.Project(projectName)
	switch {
	case !ok:
		return false
	case strings.HasPrefix(id, "t:"):
		_, ok = p.Task(taskID)
	case strings.HasPrefix(id, "x:"):
		_, ok = p.TaskErrs[taskID]
	}
	return ok
}

func (g *gui) selectNode(id widget.TreeNodeID) {
	if id == g.selected {
		return
	}
	g.selected = id
	projectName, taskID, _ := strings.Cut(id[2:], "/")
	p, ok := g.ws.Project(projectName)
	if !ok {
		return
	}
	g.page = nil
	defer g.updateMenu()
	switch id[:2] {
	case "p:":
		g.show(g.projectInfo(p))
	case "x:":
		g.show(errorPage("Task "+taskID+" cannot be loaded", p.TaskErrs[taskID].Error()))
	case "t:":
		t, _ := p.Task(taskID)
		if err := g.db.SyncTask(p.Project, t.ID); err != nil {
			fyne.LogError("syncing the run index", err)
		}
		g.page = newTaskPage(g, p, t)
		g.show(g.page.obj)
		g.page.openLatest()
	}
}

func (g *gui) show(o fyne.CanvasObject) {
	g.right.Objects = []fyne.CanvasObject{o}
	g.right.Refresh()
}

func (g *gui) showWelcome() {
	g.page = nil
	g.selected = ""
	text := "Select a task on the left."
	if len(g.ws.Projects) == 0 {
		text = "No projects yet.\n\nCreate one with Projects > New project, or try admingui with the example " +
			"project: run \"admingui init-example\" in a terminal, then Projects > Reload.\n\n" +
			"Help > User guide explains how projects and tasks work."
	}
	l := widget.NewLabel(text)
	l.Wrapping = fyne.TextWrapWord
	objs := []fyne.CanvasObject{l}
	if len(g.ws.Projects) == 0 {
		newBtn := widget.NewButtonWithIcon("New project…", theme.ContentAddIcon(), g.newProject)
		newBtn.Importance = widget.HighImportance
		guide := widget.NewButtonWithIcon("User guide", theme.HelpIcon(), func() { g.showHelp("") })
		objs = append(objs, container.NewHBox(newBtn, guide))
	}
	g.show(container.NewPadded(container.NewVBox(objs...)))
}

func errorPage(title, msg string) fyne.CanvasObject {
	head := widget.NewLabelWithStyle(title, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	body := widget.NewLabel(msg)
	body.Wrapping = fyne.TextWrapWord
	body.Importance = widget.DangerImportance
	body.Selectable = true
	return container.NewPadded(container.NewVBox(container.NewHBox(widget.NewIcon(iconBroken()), head), body))
}

// projectInfo shows a project, with buttons to edit and remove it.
func (g *gui) projectInfo(p *workspace.Project) fyne.CanvasObject {
	edit := widget.NewButtonWithIcon("Edit project…", theme.DocumentCreateIcon(), func() { g.editProject(p) })
	remove := widget.NewButtonWithIcon("Remove project…", theme.ContentRemoveIcon(), func() { g.removeProject(p) })
	buttons := container.NewHBox(edit, remove)
	if p.Err != nil {
		return container.NewBorder(nil, container.NewPadded(buttons), nil, nil,
			errorPage("Project "+p.Name()+" cannot be loaded", p.Err.Error()))
	}
	pr := p.Project
	head := widget.NewLabelWithStyle(pr.DisplayName, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	head.SizeName = theme.SizeNameSubHeadingText
	desc := widget.NewLabel(pr.Description)
	desc.Wrapping = fyne.TextWrapWord
	form := widget.NewForm()
	for _, row := range [][2]string{
		{"Project", pr.Name},
		{"Settings", pr.ConfigurationFile},
		{"Environment file", pr.EnvironmentFile},
		{"PROJDIR", pr.ProjDir},
		{"Artifacts", pr.ArtifactDir},
		{"Cache", pr.CacheDir},
		{"Tasks", fmt.Sprintf("%d (%d broken)", len(p.Tasks), len(p.TaskErrs))},
	} {
		if row[1] == "" {
			row[1] = "-"
		}
		v := monoLabel(row[1])
		v.Selectable = true
		form.Append(row[0], v)
	}
	objs := []fyne.CanvasObject{head}
	if pr.Description != "" {
		objs = append(objs, desc)
	}
	objs = append(objs, form)
	if len(pr.Warnings) > 0 {
		w := widget.NewLabel("Warnings:\n" + strings.Join(pr.Warnings, "\n"))
		w.Importance = widget.WarningImportance
		w.Wrapping = fyne.TextWrapWord
		objs = append(objs, w)
	}
	if len(p.Tasks) == 0 && len(p.TaskErrs) == 0 {
		none := widget.NewLabel(fmt.Sprintf("No tasks yet. Create one in a terminal with\n\n    admingui init-task %s my-task\n\n"+
			"then edit %s and choose Projects > Reload. Help > User guide, \"Tasks\", explains task.yaml.",
			pr.Name, pr.TaskDir("my-task")+"/task.yaml"))
		none.Wrapping = fyne.TextWrapWord
		objs = append(objs, none)
	}
	objs = append(objs, buttons)
	return container.NewPadded(container.NewVScroll(container.NewVBox(objs...)))
}
