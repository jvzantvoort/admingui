package ui

import (
	"embed"
	"net/url"
	"path"
	"sort"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/jvzantvoort/admingui/assets"
)

//go:embed help/*.md
var helpFiles embed.FS

// contractTopic is the ID of the task contract topic, from assets/TASK_CONTRACT.md.
const contractTopic = "contract"

// RepositoryURL is where admingui lives.
const RepositoryURL = "https://github.com/jvzantvoort/admingui"

type helpTopic struct {
	id, title, text string
}

// helpTopics are the user guide's topics, in file name order, then the task contract.
func helpTopics() []helpTopic {
	entries, _ := helpFiles.ReadDir("help")
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	var topics []helpTopic
	for _, name := range names {
		b, _ := helpFiles.ReadFile("help/" + name)
		id := strings.TrimSuffix(name, path.Ext(name))
		if _, rest, ok := strings.Cut(id, "-"); ok { // "01-getting-started" -> "getting-started"
			id = rest
		}
		topics = append(topics, newTopic(id, string(b)))
	}
	return append(topics, newTopic(contractTopic, string(assets.TaskContract())))
}

// newTopic takes the title from the first "# " heading, which it removes from the text
// (the window shows the title itself).
func newTopic(id, text string) helpTopic {
	t := helpTopic{id: id, title: id, text: text}
	first, rest, _ := strings.Cut(text, "\n")
	if title, ok := strings.CutPrefix(first, "# "); ok {
		t.title, t.text = strings.TrimSpace(title), strings.TrimLeft(rest, "\n")
	}
	return t
}

// helpWindow is the open help window, if any.
type helpWindow struct {
	win    fyne.Window
	list   *widget.List
	topics []helpTopic
}

// showHelp opens the help window at a topic ("" for the first), or switches the open
// window to it.
func (g *gui) showHelp(topic string) {
	if g.help == nil {
		g.help = g.newHelpWindow()
	}
	i := 0
	for j, t := range g.help.topics {
		if t.id == topic {
			i = j
		}
	}
	g.help.list.Select(i)
	g.help.win.Show()
	g.help.win.RequestFocus()
}

func (g *gui) newHelpWindow() *helpWindow {
	h := &helpWindow{topics: helpTopics(), win: g.app.NewWindow("admingui help")}
	title := widget.NewLabelWithStyle("", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	title.SizeName = theme.SizeNameHeadingText
	body := widget.NewRichText()
	body.Wrapping = fyne.TextWrapWord
	scroll := container.NewVScroll(container.NewPadded(container.NewVBox(title, body)))
	h.list = widget.NewList(func() int { return len(h.topics) },
		func() fyne.CanvasObject { return widget.NewLabel("Getting started with admingui") },
		func(i widget.ListItemID, o fyne.CanvasObject) { o.(*widget.Label).SetText(h.topics[i].title) })
	h.list.OnSelected = func(i widget.ListItemID) {
		title.SetText(h.topics[i].title)
		body.ParseMarkdown(h.topics[i].text)
		scroll.ScrollToTop()
	}
	split := container.NewHSplit(h.list, scroll)
	split.Offset = 0.26
	h.win.SetContent(split)
	h.win.Resize(fyne.NewSize(1100, 760))
	h.win.SetOnClosed(func() { g.help = nil })
	return h
}

// showAbout shows the version, the project's home and where admingui keeps its files.
func (g *gui) showAbout() {
	head := widget.NewLabelWithStyle("admingui "+g.opts.Version, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	head.SizeName = theme.SizeNameSubHeadingText
	text := widget.NewLabel("A desktop workbench for recurring DevOps tasks: group tasks into projects, " +
		"run them in the background, and follow their logging, stage status and history.")
	text.Wrapping = fyne.TextWrapWord
	u, _ := url.Parse(RepositoryURL)
	form := widget.NewForm()
	d := g.ws.Dirs
	for _, row := range [][2]string{
		{"Projects", d.Config},
		{"Configuration", d.GlobalConfigPath()},
		{"Run logs", d.Cache},
		{"Run index", d.DatabasePath()},
	} {
		v := monoLabel(row[1])
		v.Selectable = true
		form.Append(row[0], v)
	}
	content := container.NewVBox(head, text, widget.NewHyperlink(RepositoryURL, u), form)
	dialog.ShowCustom("About admingui", "Close", content, g.win)
}
