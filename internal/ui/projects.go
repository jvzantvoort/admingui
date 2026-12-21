package ui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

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

// taskForm is the Add task dialog. Task ID, name and description are always
// asked; the other fields are the questions of the chosen source's copier.yml.
type taskForm struct {
	source                *widget.Select
	id, name, description *widget.Entry
	form                  *widget.Form
	base                  []*widget.FormItem // the fields every source gets
	fields                []*answerField     // the source's own questions
	status, problem       *widget.Label
	save                  *widget.Button
	dialog                dialog.Dialog
	loads                 int  // counts question loads; a late answer of an older one is dropped
	ready                 bool // the questions of the chosen source are shown
}

// answerField is the input for one of a template's questions.
type answerField struct {
	q      copier.Question
	entry  *widget.Entry
	check  *widget.Check
	choice *widget.Select
	multi  *widget.CheckGroup
}

func newAnswerField(q copier.Question) *answerField {
	a := &answerField{q: q}
	switch {
	case q.Type == "bool":
		a.check = widget.NewCheck("", nil)
		a.check.SetChecked(q.Default == "true" || q.Default == "True" || q.Default == "yes")
	case len(q.Choices) > 0 && q.Multiselect:
		a.multi = widget.NewCheckGroup(choiceLabels(q.Choices), nil)
		var selected []string
		for _, c := range q.Choices {
			if slices.Contains(q.DefaultList, c.Value) {
				selected = append(selected, c.Label)
			}
		}
		a.multi.SetSelected(selected)
	case len(q.Choices) > 0:
		a.choice = widget.NewSelect(choiceLabels(q.Choices), nil)
		for _, c := range q.Choices {
			if !q.DefaultTemplated && c.Value == q.Default {
				a.choice.SetSelected(c.Label)
			}
		}
	default:
		if q.Secret {
			a.entry = widget.NewPasswordEntry()
		} else if q.Multiline || q.Type == "yaml" || q.Type == "json" {
			a.entry = widget.NewMultiLineEntry()
			a.entry.SetMinRowsVisible(3)
		} else {
			a.entry = widget.NewEntry()
		}
		if q.DefaultTemplated {
			a.entry.SetPlaceHolder("(computed by the template)")
		} else {
			a.entry.SetText(q.Default)
		}
		if q.Placeholder != "" && !isTemplate(q.Placeholder) {
			a.entry.SetPlaceHolder(q.Placeholder)
		}
	}
	return a
}

func isTemplate(s string) bool { return strings.Contains(s, "{{") || strings.Contains(s, "{%") }

func choiceLabels(cs []copier.Choice) []string {
	labels := make([]string, len(cs))
	for i, c := range cs {
		labels[i] = c.Label
	}
	return labels
}

func choiceValue(cs []copier.Choice, label string) string {
	for _, c := range cs {
		if c.Label == label {
			return c.Value
		}
	}
	return label
}

func (a *answerField) widget() fyne.CanvasObject {
	switch {
	case a.check != nil:
		return a.check
	case a.multi != nil:
		return a.multi
	case a.choice != nil:
		return a.choice
	}
	return a.entry
}

// value is the answer to pass to Copier; ok is false to leave the question to
// its default (an empty field, or no choice made).
func (a *answerField) value() (string, bool) {
	switch {
	case a.check != nil:
		return strconv.FormatBool(a.check.Checked), true
	case a.multi != nil:
		values := make([]string, len(a.multi.Selected))
		for i, label := range a.multi.Selected {
			values[i] = choiceValue(a.q.Choices, label)
		}
		out, _ := json.Marshal(values) // a YAML flow list, as Copier wants it
		return string(out), true
	case a.choice != nil:
		if a.choice.Selected == "" {
			return "", false
		}
		return choiceValue(a.q.Choices, a.choice.Selected), true
	}
	if a.entry.Text == "" {
		return "", false
	}
	return a.entry.Text, true
}

func (a *answerField) item() *widget.FormItem {
	label := a.q.Name
	hint := a.q.Help
	if a.q.DefaultTemplated && a.entry != nil {
		hint = strings.TrimSpace(hint + " Leave empty for the template's default.")
	}
	if a.q.Conditional {
		hint = strings.TrimSpace(hint + " Only used when the template asks for it.")
	}
	return &widget.FormItem{Text: label, Widget: a.widget(), HintText: hint}
}

// questionsHandledByForm are answered by the fixed fields or filled in by admingui.
var questionsHandledByForm = []string{copier.AnswerProject, copier.AnswerTaskID, copier.AnswerTaskName, copier.AnswerDescription}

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
		id:          widget.NewEntry(),
		name:        widget.NewEntry(),
		description: widget.NewMultiLineEntry(),
		status:      widget.NewLabel(""),
		problem:     widget.NewLabel(""),
	}
	f.id.SetPlaceHolder("daily-report")
	f.name.SetPlaceHolder("Daily report")
	f.description.SetMinRowsVisible(2)
	f.status.Wrapping = fyne.TextWrapWord
	f.status.Hide()
	f.problem.Importance = widget.DangerImportance
	f.problem.Wrapping = fyne.TextWrapWord
	f.problem.Hide()
	sourceNames := make([]string, len(g.ws.Config.Sources))
	for i, source := range g.ws.Config.Sources {
		sourceNames[i] = source.Name
	}
	generatedName := ""
	f.id.OnChanged = func(value string) {
		if f.name.Text == generatedName {
			generatedName = taskDisplayName(strings.TrimSpace(value))
			f.name.SetText(generatedName)
		}
	}
	f.base = []*widget.FormItem{
		{Text: "Task ID", Widget: f.id, HintText: "Letters, digits, \".\", \"_\" and \"-\"."},
		{Text: "Task name", Widget: f.name},
		{Text: "Description", Widget: f.description},
	}
	f.source = widget.NewSelect(sourceNames, func(name string) { g.loadTaskQuestions(f, name) })
	f.form = widget.NewForm(f.formItems()...)
	f.save = widget.NewButtonWithIcon("Create", theme.ConfirmIcon(), func() { g.createTask(p, f) })
	f.save.Importance = widget.HighImportance
	cancel := widget.NewButton("Cancel", func() { f.dialog.Hide() })
	f.dialog = dialog.NewCustomWithoutButtons("Add task to "+p.DisplayName(), container.NewBorder(nil,
		container.NewVBox(f.status, f.problem, container.NewHBox(layoutSpacer(), cancel, f.save)), nil, nil,
		container.NewVScroll(f.form)), g.win)
	f.dialog.Resize(fyne.NewSize(680, 560))
	f.source.SetSelected(sourceNames[0]) // loads its questions
	f.dialog.Show()
	g.lastTaskForm = f
	g.win.Canvas().Focus(f.id)
}

func (f *taskForm) formItems() []*widget.FormItem {
	items := []*widget.FormItem{{Text: "Source", Widget: f.source, HintText: "A Copier template configured in config.yaml."}}
	items = append(items, f.base...)
	for _, a := range f.fields {
		items = append(items, a.item())
	}
	return items
}

// loadTaskQuestions reads the questions of the named source in the background
// (a Git source is cloned) and shows them in the form.
func (g *gui) loadTaskQuestions(f *taskForm, name string) {
	var source config.TemplateSource
	for _, candidate := range g.ws.Config.Sources {
		if candidate.Name == name {
			source = candidate
		}
	}
	f.loads++
	load := f.loads
	f.ready = false
	f.save.Disable()
	f.fields = nil
	f.form.Items = f.formItems()
	f.form.Refresh()
	f.problem.Hide()
	f.status.SetText("Reading the questions of " + source.URL + "…")
	f.status.Show()
	run := g.copier
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		qs, err := run.Questions(ctx, source.URL)
		g.do(func() {
			if load != f.loads {
				return
			}
			f.status.Hide()
			if err != nil {
				f.problem.SetText(fmt.Sprintf("Cannot read the questions of %s: %v", source.Name, err))
				f.problem.Show()
				return
			}
			g.showTaskQuestions(f, qs)
		})
	}()
}

// showTaskQuestions puts the template's questions in the form. Its help and
// literal defaults for the fixed fields are used as hints and starting values.
func (g *gui) showTaskQuestions(f *taskForm, qs []copier.Question) {
	f.base[0].HintText = "Letters, digits, \".\", \"_\" and \"-\"."
	f.base[1].HintText, f.base[2].HintText = "", ""
	for _, q := range qs {
		switch q.Name {
		case copier.AnswerTaskID:
			if q.Help != "" {
				f.base[0].HintText = q.Help + ". " + f.base[0].HintText
			}
			if q.HasLiteralDefault() {
				f.id.SetPlaceHolder(q.Default)
			}
		case copier.AnswerTaskName:
			f.base[1].HintText = q.Help
		case copier.AnswerDescription:
			f.base[2].HintText = q.Help
			if q.HasLiteralDefault() && strings.TrimSpace(f.description.Text) == "" {
				f.description.SetText(q.Default)
			}
		}
		if !slices.Contains(questionsHandledByForm, q.Name) {
			f.fields = append(f.fields, newAnswerField(q))
		}
	}
	f.form.Items = f.formItems()
	f.form.Refresh()
	f.ready = true
	f.save.Enable()
}

// createTask checks the form and renders the source into the project's tasks.
func (g *gui) createTask(p *workspace.Project, f *taskForm) {
	if !f.ready {
		return
	}
	f.problem.Hide()
	fail := func(msg string) {
		f.problem.SetText(msg)
		f.problem.Show()
	}
	id := strings.TrimSpace(f.id.Text)
	name := strings.TrimSpace(f.name.Text)
	description := strings.TrimSpace(f.description.Text)
	switch {
	case !task.ValidID(id):
		fail("Use a valid task ID: letters, digits, \".\", \"_\" and \"-\", starting with a letter or digit.")
		return
	case name == "":
		fail("Enter a task name.")
		return
	case description == "":
		fail("Enter a description.")
		return
	}
	if _, err := os.Lstat(p.Project.TaskDir(id)); err == nil {
		fail(fmt.Sprintf("Task %q already exists.", id))
		return
	} else if !errors.Is(err, os.ErrNotExist) {
		fail(fmt.Sprintf("Cannot use task directory: %v", err))
		return
	}
	var selected config.TemplateSource
	for _, candidate := range g.ws.Config.Sources {
		if candidate.Name == f.source.Selected {
			selected = candidate
			break
		}
	}
	if selected.URL == "" {
		fail("Choose a task source.")
		return
	}
	answers := map[string]string{
		copier.AnswerProject:     p.Name(),
		copier.AnswerTaskID:      id,
		copier.AnswerTaskName:    name,
		copier.AnswerDescription: description,
	}
	for _, a := range f.fields {
		if value, ok := a.value(); ok {
			answers[a.q.Name] = value
		}
	}
	// Copier task sources create their own <task_id>/ directory. Render into
	// the tasks parent, otherwise the task is nested one level too deep.
	if err := g.copier.Copy(context.Background(), selected.URL, p.Project.TasksDir(), answers); err != nil {
		fail(err.Error())
		return
	}
	if _, err := task.Load(p.Project, id); err != nil {
		fail(fmt.Sprintf("The generated task does not load: %v", err))
		return
	}
	f.dialog.Hide()
	g.selected = ""
	g.doReload()
	g.tree.Select("t:" + p.Name() + "/" + id)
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
