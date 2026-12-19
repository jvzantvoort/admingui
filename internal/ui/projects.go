package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/jvzantvoort/admingui/internal/config"
	"github.com/jvzantvoort/admingui/internal/copier"
	"github.com/jvzantvoort/admingui/internal/projectadmin"
	"github.com/jvzantvoort/admingui/internal/task"
	"github.com/jvzantvoort/admingui/internal/workspace"
)

// menu holds the main menu and the items whose state follows the selection.
type menu struct {
	main                                                        *fyne.MainMenu
	addTask, edit, remove, setSecret, deleteSecret, listSecrets *fyne.MenuItem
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
	g.menu.addTask = item("Add task…", theme.ContentAddIcon(), "", g.addTask)
	g.menu.edit = item("Edit project…", theme.DocumentCreateIcon(), fyne.KeyE, g.editSelectedProject)
	g.menu.remove = item("Remove project…", theme.ContentRemoveIcon(), "", g.removeSelectedProject)
	g.menu.setSecret = item("Set secret…", theme.VisibilityIcon(), "", g.setSelectedSecret)
	g.menu.deleteSecret = item("Delete secret…", theme.DeleteIcon(), "", g.deleteSelectedSecret)
	g.menu.listSecrets = item("Manage secrets…", theme.ListIcon(), "", g.listSelectedSecrets)
	reload := item("Reload", theme.ViewRefreshIcon(), fyne.KeyR, g.doReload)
	quit := item("Quit", nil, fyne.KeyQ, g.confirmClose)
	quit.IsQuit = true // Fyne then uses it instead of adding a Quit that skips confirmClose

	projects := fyne.NewMenu("Projects", newItem, g.menu.addTask, g.menu.edit, g.menu.remove,
		fyne.NewMenuItemSeparator(), g.menu.setSecret, g.menu.deleteSecret, g.menu.listSecrets,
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
	g.menu.addTask.Disabled, g.menu.edit.Disabled, g.menu.remove.Disabled = !ok, !ok, !ok
	g.menu.setSecret.Disabled, g.menu.deleteSecret.Disabled, g.menu.listSecrets.Disabled = !ok, !ok, !ok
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

type taskForm struct {
	source, id, name, description, command *widget.Entry
	problem                                *widget.Label
	save                                   *widget.Button
	dialog                                 dialog.Dialog
}

func (g *gui) addTask() {
	p, ok := g.selectedProject()
	if !ok || p.Project == nil {
		return
	}
	if len(g.ws.Config.Sources) == 0 {
		dialog.ShowInformation("Add task", "No task sources are configured. Add a sources list to "+g.ws.Dirs.GlobalConfigPath()+".", g.win)
		return
	}
	f := &taskForm{
		source:      widget.NewEntry(),
		id:          widget.NewEntry(),
		name:        widget.NewEntry(),
		description: widget.NewMultiLineEntry(),
		command:     widget.NewEntry(),
		problem:     widget.NewLabel(""),
	}
	f.source.SetPlaceHolder("Choose a task source")
	f.id.SetPlaceHolder("daily-report")
	f.name.SetPlaceHolder("Daily report")
	f.description.SetMinRowsVisible(2)
	f.command.SetPlaceHolder("Default command or target")
	f.problem.Importance = widget.DangerImportance
	f.problem.Wrapping = fyne.TextWrapWord
	f.problem.Hide()
	sourceNames := make([]string, len(g.ws.Config.Sources))
	for i, source := range g.ws.Config.Sources {
		sourceNames[i] = source.Name
	}
	source := widget.NewSelect(sourceNames, func(name string) { f.source.SetText(name) })
	source.SetSelected(sourceNames[0])
	f.source.SetText(sourceNames[0])
	generatedName := taskDisplayName("task")
	f.name.SetText(generatedName)
	f.id.OnChanged = func(value string) {
		if f.name.Text == generatedName {
			generatedName = taskDisplayName(value)
			f.name.SetText(generatedName)
		}
	}
	form := widget.NewForm(
		&widget.FormItem{Text: "Source", Widget: source, HintText: "A Copier template configured in config.yaml."},
		&widget.FormItem{Text: "Task ID", Widget: f.id, HintText: "Letters, digits, \".\", \"_\" and \"-\"."},
		&widget.FormItem{Text: "Task name", Widget: f.name},
		&widget.FormItem{Text: "Description", Widget: f.description},
		&widget.FormItem{Text: "Default command / target", Widget: f.command,
			HintText: "Passed to every source as the standard default_command and default_target answer."},
	)
	f.save = widget.NewButtonWithIcon("Create", theme.ConfirmIcon(), nil)
	f.save.Importance = widget.HighImportance
	f.save.OnTapped = func() {
		f.problem.Hide()
		id := strings.TrimSpace(f.id.Text)
		if !task.ValidID(id) {
			f.problem.SetText("Use a valid task ID: letters, digits, \".\", \"_\" and \"-\", starting with a letter or digit.")
			f.problem.Show()
			return
		}
		if _, err := os.Lstat(p.Project.TaskDir(id)); err == nil {
			f.problem.SetText(fmt.Sprintf("Task %q already exists.", id))
			f.problem.Show()
			return
		} else if !errors.Is(err, os.ErrNotExist) {
			f.problem.SetText(fmt.Sprintf("Cannot use task directory: %v", err))
			f.problem.Show()
			return
		}
		var selected config.TemplateSource
		for _, candidate := range g.ws.Config.Sources {
			if candidate.Name == f.source.Text {
				selected = candidate
				break
			}
		}
		if selected.URL == "" {
			f.problem.SetText("Choose a task source.")
			f.problem.Show()
			return
		}
		answers := map[string]string{
			copier.AnswerProject:        p.Name(),
			copier.AnswerTaskID:         id,
			copier.AnswerTaskName:       strings.TrimSpace(f.name.Text),
			copier.AnswerDescription:    strings.TrimSpace(f.description.Text),
			copier.AnswerDefaultCommand: strings.TrimSpace(f.command.Text),
			copier.AnswerDefaultTarget:  strings.TrimSpace(f.command.Text),
		}
		if answers[copier.AnswerTaskName] == "" {
			answers[copier.AnswerTaskName] = taskDisplayName(id)
		}
		// Copier task sources create their own <task_id>/ directory. Render into
		// the tasks parent, otherwise the task is nested one level too deep.
		if err := g.copier.Copy(context.Background(), selected.URL, p.Project.TasksDir(), answers); err != nil {
			f.problem.SetText(err.Error())
			f.problem.Show()
			return
		}
		if _, err := task.Load(p.Project, id); err != nil {
			f.problem.SetText(fmt.Sprintf("The generated task does not load: %v", err))
			f.problem.Show()
			return
		}
		f.dialog.Hide()
		g.selected = ""
		g.doReload()
		g.tree.Select("t:" + p.Name() + "/" + id)
	}
	cancel := widget.NewButton("Cancel", func() { f.dialog.Hide() })
	f.dialog = dialog.NewCustomWithoutButtons("Add task to "+p.DisplayName(), container.NewBorder(nil,
		container.NewVBox(f.problem, container.NewHBox(layoutSpacer(), cancel, f.save)), nil, nil,
		container.NewVScroll(form)), g.win)
	f.dialog.Resize(fyne.NewSize(680, 560))
	f.dialog.Show()
	g.lastTaskForm = f
	g.win.Canvas().Focus(f.id)
}

func taskDisplayName(id string) string {
	id = strings.NewReplacer("-", " ", "_", " ", ".", " ").Replace(id)
	if id == "" {
		return ""
	}
	return strings.ToUpper(id[:1]) + id[1:]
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

func (g *gui) setSelectedSecret() {
	if p, ok := g.selectedProject(); ok {
		g.secretDialog(p, false)
	}
}

func (g *gui) deleteSelectedSecret() {
	if p, ok := g.selectedProject(); ok {
		g.secretDialog(p, true)
	}
}

func (g *gui) listSelectedSecrets() {
	p, ok := g.selectedProject()
	if !ok {
		return
	}
	stored, err := g.secretStore.List(p.Name())
	if err != nil {
		dialog.ShowError(err, g.win)
		return
	}
	type row struct {
		name, key, status string
	}
	var rows []row
	seen := map[string]bool{}
	if p.Project != nil {
		for _, secret := range p.Project.Secrets {
			seen[secret.Key] = true
			status := "Registered, value missing"
			if slices.Contains(stored, secret.Key) {
				status = "Registered and stored"
			}
			rows = append(rows, row{secret.Name, secret.Key, status})
		}
	}
	for _, key := range stored {
		if !seen[key] {
			rows = append(rows, row{"-", key, "Stored, not registered"})
		}
	}
	if len(rows) == 0 {
		rows = append(rows, row{"-", "-", "No secrets registered or stored"})
	}

	table := widget.NewTable(
		func() (int, int) { return len(rows) + 1, 3 },
		func() fyne.CanvasObject {
			label := widget.NewLabel("")
			label.Truncation = fyne.TextTruncateEllipsis
			return label
		},
		func(id widget.TableCellID, obj fyne.CanvasObject) {
			label := obj.(*widget.Label)
			if id.Row == 0 {
				label.TextStyle = fyne.TextStyle{Bold: true}
				label.SetText([]string{"Environment variable", "Keyring key", "Status"}[id.Col])
				return
			}
			item := rows[id.Row-1]
			label.TextStyle = fyne.TextStyle{}
			label.SetText([]string{item.name, item.key, item.status}[id.Col])
		})
	table.SetColumnWidth(0, 190)
	table.SetColumnWidth(1, 220)
	table.SetColumnWidth(2, 230)
	table.SetRowHeight(0, 36)

	edit := widget.NewButton("Edit registrations…", func() {
		g.editProject(p)
	})
	set := widget.NewButton("Set value…", func() {
		g.secretDialog(p, false)
	})
	close := widget.NewButton("Close", nil)
	body := container.NewBorder(
		widget.NewLabel("Registered secrets are exposed to tasks as environment variables. Values stay in GNOME Keyring."),
		container.NewHBox(layoutSpacer(), edit, set, close),
		nil, nil, table)
	d := dialog.NewCustomWithoutButtons("Secrets for "+p.DisplayName(), body, g.win)
	close.OnTapped = d.Hide
	d.Resize(fyne.NewSize(720, 360))
	d.Show()
}

func (g *gui) secretDialog(p *workspace.Project, deleting bool) {
	if p.Project == nil || len(p.Project.Secrets) == 0 {
		dialog.ShowInformation("Project secrets", "Add entries to the project's Secrets field before managing keyring values.", g.win)
		return
	}
	names := make([]string, len(p.Project.Secrets))
	keys := make(map[string]string, len(names))
	for i, secret := range p.Project.Secrets {
		names[i], keys[secret.Name] = secret.Name, secret.Key
	}
	name := widget.NewSelect(names, nil)
	value := widget.NewPasswordEntry()
	form := widget.NewForm(widget.NewFormItem("Environment variable", name))
	if !deleting {
		form.Append("Value", value)
	}
	title, action := "Set secret", "Save"
	if deleting {
		title, action = "Delete secret", "Delete"
	}
	d := dialog.NewCustomConfirm(title, action, "Cancel", form, func(ok bool) {
		if !ok || name.Selected == "" {
			return
		}
		var err error
		if deleting {
			err = g.secretStore.Delete(p.Name(), keys[name.Selected])
		} else {
			err = g.secretStore.Set(p.Name(), keys[name.Selected], value.Text)
		}
		if err != nil {
			dialog.ShowError(err, g.win)
		}
	}, g.win)
	d.Resize(fyne.NewSize(420, 0))
	d.Show()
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
	name, display, description, envFile, artifacts, cache, env, secrets *widget.Entry
	problem                                                             *widget.Label
	save                                                                *widget.Button
	dialog                                                              dialog.Dialog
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
		Secrets:         lines(f.secrets.Text),
	}
}

func lines(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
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
		secrets:     widget.NewMultiLineEntry(),
		problem:     widget.NewLabel(""),
	}
	f.description.SetText(s.Description)
	f.description.SetMinRowsVisible(2)
	f.description.Wrapping = fyne.TextWrapWord
	f.env.SetText(strings.Join(s.Env, "\n"))
	f.env.SetPlaceHolder("REGION=eu-west-1")
	f.env.SetMinRowsVisible(3)
	f.secrets.SetText(strings.Join(s.Secrets, "\n"))
	f.secrets.SetPlaceHolder("API_TOKEN or USERNAME=login-password")
	f.secrets.SetMinRowsVisible(3)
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
		&widget.FormItem{Text: "Secret registrations", Widget: f.secrets,
			HintText: "One ENV_NAME or ENV_NAME=keyring-key per line. Then use Projects > Manage secrets… to set values."},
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
					"Artifacts": f.artifacts, "Cache": f.cache, "Env": f.env, "Secrets": f.secrets}[fe.Field])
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
