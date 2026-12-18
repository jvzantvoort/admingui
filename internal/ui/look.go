package ui

import (
	"fmt"
	"image/color"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/jvzantvoort/admingui/internal/runlog"
	"github.com/jvzantvoort/admingui/internal/runner"
	"github.com/jvzantvoort/admingui/internal/status"
)

// Icons. They are functions, not variables: the theme functions need a running Fyne
// app, and this package is also linked into the command-line tool.
func iconRunning() fyne.Resource   { return theme.NewPrimaryThemedResource(theme.MediaPlayIcon()) }
func iconSuccess() fyne.Resource   { return theme.NewSuccessThemedResource(theme.ConfirmIcon()) }
func iconFailed() fyne.Resource    { return theme.NewErrorThemedResource(theme.ErrorIcon()) }
func iconCancelled() fyne.Resource { return theme.NewWarningThemedResource(theme.MediaStopIcon()) }
func iconBroken() fyne.Resource    { return theme.NewWarningThemedResource(theme.WarningIcon()) }
func iconNone() fyne.Resource      { return theme.RadioButtonIcon() }
func iconSkipped() fyne.Resource   { return theme.MediaSkipNextIcon() }
func iconUnknown() fyne.Resource   { return theme.QuestionIcon() }

// runIcon is the icon for a run state; "" means no runs yet.
func runIcon(s runner.State) fyne.Resource {
	switch s {
	case runner.StateQueued, runner.StateRunning:
		return iconRunning()
	case runner.StateSuccess:
		return iconSuccess()
	case runner.StateFailed, runner.StateLost:
		return iconFailed()
	case runner.StateCancelled:
		return iconCancelled()
	}
	return iconNone()
}

func runImportance(s runner.State) widget.Importance {
	switch s {
	case runner.StateSuccess:
		return widget.SuccessImportance
	case runner.StateFailed, runner.StateLost:
		return widget.DangerImportance
	case runner.StateCancelled:
		return widget.WarningImportance
	case runner.StateQueued, runner.StateRunning:
		return widget.HighImportance
	}
	return widget.MediumImportance
}

func stageIcon(s status.State) fyne.Resource {
	switch s {
	case status.Running:
		return iconRunning()
	case status.Success:
		return iconSuccess()
	case status.Failed:
		return iconFailed()
	case status.Skipped:
		return iconSkipped()
	case status.Unknown:
		return iconUnknown()
	}
	return iconNone()
}

// severityImportance colours a log line: grey for trace and debug, amber for warnings,
// red for errors.
func severityImportance(s runlog.Severity) widget.Importance {
	switch s.Class() {
	case runlog.SeverityTrace, runlog.SeverityDebug:
		return widget.LowImportance
	case runlog.SeverityWarn:
		return widget.WarningImportance
	case runlog.SeverityError, runlog.SeverityFatal:
		return widget.DangerImportance
	}
	return widget.MediumImportance
}

// formatDuration gives a short duration: 120ms, 12s, 3m05s, 1h02m.
func formatDuration(d time.Duration) string {
	switch {
	case d < 0:
		return "-"
	case d < time.Second:
		return fmt.Sprintf("%dms", d.Milliseconds())
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
	default:
		return fmt.Sprintf("%dh%02dm", int(d.Hours()), int(d.Minutes())%60)
	}
}

// formatAgo gives a coarse "how long ago": just now, 5m ago, 3h ago, 2d ago.
func formatAgo(t, now time.Time) string {
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}

// variantTheme forces the light or dark variant of the default theme.
type variantTheme struct {
	fyne.Theme
	variant fyne.ThemeVariant
}

func (t variantTheme) Color(n fyne.ThemeColorName, _ fyne.ThemeVariant) color.Color {
	return t.Theme.Color(n, t.variant)
}

// themeFor returns the theme for the ui.theme setting, or nil to follow the system.
func themeFor(setting string) fyne.Theme {
	switch setting {
	case "light":
		return variantTheme{theme.DefaultTheme(), theme.VariantLight}
	case "dark":
		return variantTheme{theme.DefaultTheme(), theme.VariantDark}
	}
	return nil
}

// monoLabel is a label in the monospace font.
func monoLabel(text string) *widget.Label {
	l := widget.NewLabel(text)
	l.TextStyle = fyne.TextStyle{Monospace: true}
	return l
}

// columns lays out a row: the leading objects get fixed widths, the last one the rest.
// Widths can change (a longer stage name, say); rows apply them when they are updated.
type columns struct {
	widths []float32
}

func (c *columns) MinSize(objs []fyne.CanvasObject) fyne.Size {
	var w, h float32
	pad := theme.Padding()
	for i, o := range objs {
		ms := o.MinSize()
		if i < len(c.widths) {
			w += c.widths[i] + pad
		} else {
			w += ms.Width
		}
		h = max(h, ms.Height)
	}
	return fyne.NewSize(w, h)
}

func (c *columns) Layout(objs []fyne.CanvasObject, size fyne.Size) {
	var x float32
	pad := theme.Padding()
	for i, o := range objs {
		w := size.Width - x
		if i < len(c.widths) {
			w = c.widths[i]
		}
		o.Resize(fyne.NewSize(max(w, 0), size.Height))
		o.Move(fyne.NewPos(x, 0))
		x += w + pad
	}
}

// textWidth is the width a label needs for text.
func textWidth(text string, style fyne.TextStyle) float32 {
	// A truncating label shows "…" unless it has its inner padding plus some room.
	return fyne.MeasureText(text, theme.TextSize(), style).Width + 2*theme.InnerPadding() + 2*theme.Padding()
}

// relayout applies the current column widths to a row created by a list.
func relayout(row *fyne.Container) { row.Layout.Layout(row.Objects, row.Size()) }

// setVisible shows or hides o and reports whether that changed anything.
func setVisible(o fyne.CanvasObject, visible bool) bool {
	if o.Visible() == visible {
		return false
	}
	if visible {
		o.Show()
	} else {
		o.Hide()
	}
	return true
}
