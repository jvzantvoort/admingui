// Package ui is the Fyne front end (docs/DESIGN.md section 12.3). It depends on the other
// internal packages; nothing depends on it.
package ui

import (
	"errors"
	"os"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"
)

// AppID is the Fyne application ID; it also names the preferences store.
const AppID = "io.github.jvzantvoort.admingui"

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
	a := app.NewWithID(AppID)
	w := a.NewWindow("admingui")
	w.SetContent(newMainLayout(opts))
	w.Resize(fyne.NewSize(1200, 760))
	w.ShowAndRun()
	return nil
}

// newMainLayout builds the static window layout. The widgets are placeholders until the
// project, task and runner packages are implemented.
func newMainLayout(opts Options) fyne.CanvasObject {
	projects := widget.NewLabel("No projects found.")

	header := widget.NewLabelWithStyle("Select a task", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	tabs := container.NewAppTabs(
		container.NewTabItem("Logging", widget.NewLabel("No run selected.")),
		container.NewTabItem("Status", widget.NewLabel("No status reported.")),
		container.NewTabItem("History", widget.NewLabel("No previous runs.")),
		container.NewTabItem("Artifacts", widget.NewLabel("No artifacts.")),
	)
	right := container.NewBorder(header, nil, nil, nil, tabs)

	split := container.NewHSplit(container.NewScroll(projects), right)
	split.Offset = 0.25

	status := widget.NewLabel("admingui " + opts.Version + " · no active runs")
	return container.NewBorder(nil, status, nil, nil, split)
}
