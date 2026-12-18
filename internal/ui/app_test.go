package ui

import (
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/test"
)

func TestMainLayoutHeadless(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()

	w := test.NewWindow(newMainLayout(Options{Version: "test"}))
	defer w.Close()

	tabs := findTabs(t, w.Content())
	want := []string{"Logging", "Status", "History", "Artifacts"}
	if len(tabs.Items) != len(want) {
		t.Fatalf("got %d tabs, want %d", len(tabs.Items), len(want))
	}
	for i, item := range tabs.Items {
		if item.Text != want[i] {
			t.Errorf("tab %d = %q, want %q", i, item.Text, want[i])
		}
	}
}

func findTabs(t *testing.T, root fyne.CanvasObject) *container.AppTabs {
	t.Helper()
	var walk func(o fyne.CanvasObject) *container.AppTabs
	walk = func(o fyne.CanvasObject) *container.AppTabs {
		var children []fyne.CanvasObject
		switch v := o.(type) {
		case *container.AppTabs:
			return v
		case *container.Split:
			children = []fyne.CanvasObject{v.Leading, v.Trailing}
		case *container.Scroll:
			children = []fyne.CanvasObject{v.Content}
		case *fyne.Container:
			children = v.Objects
		}
		for _, c := range children {
			if found := walk(c); found != nil {
				return found
			}
		}
		return nil
	}
	found := walk(root)
	if found == nil {
		t.Fatal("AppTabs not found in layout")
	}
	return found
}
