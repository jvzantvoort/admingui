package ui

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/jvzantvoort/admingui/internal/projectadmin"
	"github.com/jvzantvoort/admingui/internal/workspace"
)

// withReload lets the fixture reload its workspace from disk, as the real GUI does.
func withReload(f *fixture) {
	dirs := f.g.ws.Dirs
	f.g.reload = func() (*workspace.Workspace, error) {
		return workspace.Load(dirs, map[string]string{"HOME": dirs.Home}, func(string) string { return "" })
	}
}

// findButton finds a button by its text in o, for buttons tests cannot reach otherwise.
func findButton(t *testing.T, o fyne.CanvasObject, text string) *widget.Button {
	switch w := o.(type) {
	case *widget.Button:
		if w.Text == text {
			return w
		}
	case *fyne.Container:
		for _, c := range w.Objects {
			if b := findButton(t, c, text); b != nil {
				return b
			}
		}
	case fyne.Widget:
		r := test.TempWidgetRenderer(t, w)
		for _, c := range r.Objects() {
			if b := findButton(t, c, text); b != nil {
				return b
			}
		}
	}
	return nil
}

func menuLabels(m *fyne.Menu) []string {
	var out []string
	for _, it := range m.Items {
		if !it.IsSeparator {
			out = append(out, it.Label)
		}
	}
	return out
}

func TestMenu(t *testing.T) {
	f := newFixture(t)
	g := f.g
	m := g.menu.main
	if len(m.Items) != 2 || m.Items[0].Label != "Projects" || m.Items[1].Label != "Help" {
		t.Fatalf("menus: %+v", m.Items)
	}
	if got := strings.Join(menuLabels(m.Items[0]), ","); got != "New project…,Edit project…,Remove project…,Reload,Quit" {
		t.Errorf("Projects: %s", got)
	}
	if got := strings.Join(menuLabels(m.Items[1]), ","); got != "User guide,Task contract,About admingui" {
		t.Errorf("Help: %s", got)
	}
	if quit := m.Items[0].Items[len(m.Items[0].Items)-1]; !quit.IsQuit || quit.Action == nil {
		t.Error("Quit must be our own item, so that it asks about active runs")
	}
	if !g.menu.edit.Disabled || !g.menu.remove.Disabled {
		t.Error("Edit and Remove are enabled without a selection")
	}
	f.ui(func() { g.tree.Select("t:billing/slow") })
	if g.menu.edit.Disabled || g.menu.remove.Disabled {
		t.Error("Edit and Remove are disabled with a task selected")
	}
	if p, ok := g.selectedProject(); !ok || p.Name() != "billing" {
		t.Errorf("selected project: %v", p)
	}
}

func TestNewProject(t *testing.T) {
	f := newFixture(t)
	withReload(f)
	g := f.g
	var form *projectForm
	f.ui(func() { form = g.projectDialog(nil, projectadmin.Spec{}) })
	f.screenshot("10-new-project")

	// A bad name keeps the dialog open with the problem shown, and writes nothing.
	f.ui(func() {
		form.name.SetText("bad name")
		test.Tap(form.save)
	})
	if !form.problem.Visible() || !strings.Contains(form.problem.Text, "letters, digits") {
		t.Errorf("problem: %q visible=%v", form.problem.Text, form.problem.Visible())
	}
	if _, err := os.Stat(filepath.Join(g.ws.Dirs.Config, "bad name")); err == nil {
		t.Error("a project folder was created for an invalid name")
	}
	f.ui(func() {
		form.name.SetText("billing")
		test.Tap(form.save)
	})
	if !strings.Contains(form.problem.Text, "already a project") {
		t.Errorf("duplicate name: %q", form.problem.Text)
	}

	f.ui(func() {
		form.name.SetText("reports")
		form.display.SetText("Reports")
		form.description.SetText("Weekly reports.")
		form.artifacts.SetText("~/Reports")
		form.env.SetText("REGION=eu-west-1\n\n  FORMAT=pdf  \n")
		test.Tap(form.save)
	})
	if form.problem.Visible() {
		t.Fatalf("problem: %s", form.problem.Text)
	}
	p, ok := g.ws.Project("reports")
	if !ok || p.Err != nil || p.DisplayName() != "Reports" || p.Project.ArtifactDir != filepath.Join(g.ws.Dirs.Home, "Reports") ||
		len(p.Project.Env) != 2 || p.Project.Env[1].Value != "pdf" {
		t.Fatalf("project: %+v", p)
	}
	if g.selected != "p:reports" {
		t.Errorf("selected %q, want the new project", g.selected)
	}
	f.screenshot("11-new-project-created")
}

func TestEditProject(t *testing.T) {
	f := newFixture(t)
	withReload(f)
	g := f.g
	settings := filepath.Join(g.ws.Dirs.Config, "billing", "settings.cfg")
	write(t, settings, "# keep this comment\ndisplay_name: Billing\ndescription: Invoicing and dunning.\n")
	f.ui(func() { g.doReload(); g.tree.Select("p:billing") })

	p, _ := g.selectedProject()
	var form *projectForm
	f.ui(func() {
		g.editProject(p)
		form = g.lastProjectForm
	})
	if form == nil || !form.name.Disabled() || form.display.Text != "Billing" || form.description.Text != "Invoicing and dunning." {
		t.Fatalf("edit form: %+v", form)
	}
	f.screenshot("12-edit-project")
	f.ui(func() {
		form.display.SetText("Billing & invoicing")
		test.Tap(form.save)
	})
	if p, _ := g.ws.Project("billing"); p.DisplayName() != "Billing & invoicing" {
		t.Errorf("display name: %s", p.DisplayName())
	}
	if b, _ := os.ReadFile(settings); !strings.Contains(string(b), "# keep this comment") {
		t.Errorf("comment lost:\n%s", b)
	}

	// A broken project can be repaired from the dialog.
	f.ui(func() { g.tree.Select("p:infra") })
	if p, _ := g.ws.Project("infra"); p.Err == nil {
		t.Fatal("infra should be broken")
	}
	f.ui(func() {
		p, _ := g.selectedProject()
		g.editProject(p)
		form = g.lastProjectForm
	})
	if form.artifacts.Text != "relative/path" {
		t.Errorf("artifacts = %q", form.artifacts.Text)
	}
	f.ui(func() { test.Tap(form.save) })
	if !strings.Contains(form.problem.Text, "absolute path") {
		t.Errorf("problem: %q", form.problem.Text)
	}
	f.ui(func() {
		form.artifacts.SetText("~/Downloads/infra")
		test.Tap(form.save)
	})
	if p, _ := g.ws.Project("infra"); p.Err != nil {
		t.Errorf("infra still broken: %v", p.Err)
	}
}

func TestRemoveProject(t *testing.T) {
	f := newFixture(t)
	withReload(f)
	g := f.g
	f.ui(func() { g.tree.Select("p:billing") })
	f.ui(g.removeSelectedProject)
	top := g.win.Canvas().Overlays().Top()
	if top == nil {
		t.Fatal("no confirmation dialog")
	}
	f.screenshot("13-remove-project")
	text := ""
	var walk func(o fyne.CanvasObject)
	walk = func(o fyne.CanvasObject) {
		switch w := o.(type) {
		case *widget.Label:
			text += w.Text
		case *fyne.Container:
			for _, c := range w.Objects {
				walk(c)
			}
		case fyne.Widget:
			for _, c := range test.TempWidgetRenderer(t, w).Objects() {
				walk(c)
			}
		}
	}
	walk(top)
	for _, want := range []string{"Nothing is deleted", "settings.cfg.removed", filepath.Join("billing", "tasks")} {
		if !strings.Contains(text, want) {
			t.Errorf("confirmation lacks %q:\n%s", want, text)
		}
	}
	remove := findButton(t, top, "Remove")
	if remove == nil {
		t.Fatal("no Remove button")
	}
	f.ui(func() { test.Tap(remove) })
	if _, ok := g.ws.Project("billing"); ok {
		t.Error("billing is still shown")
	}
	for _, keep := range []string{"settings.cfg.removed", filepath.Join("tasks", "slow", "task.yaml")} {
		if _, err := os.Stat(filepath.Join(g.ws.Dirs.Config, "billing", keep)); err != nil {
			t.Errorf("%s: %v", keep, err)
		}
	}
	if !g.menu.edit.Disabled {
		t.Error("Edit is enabled after the selected project was removed")
	}
}

func TestWelcomeWithoutProjects(t *testing.T) {
	f := newFixture(t)
	withReload(f)
	g := f.g
	for _, name := range []string{"billing", "infra"} {
		if err := os.Rename(filepath.Join(g.ws.Dirs.Config, name), filepath.Join(g.ws.Dirs.Config, "."+name)); err != nil {
			t.Fatal(err)
		}
	}
	f.ui(g.doReload)
	content := g.right.Objects[0]
	if findButton(t, content, "New project…") == nil || findButton(t, content, "User guide") == nil {
		t.Error("the empty welcome page lacks its buttons")
	}
	f.screenshot("14-welcome-empty")
}

func TestHelp(t *testing.T) {
	topics := helpTopics()
	if len(topics) < 10 || topics[len(topics)-1].id != contractTopic || topics[0].id != "getting-started" {
		t.Fatalf("topics: %d, first %q, last %q", len(topics), topics[0].id, topics[len(topics)-1].id)
	}
	for _, tp := range topics {
		if tp.title == tp.id || strings.HasPrefix(tp.text, "# ") || strings.TrimSpace(tp.text) == "" {
			t.Errorf("topic %s: title %q, text starts %q", tp.id, tp.title, tp.text[:min(20, len(tp.text))])
		}
		if r := widget.NewRichTextFromMarkdown(tp.text); len(r.Segments) == 0 {
			t.Errorf("topic %s renders nothing", tp.id)
		}
	}

	// Code blocks do not wrap: a longer line is cut off in the help window.
	code := regexp.MustCompile("(?s)```[a-z]*\n(.*?)```")
	for _, tp := range topics {
		for _, m := range code.FindAllStringSubmatch(tp.text, -1) {
			for _, line := range strings.Split(m[1], "\n") {
				if n := len([]rune(line)); n > 80 {
					t.Errorf("topic %s: a code line of %d characters: %s", tp.id, n, line)
				}
			}
		}
	}

	// Every "Projects > X" and "Help > X" in the guide names a real menu item.
	f := newFixture(t)
	items := map[string]bool{}
	for _, m := range f.g.menu.main.Items {
		for _, it := range m.Items {
			items[m.Label+" > "+strings.TrimSuffix(it.Label, "…")] = true
		}
	}
	ref := regexp.MustCompile(`\b(Projects|Help) > ([A-Z][A-Za-z ]*[a-z])`)
	for _, tp := range topics {
		for _, m := range ref.FindAllStringSubmatch(tp.text, -1) {
			if !items[m[1]+" > "+m[2]] {
				t.Errorf("topic %s refers to %q, which is not a menu item", tp.id, m[0])
			}
		}
	}

	g := f.g
	f.ui(func() { g.showHelp("") })
	if g.help == nil {
		t.Fatal("no help window")
	}
	f.ui(func() { g.showHelp("python-tasks") })
	f.ui(func() { g.showHelp(contractTopic) })
	scroll := g.help.win.Content().(*container.Split).Trailing.(*container.Scroll)
	title := scroll.Content.(*fyne.Container).Objects[0].(*fyne.Container).Objects[0].(*widget.Label)
	if title.Text != "The admingui task contract" {
		t.Errorf("contract title: %q", title.Text)
	}
	f.ui(g.showAbout)
}
