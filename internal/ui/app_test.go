package ui

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"

	"github.com/jvzantvoort/admingui/internal/runlog"
	"github.com/jvzantvoort/admingui/internal/runner"
	"github.com/jvzantvoort/admingui/internal/status"
	"github.com/jvzantvoort/admingui/internal/store"
	"github.com/jvzantvoort/admingui/internal/workspace"
	"github.com/jvzantvoort/admingui/internal/xdg"
)

const superviseEnv = "ADMINGUI_TEST_SUPERVISE"

// TestMain lets the test binary act as the run supervisor.
func TestMain(m *testing.M) {
	if os.Getenv(superviseEnv) == "1" {
		for i, a := range os.Args {
			if a == "--run-dir" && i+1 < len(os.Args) {
				if err := runner.Supervise(os.Args[i+1]); err != nil {
					fmt.Fprintln(os.Stderr, "supervise:", err)
					os.Exit(1)
				}
				os.Exit(0)
			}
		}
		os.Exit(2)
	}
	os.Exit(m.Run())
}

const reportCommand = `
log() { printf '{"time":"%s","severity_text":"%s","stage":"%s","body":"%s","attributes":{"customer.count":%d}}\n' \
  "$(date -u +%Y-%m-%dT%H:%M:%S.%NZ)" "$1" "$2" "$3" "$4" >> "$ADMINGUI_LOG_FILE"; }
log INFO fetch "Fetching invoices for $MONTH" 0
log DEBUG fetch "GET /api/invoices?month=$MONTH" 0
log INFO fetch "Fetched 1243 invoices" 1243
cat > "$ADMINGUI_STATUS_FILE" <<JSON
{"schema_version":1,"message":"Report for $MONTH ready","progress":1,
 "stages":[{"id":"fetch","name":"Fetch data","state":"SUCCESS","started_at":"2026-12-18T14:02:11Z","ended_at":"2026-12-18T14:02:25Z"},
           {"id":"build","name":"Build report","state":"SUCCESS","started_at":"2026-12-18T14:02:25Z","ended_at":"2026-12-18T14:03:40Z","message":"30 pages"}]}
JSON
log WARN build "Missing VAT number for 3 customers" 3
log ERROR build "Customer 1017 has no address" 1
echo "plain output on stdout"
echo "a warning on stderr" >&2
echo "invoice report $MONTH" > "$ADMINGUI_ARTIFACT_DIR/report-$MONTH.txt"
`

type fixture struct {
	mu  sync.Mutex // stands in for the Fyne thread
	t   *testing.T
	g   *gui
	w   fyne.Window
	db  *store.Store
	dir string // screenshots, if requested
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	home := t.TempDir()
	dirs, err := xdg.ResolveFrom(func(k string) string {
		if k == "HOME" {
			return home
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg := dirs.Config
	write(t, filepath.Join(cfg, "billing", "settings.cfg"), "display_name: Billing\ndescription: Invoicing and dunning.\n")
	write(t, filepath.Join(cfg, "billing", "tasks", "invoice-report", "task.yaml"), `name: Monthly invoice report
description: Builds the invoice report for a given month.
shell: /bin/bash
command: |`+indent(reportCommand)+`
stages:
  - {id: fetch, name: Fetch data}
  - {id: build, name: Build report}
parameters:
  - {name: MONTH, label: Month, type: string, required: true, pattern: '^\d{4}-\d{2}$', description: "YYYY-MM"}
  - {name: ENVIRONMENT, label: Environment, type: choice, choices: [test, production], default: test}
  - {name: API_TOKEN, label: API token, type: secret}
  - {name: DRY_RUN, label: Dry run, type: bool}
`)
	write(t, filepath.Join(cfg, "billing", "tasks", "slow", "task.yaml"), "name: Slow task\ncommand: echo started; sleep 30\nconcurrency: single\n")
	write(t, filepath.Join(cfg, "billing", "tasks", "broken", "task.yaml"), "name: no command\n")
	write(t, filepath.Join(cfg, "infra", "settings.cfg"), "artifacts: relative/path\n")

	ws, err := workspace.Load(dirs, map[string]string{"HOME": home}, func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(dirs.DatabasePath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	a := test.NewTempApp(t)
	w := test.NewTempWindow(t, nil)
	g := newGUI(a, w, ws, db, Options{Version: "test"})
	g.starter = &runner.Starter{
		Supervisor: []string{os.Args[0], "supervise"},
		Environ:    append(os.Environ(), superviseEnv+"=1"),
		Grace:      500 * time.Millisecond,
	}
	w.SetContent(g.content)
	w.Resize(fyne.NewSize(1280, 800))
	f := &fixture{t: t, g: g, w: w, db: db, dir: os.Getenv("ADMINGUI_SCREENSHOTS")}
	g.do = f.ui
	return f
}

func indent(s string) string {
	return strings.ReplaceAll("\n"+strings.TrimPrefix(s, "\n"), "\n", "\n  ")
}

// ui runs fn on the Fyne thread.
func (f *fixture) ui(fn func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn()
}

// waitFor ticks the GUI until cond holds.
func (f *fixture) waitFor(what string, cond func() bool) {
	f.t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		ok := false
		f.ui(func() { f.g.tick(); ok = cond() })
		if ok {
			return
		}
		if time.Now().After(deadline) {
			f.t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (f *fixture) screenshot(name string) {
	if f.dir == "" {
		return
	}
	file, err := os.Create(filepath.Join(f.dir, name+".png"))
	if err != nil {
		f.t.Fatal(err)
	}
	defer file.Close()
	if err := png.Encode(file, f.w.Canvas().Capture()); err != nil {
		f.t.Fatal(err)
	}
}

// killRun makes sure no task process outlives the test.
func (f *fixture) killRun(dir string) {
	f.t.Cleanup(func() {
		if m, err := runner.ReadMeta(dir); err == nil && m.TaskPGID > 0 {
			_ = syscall.Kill(-m.TaskPGID, syscall.SIGKILL)
		}
		_, _ = runner.Wait(dir, 20*time.Millisecond)
	})
}

func TestTree(t *testing.T) {
	f := newFixture(t)
	g := f.g
	if got := strings.Join(g.treeChildren(""), ","); got != "p:billing,p:infra" {
		t.Errorf("projects = %s", got)
	}
	if got := strings.Join(g.treeChildren("p:billing"), ","); got != "t:billing/invoice-report,t:billing/slow,x:billing/broken" {
		t.Errorf("billing tasks = %s", got)
	}
	f.screenshot("01-welcome")

	g.query = "invoice"
	if got := strings.Join(g.treeChildren(""), ","); got != "p:billing" {
		t.Errorf("search projects = %s", got)
	}
	if got := strings.Join(g.treeChildren("p:billing"), ","); got != "t:billing/invoice-report" {
		t.Errorf("search tasks = %s", got)
	}
	g.query = "billing" // a matching project shows all its tasks
	if n := len(g.treeChildren("p:billing")); n != 3 {
		t.Errorf("project match shows %d tasks", n)
	}
	g.query = ""

	f.ui(func() { g.tree.Select("p:infra") })
	if g.page != nil {
		t.Error("a broken project opened a task page")
	}
	f.screenshot("02-broken-project")
	f.ui(func() { g.tree.Select("x:billing/broken") })
	f.ui(func() { g.tree.Select("p:billing") })
	f.screenshot("03-project")
}

func TestRunLifecycle(t *testing.T) {
	f := newFixture(t)
	g := f.g
	f.ui(func() { g.tree.Select("t:billing/invoice-report") })
	pg := g.page
	if pg == nil || pg.run != nil || pg.runLabel.Text != "No runs yet." {
		t.Fatalf("task page: %+v", pg)
	}
	if v := pg.form.Values(); v["ENVIRONMENT"] != "test" || v["DRY_RUN"] != "false" || v["MONTH"] != "" {
		t.Errorf("defaults = %v", v)
	}
	if n := len(pg.status.stages); n != 2 || pg.status.stages[0].State != status.Pending {
		t.Errorf("declared stages = %+v", pg.status.stages)
	}
	f.screenshot("04-task")

	// Invalid input is refused before anything starts.
	f.ui(func() { pg.form.SetValues(map[string]string{"MONTH": "November"}); pg.startRun() })
	if f.w.Canvas().Overlays().Top() == nil {
		t.Fatal("no error dialog for an invalid month")
	}
	f.screenshot("05-invalid")
	f.ui(func() { f.w.Canvas().Overlays().Top().Hide() })
	if pg.run != nil {
		t.Fatal("a run started with invalid input")
	}

	f.ui(func() {
		pg.form.SetValues(map[string]string{"MONTH": "2026-11", "API_TOKEN": "s3cret", "DRY_RUN": "true"})
		pg.startRun()
	})
	f.waitFor("the run to start", func() bool { return pg.run != nil })
	f.killRun(pg.run.dir)
	f.waitFor("the run to end", func() bool { return pg.run.ended && pg.run.flushed })

	m := pg.run.meta
	if m.State != runner.StateSuccess || m.Parameters["API_TOKEN"] != runner.RedactedValue || m.Parameters["DRY_RUN"] != "true" {
		t.Errorf("meta = %+v", m)
	}
	if !strings.Contains(pg.runLabel.Text, "SUCCESS") || !strings.Contains(pg.runLabel.Text, "exit 0") || pg.stopBtn.Visible() {
		t.Errorf("run line = %q, stop visible %v", pg.runLabel.Text, pg.stopBtn.Visible())
	}

	// Logging: structured records, console output, stages and filters.
	lv := pg.logs
	var bodies []string
	for _, i := range lv.shown {
		bodies = append(bodies, lv.all[i].Body)
	}
	joined := strings.Join(bodies, "|")
	for _, want := range []string{"Fetched 1243 invoices", "Customer 1017 has no address", "plain output on stdout", "a warning on stderr"} {
		if !strings.Contains(joined, want) {
			t.Errorf("log lacks %q: %s", want, joined)
		}
	}
	if strings.Join(lv.stages, ",") != "fetch,build" {
		t.Errorf("stages = %v", lv.stages)
	}
	f.screenshot("06-logging")
	f.ui(func() { lv.list.Select(len(lv.shown) - 1) })
	f.ui(func() {
		for i, idx := range lv.shown {
			if lv.all[idx].Severity.Class() == runlog.SeverityError {
				lv.list.Select(i)
			}
		}
	})
	if !strings.Contains(lv.detail.Text, "customer.count = 1") || !strings.Contains(lv.detail.Text, "trace: ") {
		t.Errorf("detail = %q", lv.detail.Text)
	}
	f.screenshot("07-logging-detail")

	f.ui(func() { lv.sevSelect.SetSelected("Warnings and up") })
	if len(lv.shown) != 3 { // WARN, ERROR and the stderr line
		t.Errorf("warnings and up: %d lines", len(lv.shown))
	}
	f.ui(func() { lv.sevSelect.SetSelected("All levels"); lv.stageSelect.SetSelected("fetch") })
	if len(lv.shown) != 3 {
		t.Errorf("stage fetch: %d lines", len(lv.shown))
	}
	f.ui(func() {
		lv.stageSelect.SetSelected(allStages)
		lv.console.SetChecked(false)
		lv.filter.SetText("INVOICES")
	})
	if len(lv.shown) != 3 {
		t.Errorf("text filter: %d lines", len(lv.shown))
	}
	f.ui(func() { lv.filter.SetText("output") })
	if len(lv.shown) != 0 {
		t.Errorf("console lines shown with console output off: %d", len(lv.shown))
	}
	f.ui(func() { lv.console.SetChecked(true) })
	if len(lv.shown) != 1 {
		t.Errorf("console line hidden with console output on: %d", len(lv.shown))
	}
	f.ui(func() { lv.filter.SetText("") })

	// Status.
	st := pg.status
	if len(st.stages) != 2 || st.stages[1].State != status.Success || st.message.Text != "Report for 2026-11 ready" {
		t.Errorf("status = %+v / %q", st.stages, st.message.Text)
	}
	f.ui(func() { pg.tabs.SelectIndex(1) })
	f.screenshot("08-status")

	// Artifacts.
	f.ui(func() { pg.tabs.SelectIndex(3) })
	if len(pg.artifacts.files) != 1 || pg.artifacts.files[0].rel != "report-2026-11.txt" {
		t.Errorf("artifacts = %+v", pg.artifacts.files)
	}
	f.screenshot("09-artifacts")

	// History, the tree icon and the status bar.
	f.ui(func() { pg.tabs.SelectIndex(2) })
	if len(pg.history.runs) != 1 || pg.history.selected != 0 {
		t.Errorf("history = %d runs, selected %d", len(pg.history.runs), pg.history.selected)
	}
	if r := g.latest["billing"]["invoice-report"]; r.State != runner.StateSuccess {
		t.Errorf("latest = %+v", r)
	}
	if !strings.Contains(g.statusBar.Text, "last: invoice-report SUCCESS") {
		t.Errorf("status bar = %q", g.statusBar.Text)
	}
	f.screenshot("10-history")

	// Re-using parameters: secrets are not copied.
	f.ui(func() { pg.form.Reset(); pg.history.useParams.OnTapped() })
	if v := pg.form.Values(); v["MONTH"] != "2026-11" || v["API_TOKEN"] != "" || v["DRY_RUN"] != "true" {
		t.Errorf("re-used parameters = %v", v)
	}
	f.ui(func() {
		if o := f.w.Canvas().Overlays().Top(); o != nil {
			o.Hide()
		}
	})

	// A second run: the panel follows it, and the first can be pinned from History.
	f.ui(func() { pg.form.SetValues(map[string]string{"MONTH": "2026-12"}); pg.startRun() })
	first := pg.run.id
	f.waitFor("the second run", func() bool { return pg.run.id != first })
	f.killRun(pg.run.dir)
	f.waitFor("the second run to end", func() bool { return pg.run.ended })
	f.ui(func() { pg.history.list.Select(1) })
	if pg.run.id != first || !pg.pinned || !pg.latestBtn.Visible() {
		t.Errorf("pinning: run %s pinned %v", pg.run.id, pg.pinned)
	}
	f.ui(func() { pg.latestBtn.OnTapped() })
	if pg.run.id == first || pg.pinned {
		t.Error("Show latest run did not unpin")
	}
}

func TestActiveRuns(t *testing.T) {
	f := newFixture(t)
	g := f.g
	f.ui(func() { g.tree.Select("t:billing/slow") })
	pg := g.page
	f.ui(pg.startRun)
	f.waitFor("the slow run to start", func() bool { return pg.run != nil && pg.run.meta.State == runner.StateRunning })
	f.killRun(pg.run.dir)
	if !pg.stopBtn.Visible() || !strings.Contains(g.statusBar.Text, "1 run active") {
		t.Errorf("stop visible %v, status bar %q", pg.stopBtn.Visible(), g.statusBar.Text)
	}
	f.screenshot("11-running")

	// concurrency: single.
	f.ui(pg.startRun)
	f.waitFor("the refusal", func() bool { return f.w.Canvas().Overlays().Top() != nil })
	f.ui(func() { f.w.Canvas().Overlays().Top().Hide() })

	// Closing asks, and offers to leave the run running.
	f.ui(g.confirmClose)
	if f.w.Canvas().Overlays().Top() == nil {
		t.Fatal("closing with an active run did not ask")
	}
	f.screenshot("12-close")
	f.ui(func() { f.w.Canvas().Overlays().Top().Hide() })

	// Stop, then a run started elsewhere (as by the CLI) while another task is shown.
	if err := runner.Cancel(pg.run.dir); err != nil {
		t.Fatal(err)
	}
	f.waitFor("the cancellation", func() bool { return pg.run.ended })
	if pg.run.meta.State != runner.StateCancelled {
		t.Errorf("state = %s", pg.run.meta.State)
	}

	f.ui(func() { g.tree.Select("t:billing/invoice-report") })
	proj, _ := g.ws.Project("billing")
	tk, _ := proj.Task("slow")
	r, err := g.starter.Start(runner.Request{Project: proj.Project, Task: tk})
	if err != nil {
		t.Fatal(err)
	}
	f.killRun(r.Dir)
	m, _ := runner.Inspect(r.Dir)
	if err := f.db.Put(m, r.Dir); err != nil {
		t.Fatal(err)
	}
	f.waitFor("the tree to show the outside run", func() bool {
		return g.latest["billing"]["slow"].RunID == r.ID.String() && strings.Contains(g.statusBar.Text, "1 run active")
	})
	if err := runner.Cancel(r.Dir); err != nil {
		t.Fatal(err)
	}
	f.waitFor("the outside run to end", func() bool { return g.latest["billing"]["slow"].State == runner.StateCancelled })
	if strings.Contains(g.statusBar.Text, "active ·") && !strings.Contains(g.statusBar.Text, "no active runs") {
		t.Errorf("status bar = %q", g.statusBar.Text)
	}

	// Going back to the task follows its newest run.
	f.ui(func() { g.tree.Select("t:billing/slow") })
	if g.page.run == nil || g.page.run.id != r.ID.String() {
		t.Error("the task page did not open the newest run")
	}
}

func TestLogViewRingBuffer(t *testing.T) {
	test.NewTempApp(t)
	v := newLogView(100)
	for i := range 250 {
		v.Append([]runlog.Record{{Body: fmt.Sprint(i), Severity: runlog.SeverityInfo, Time: time.Unix(int64(i), 0)}})
	}
	if len(v.all) > 100 || v.all[len(v.all)-1].Body != "249" || v.dropped == 0 || !v.droppedLabel.Visible() {
		t.Errorf("kept %d, dropped %d", len(v.all), v.dropped)
	}
	if len(v.shown) != len(v.all) {
		t.Errorf("shown %d of %d", len(v.shown), len(v.all))
	}
}

func TestFormat(t *testing.T) {
	for d, want := range map[time.Duration]string{
		120 * time.Millisecond: "120ms", 12 * time.Second: "12s",
		185 * time.Second: "3m05s", 62 * time.Minute: "1h02m",
	} {
		if got := formatDuration(d); got != want {
			t.Errorf("formatDuration(%v) = %q", d, got)
		}
	}
	now := time.Now()
	if got := formatAgo(now.Add(-3*time.Hour), now); got != "3h ago" {
		t.Errorf("formatAgo = %q", got)
	}
	if formatSize(2048) != "2.0 KiB" {
		t.Error(formatSize(2048))
	}
}
