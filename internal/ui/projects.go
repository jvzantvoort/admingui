package ui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/jvzantvoort/admingui/internal/projectadmin"
	"github.com/jvzantvoort/admingui/internal/workspace"
)

// menu holds the main menu and the items whose state follows the selection.
type menu struct {
	main         *fyne.MainMenu
	edit, remove *fyne.MenuItem
}

// buildMenu creates the main menu: Projects and Help.
func (g *gui) buildMenu() *fyne.MainMenu {
	shortcut := func(k fyne.KeyName) fyne.Shortcut {
		return &desktop.CustomShortcut{KeyName: k, Modifier: fyne.KeyModifierShortcutDefault}
	}
	item := func(label string, icon fyne.Resource, key fyne.KeyName, action func()) *fyne.MenuItem {
		it := fyne.NewMenuItemWithIcon(label, icon, action)
		if key != "" {
			it.Shortcut = shortcut(key)
			// The Linux menu bar only shows the shortcut; the window has to handle it.
			g.win.Canvas().AddShortcut(it.Shortcut, func(fyne.Shortcut) { action() })
		}
		return it
	}
	newItem := item("New project…", theme.ContentAddIcon(), fyne.KeyN, g.newProject)
	g.menu.edit = item("Edit project…", theme.DocumentCreateIcon(), fyne.KeyE, g.editSelectedProject)
	g.menu.remove = item("Remove project…", theme.ContentRemoveIcon(), "", g.removeSelectedProject)
	reload := item("Reload", theme.ViewRefreshIcon(), fyne.KeyR, g.doReload)
	quit := item("Quit", nil, fyne.KeyQ, g.confirmClose)
	quit.IsQuit = true // Fyne then uses it instead of adding a Quit that skips confirmClose

	projects := fyne.NewMenu("Projects", newItem, g.menu.edit, g.menu.remove,
		fyne.NewMenuItemSeparator(), reload, fyne.NewMenuItemSeparator(), quit)
	help := fyne.NewMenu("Help",
		item("User guide", theme.HelpIcon(), "", func() { g.showHelp("") }),
		item("Task contract", theme.DocumentIcon(), "", func() { g.showHelp(contractTopic) }),
		fyne.NewMenuItemSeparator(),
		item("About admingui", theme.InfoIcon(), "", g.showAbout))
	g.menu.main = fyne.NewMainMenu(projects, help)
	g.updateMenu()
	return g.menu.main
}

// updateMenu enables Edit and Remove when a project (or one of its tasks) is selected.
func (g *gui) updateMenu() {
	if g.menu.main == nil {
		return
	}
	_, ok := g.selectedProject()
	g.menu.edit.Disabled, g.menu.remove.Disabled = !ok, !ok
	g.menu.main.Refresh()
}

// selectedProject is the project of the selected tree node.
func (g *gui) selectedProject() (*workspace.Project, bool) {
	if len(g.selected) < 2 {
		return nil, false
	}
	name, _, _ := strings.Cut(g.selected[2:], "/")
	return g.ws.Project(name)
}

func (g *gui) admin() *projectadmin.Admin {
	return &projectadmin.Admin{Dirs: g.ws.Dirs, Getenv: os.Getenv}
}

func (g *gui) newProject() {
	g.projectDialog(nil, projectadmin.Spec{})
}

func (g *gui) editSelectedProject() {
	if p, ok := g.selectedProject(); ok {
		g.editProject(p)
	}
}

func (g *gui) removeSelectedProject() {
	if p, ok := g.selectedProject(); ok {
		g.removeProject(p)
	}
}

func (g *gui) editProject(p *workspace.Project) {
	spec, err := g.admin().Read(p.Ref)
	if err != nil {
		dialog.ShowError(fmt.Errorf("cannot read the settings of %s: %w", p.Name(), err), g.win)
		return
	}
	g.projectDialog(p, spec)
}

// projectForm is the add/edit form, kept for the tests.
type projectForm struct {
	name, display, description, envFile, artifacts, cache, env *widget.Entry
	problem                                                    *widget.Label
	save                                                       *widget.Button
	dialog                                                     dialog.Dialog
}

func (f *projectForm) spec() projectadmin.Spec {
	var env []string
	for _, line := range strings.Split(f.env.Text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			env = append(env, line)
		}
	}
	return projectadmin.Spec{
		Name:            strings.TrimSpace(f.name.Text),
		DisplayName:     strings.TrimSpace(f.display.Text),
		Description:     strings.TrimSpace(f.description.Text),
		EnvironmentFile: strings.TrimSpace(f.envFile.Text),
		Artifacts:       strings.TrimSpace(f.artifacts.Text),
		Cache:           strings.TrimSpace(f.cache.Text),
		Env:             env,
	}
}

// projectDialog shows the form for a new project (p == nil) or for editing p.
func (g *gui) projectDialog(p *workspace.Project, s projectadmin.Spec) *projectForm {
	isNew := p == nil
	entry := func(text, placeholder string) *widget.Entry {
		e := widget.NewEntry()
		e.SetText(text)
		e.SetPlaceHolder(placeholder)
		return e
	}
	f := &projectForm{
		name:        entry(s.Name, "billing"),
		display:     entry(s.DisplayName, "Billing"),
		description: widget.NewMultiLineEntry(),
		envFile:     entry(s.EnvironmentFile, "none"),
		artifacts:   entry(s.Artifacts, "~/Downloads/<project>"),
		cache:       entry(s.Cache, "~/.cache/admingui/<project>"),
		env:         widget.NewMultiLineEntry(),
		problem:     widget.NewLabel(""),
	}
	f.description.SetText(s.Description)
	f.description.SetMinRowsVisible(2)
	f.description.Wrapping = fyne.TextWrapWord
	f.env.SetText(strings.Join(s.Env, "\n"))
	f.env.SetPlaceHolder("REGION=eu-west-1")
	f.env.SetMinRowsVisible(3)
	f.problem.Importance = widget.DangerImportance
	f.problem.Wrapping = fyne.TextWrapWord
	f.problem.Hide()
	if !isNew {
		f.name.Disable()
	}

	browse := func(target *widget.Entry, folder bool) fyne.CanvasObject {
		b := widget.NewButtonWithIcon("", theme.FolderOpenIcon(), func() {
			set := func(path string) { target.SetText(tildePath(path, g.ws.Dirs.Home)) }
			if folder {
				dialog.ShowFolderOpen(func(u fyne.ListableURI, err error) {
					if err == nil && u != nil {
						set(u.Path())
					}
				}, g.win)
				return
			}
			dialog.ShowFileOpen(func(r fyne.URIReadCloser, err error) {
				if err == nil && r != nil {
					set(r.URI().Path())
					_ = r.Close()
				}
			}, g.win)
		})
		return container.NewBorder(nil, nil, nil, b, target)
	}
	form := widget.NewForm(
		&widget.FormItem{Text: "Name", Widget: f.name,
			HintText: hint(isNew, "Also the name of the project's folder; it cannot be changed later.", "A project cannot be renamed.")},
		&widget.FormItem{Text: "Display name", Widget: f.display, HintText: "Shown in the list; default: the name."},
		&widget.FormItem{Text: "Description", Widget: f.description},
		&widget.FormItem{Text: "Environment file", Widget: browse(f.envFile, false),
			HintText: "Optional bash file sourced before every task, for credentials and functions."},
		&widget.FormItem{Text: "Artifacts folder", Widget: browse(f.artifacts, true), HintText: "Where runs put their files (PROJ_ARTIFACT_DIR)."},
		&widget.FormItem{Text: "Cache folder", Widget: browse(f.cache, true), HintText: "Where run logs and status are kept (PROJ_CACHE_DIR)."},
		&widget.FormItem{Text: "Variables", Widget: f.env, HintText: "One NAME=value per line, for every task of the project."},
	)

	title := "New project"
	f.save = widget.NewButtonWithIcon("Create", theme.ConfirmIcon(), nil)
	if !isNew {
		title = "Edit project " + p.Name()
		f.save.SetText("Save")
	}
	f.save.Importance = widget.HighImportance
	f.save.OnTapped = func() {
		f.problem.Hide()
		spec := f.spec()
		a := g.admin()
		err := a.Check(spec, isNew, func(name string) bool { _, ok := g.ws.Project(name); return ok })
		if err == nil {
			if isNew {
				err = a.Create(spec)
			} else {
				err = a.Update(p.Ref, spec)
			}
		}
		if err != nil {
			f.problem.SetText(err.Error())
			f.problem.Show()
			var fe *projectadmin.FieldError
			if errors.As(err, &fe) {
				g.win.Canvas().Focus(map[string]*widget.Entry{"Name": f.name, "EnvironmentFile": f.envFile,
					"Artifacts": f.artifacts, "Cache": f.cache, "Env": f.env}[fe.Field])
			}
			return
		}
		f.dialog.Hide()
		g.selected = "" // reselect after the reload
		g.doReload()
		g.tree.Select("p:" + spec.Name)
	}
	cancel := widget.NewButton("Cancel", func() { f.dialog.Hide() })
	body := container.NewBorder(nil, container.NewVBox(f.problem, container.NewHBox(layoutSpacer(), cancel, f.save)),
		nil, nil, container.NewVScroll(form))
	g.lastProjectForm = f
	f.dialog = dialog.NewCustomWithoutButtons(title, body, g.win)
	f.dialog.Resize(fyne.NewSize(680, 620))
	f.dialog.Show()
	if isNew {
		g.win.Canvas().Focus(f.name)
	} else {
		g.win.Canvas().Focus(f.display)
	}
	return f
}

func hint(isNew bool, onNew, onEdit string) string {
	if isNew {
		return onNew
	}
	return onEdit
}

// removeProject asks for confirmation, then makes admingui stop finding the project.
func (g *gui) removeProject(p *workspace.Project) {
	a := g.admin()
	plan := a.RemovePlan(p.Ref)
	if len(plan) == 0 {
		dialog.ShowInformation("Remove project", "There is nothing to remove for "+p.Name()+".", g.win)
		return
	}
	var keep []string
	if p.Project != nil {
		keep = append(keep, "its tasks in "+p.Project.TasksDir())
		if p.Project.EnvironmentFile != "" {
			keep = append(keep, "its environment file "+p.Project.EnvironmentFile)
		}
		keep = append(keep, "its run history in "+p.Project.CacheDir, "its artifacts in "+p.Project.ArtifactDir)
	} else {
		keep = append(keep, "its tasks, environment file, run history and artifacts")
	}
	msg := fmt.Sprintf("Remove %s from admingui? This will:\n\n• %s\n\nNothing is deleted. These stay where they are:\n\n• %s\n\n"+
		"To bring the project back, rename settings.cfg%s back to settings.cfg (and set the environment file again, if it had one).",
		p.DisplayName(), strings.Join(plan, "\n• "), strings.Join(keep, "\n• "), projectadmin.RemovedSuffix)
	label := widget.NewLabel(msg)
	label.Wrapping = fyne.TextWrapWord
	d := dialog.NewCustomConfirm("Remove project", "Remove", "Cancel", label, func(ok bool) {
		if !ok {
			return
		}
		done, err := a.Remove(p.Ref)
		if err != nil {
			dialog.ShowError(fmt.Errorf("removing %s: %w (done so far: %s)", p.Name(), err, strings.Join(done, "; ")), g.win)
		}
		g.selected = ""
		g.doReload()
	}, g.win)
	d.Resize(fyne.NewSize(620, 0))
	d.Show()
}

// tildePath writes a path under home as ~/…, as people write them in config files.
func tildePath(p, home string) string {
	if home == "" {
		return p
	}
	if rel, err := filepath.Rel(home, p); err == nil && rel != ".." && !strings.HasPrefix(rel, "../") {
		if rel == "." {
			return "~"
		}
		return "~/" + rel
	}
	return p
}
