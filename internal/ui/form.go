package ui

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"github.com/jvzantvoort/admingui/internal/params"
	"github.com/jvzantvoort/admingui/internal/runner"
)

// paramInput is the input of one parameter.
type paramInput struct {
	obj fyne.CanvasObject
	get func() string
	set func(string)
}

// paramForm is the form generated from a task's parameter definitions. The input widget
// is chosen by parameter type (docs/DESIGN.md section 6); unknown types get an entry.
type paramForm struct {
	defs   []params.Definition
	inputs map[string]paramInput
	obj    fyne.CanvasObject
}

func newParamForm(defs []params.Definition, win fyne.Window) *paramForm {
	f := &paramForm{defs: defs, inputs: map[string]paramInput{}}
	if len(defs) == 0 {
		f.obj = widget.NewLabel("This task has no parameters.")
		return f
	}
	form := widget.NewForm()
	for _, d := range defs {
		in := newParamInput(d, win)
		f.inputs[d.Name] = in
		label := d.Label
		if d.Required {
			label += " *"
		}
		item := widget.NewFormItem(label, in.obj)
		item.HintText = d.Description
		form.AppendItem(item)
	}
	f.obj = form
	f.Reset()
	return f
}

func newParamInput(d params.Definition, win fyne.Window) paramInput {
	switch d.Type {
	case params.TypeChoice:
		sel := widget.NewSelect(d.Choices, nil)
		return paramInput{obj: sel, get: func() string { return sel.Selected }, set: func(s string) {
			if s == "" {
				sel.ClearSelected()
			} else {
				sel.SetSelected(s)
			}
		}}
	case params.TypeBool:
		check := widget.NewCheck("", nil)
		return paramInput{obj: check, get: func() string {
			if check.Checked {
				return "true"
			}
			return "false"
		}, set: func(s string) { check.SetChecked(s == "true") }}
	}

	var entry *widget.Entry
	if d.Type == params.TypeSecret {
		entry = widget.NewPasswordEntry()
	} else {
		entry = widget.NewEntry()
	}
	entry.Validator = func(s string) error { return params.Validate(d, s) }
	in := paramInput{obj: entry, get: func() string { return entry.Text }, set: entry.SetText}
	if d.Type == params.TypePath && win != nil {
		browse := widget.NewButton("Browse…", func() {
			dialog.ShowFileOpen(func(r fyne.URIReadCloser, err error) {
				if err == nil && r != nil {
					entry.SetText(r.URI().Path())
					r.Close()
				}
			}, win)
		})
		in.obj = container.NewBorder(nil, nil, nil, browse, entry)
	}
	return in
}

// Values returns the current input, by parameter name.
func (f *paramForm) Values() map[string]string {
	out := make(map[string]string, len(f.inputs))
	for name, in := range f.inputs {
		out[name] = in.get()
	}
	return out
}

// SetValues fills in values, for example from a previous run. Redacted secrets and
// unknown names are skipped.
func (f *paramForm) SetValues(values map[string]string) {
	for name, v := range values {
		if in, ok := f.inputs[name]; ok && v != runner.RedactedValue {
			in.set(v)
		}
	}
}

// Reset puts the defaults back.
func (f *paramForm) Reset() {
	for _, d := range f.defs {
		f.inputs[d.Name].set(d.Default)
	}
}
