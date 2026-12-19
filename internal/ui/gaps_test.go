package ui

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"fyne.io/fyne/v2/test"

	"github.com/jvzantvoort/admingui/internal/runner"
)

func TestNodeExists(t *testing.T) {
	f := newFixture(t)
	g := f.g
	for _, tc := range []struct {
		id   string
		want bool
	}{
		{"p:billing", true},
		{"t:billing/invoice-report", true},
		{"x:billing/broken", true},
		{"t:billing/missing", false},
		{"x:billing/missing", false},
		{"p:missing", false},
	} {
		if got := g.nodeExists(tc.id); got != tc.want {
			t.Errorf("nodeExists(%q) = %v, want %v", tc.id, got, tc.want)
		}
	}
}

func TestStopRun(t *testing.T) {
	f := newFixture(t)
	g := f.g
	f.ui(func() { g.tree.Select("t:billing/slow"); g.page.startRun() })
	f.waitFor("slow run", func() bool { return g.page.run != nil && !g.page.run.ended })

	f.ui(g.page.stopRun)
	if top := g.win.Canvas().Overlays().Top(); top == nil {
		t.Fatal("stop confirmation did not open")
	} else {
		top.Hide()
	}
	if g.page.run.ended {
		t.Fatal("canceling stop confirmation ended the run")
	}
	if err := runner.Cancel(g.page.run.dir); err != nil {
		t.Fatal(err)
	}
	f.waitFor("stopped run", func() bool { return g.page.run.ended })
	if g.page.run.meta.State != runner.StateCancelled {
		t.Errorf("state = %s, want CANCELLED", g.page.run.meta.State)
	}
}

func TestArtifactsOpenActions(t *testing.T) {
	test.NewTempApp(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "report.txt")
	if err := os.WriteFile(file, []byte("report"), 0o600); err != nil {
		t.Fatal(err)
	}
	var opened []*url.URL
	var openErr error
	v := newArtifactsView(func(u *url.URL) error {
		opened = append(opened, u)
		return openErr
	}, func(err error) { openErr = err })
	v.Set(dir)
	v.list.Select(0)
	test.Tap(v.open)
	if len(opened) != 1 || opened[0].Path != file {
		t.Errorf("opened file = %v", opened)
	}
	test.Tap(v.openFolder)
	if len(opened) != 2 || opened[1].Path != dir {
		t.Errorf("opened folder = %v", opened)
	}

	openErr = errors.New("cannot open")
	v.list.Select(0)
	test.Tap(v.open)
	if openErr == nil {
		t.Error("open error was not reported")
	}
}
