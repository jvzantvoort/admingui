// Command admingui is the DevOps task workbench. Without arguments it opens the GUI;
// the subcommands are described in docs/DESIGN.md section 12.1.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jvzantvoort/admingui/assets"
	"github.com/jvzantvoort/admingui/internal/bashenv"
	"github.com/jvzantvoort/admingui/internal/config"
	"github.com/jvzantvoort/admingui/internal/params"
	"github.com/jvzantvoort/admingui/internal/project"
	"github.com/jvzantvoort/admingui/internal/runlog"
	"github.com/jvzantvoort/admingui/internal/runner"
	"github.com/jvzantvoort/admingui/internal/secrets"
	"github.com/jvzantvoort/admingui/internal/status"
	"github.com/jvzantvoort/admingui/internal/store"
	"github.com/jvzantvoort/admingui/internal/task"
	"github.com/jvzantvoort/admingui/internal/ui"
	"github.com/jvzantvoort/admingui/internal/xdg"
)

// version is set at build time: -ldflags "-X main.version=…".
var version = "dev"

type command struct {
	name, args, help string
	run              func(args []string) error
}

func commands() []command {
	return []command{
		{"gui", "", "open the GUI (default)", func([]string) error { return ui.Run(ui.Options{Version: version}) }},
		{"run", "[--wait] [-p KEY=VAL]... <project> <task>", "start a task run in the background", runCmd},
		{"cancel", "<run dir>", "stop a running task", cancelCmd},
		{"logs", "[-f] [--attrs] <run dir>", "show a run's log", logsCmd},
		{"supervise", "--run-dir <dir>", "supervise one run (started by admingui itself)", superviseCmd},
		{"history", "[-n N] <project> <task>", "list a task's runs", historyCmd},
		{"reindex", "", "rebuild the run index from the run directories", reindexCmd},
		{"prune", "[--keep N] [--dry-run] [project [task]]", "delete old run directories (not artifacts)", pruneCmd},
		{"validate", "[project [task]]", "check projects (all by default) and show what they resolve to", validateCmd},
		{"schema", "[name]", "list the shipped JSON Schemas, or print one", schemaCmd},
		{"init-task", "[--name NAME] <project> <task>", "create a task from the template", initTaskCmd},
		{"init-example", "[name]", "install an example project (default: hello)", initExampleCmd},
		{"lib", "", "print the bash helper library (for trying tasks by hand)", libCmd},
		{"contract", "", "print the task contract (TASK_CONTRACT.md)", contractCmd},
		{"version", "", "print the version", func([]string) error { fmt.Println(version); return nil }},
	}
}

// exitStatus ends the program with a given status and no message.
type exitStatus int

func (e exitStatus) Error() string { return fmt.Sprintf("exit status %d", int(e)) }

func main() {
	if err := run(os.Args[1:]); err != nil {
		var status exitStatus
		if errors.As(err, &status) {
			os.Exit(int(status))
		}
		fmt.Fprintln(os.Stderr, "admingui:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	name := "gui"
	if len(args) > 0 {
		name, args = args[0], args[1:]
	}
	switch name {
	case "-h", "-help", "--help", "help":
		usage(os.Stdout)
		return nil
	}
	for _, c := range commands() {
		if c.name == name {
			if err := c.run(args); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			return nil
		}
	}
	usage(os.Stderr)
	return fmt.Errorf("unknown command %q", name)
}

func usage(w io.Writer) {
	fmt.Fprintln(w, "usage: admingui [command] [arguments]")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "commands:")
	for _, c := range commands() {
		fmt.Fprintf(w, "  %-12s %-42s %s\n", c.name, c.args, c.help)
	}
}

func schemaCmd(args []string) error {
	fs := flag.NewFlagSet("schema", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}
	switch fs.NArg() {
	case 0:
		fmt.Println(strings.Join(assets.SchemaNames(), "\n"))
		return nil
	case 1:
		b, err := assets.Schema(fs.Arg(0))
		if err != nil {
			return fmt.Errorf("unknown schema %q (try: %s)", fs.Arg(0), strings.Join(assets.SchemaNames(), ", "))
		}
		_, err = os.Stdout.Write(b)
		return err
	default:
		return errors.New("expected at most one schema name")
	}
}

func validateCmd(args []string) error {
	fs := flag.NewFlagSet("validate", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 2 {
		return errors.New("usage: admingui validate [project [task]]")
	}
	dirs, err := xdg.Resolve()
	if err != nil {
		return err
	}
	cfg, err := config.Load(dirs, os.Getenv)
	if err != nil {
		return err
	}
	for _, w := range cfg.Warnings {
		fmt.Println("warning:", w)
	}
	refs := cfg.Projects
	if fs.NArg() >= 1 {
		refs = nil
		for _, r := range cfg.Projects {
			if r.Name == fs.Arg(0) {
				refs = append(refs, r)
			}
		}
		if refs == nil {
			return fmt.Errorf("unknown project %q (looked in %s and %s)", fs.Arg(0), dirs.Config, dirs.GlobalConfigPath())
		}
	}
	if len(refs) == 0 {
		fmt.Printf("no projects found (looked in %s and %s)\n", dirs.Config, dirs.GlobalConfigPath())
		return nil
	}

	environ := bashenv.EnvironMap(os.Environ())
	if fs.NArg() == 2 {
		p, err := project.Load(refs[0], dirs, environ)
		if err != nil {
			return err
		}
		t, err := task.Load(p, fs.Arg(1))
		if err != nil {
			return err
		}
		printTask(t)
		return checkStatusSchema(p, t)
	}
	failed := 0
	for i, ref := range refs {
		if i > 0 {
			fmt.Println()
		}
		if !printProject(ref, dirs, environ) {
			failed++
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d projects have errors", failed, len(refs))
	}
	return nil
}

// printProject loads one project and prints what it resolves to. It reports success.
func printProject(ref config.ProjectRef, dirs xdg.Dirs, environ map[string]string) bool {
	row := func(k, v string) { fmt.Printf("  %-18s %s\n", k, v) }
	envFile := ref.EnvironmentFile
	if envFile == "" {
		envFile = "(none)"
	}
	p, err := project.Load(ref, dirs, environ)
	if err != nil {
		fmt.Printf("%s: ERROR\n", ref.Name)
		row("environment_file", envFile)
		row("configuration", ref.ConfigurationFile)
		row("error", err.Error())
		return false
	}
	fmt.Printf("%s: ok", p.Name)
	if p.DisplayName != p.Name {
		fmt.Printf(" (%s)", p.DisplayName)
	}
	fmt.Println()
	row("source", ref.Source)
	row("environment_file", envFile)
	row("configuration", p.ConfigurationFile)
	for _, e := range p.DirEnv() {
		row(e.Name, e.Value)
	}
	for _, e := range p.Env {
		row("env", e.Name+"="+e.Value)
	}
	for _, w := range p.Warnings {
		row("warning", w)
	}
	tasks, errs := task.LoadAll(p)
	for _, t := range tasks {
		row("task", fmt.Sprintf("%-20s ok  %s", t.ID, t.Name))
		for _, w := range t.Warnings {
			row("warning", w)
		}
	}
	for _, err := range errs {
		row("task error", err.Error())
	}
	if len(tasks) == 0 && len(errs) == 0 {
		row("tasks", "(none in "+p.TasksDir()+")")
	}
	return len(errs) == 0
}

func printTask(t *task.Task) {
	row := func(k, v string) { fmt.Printf("  %-14s %s\n", k, v) }
	fmt.Printf("%s: ok (%s)\n", t.ID, t.Name)
	if t.Description != "" {
		row("description", t.Description)
	}
	row("command", t.Shell+" -c "+strconv.Quote(t.Command))
	row("workdir", t.Workdir)
	timeout := "none"
	if t.Timeout > 0 {
		timeout = t.Timeout.String()
	}
	row("timeout", timeout)
	row("concurrency", t.Concurrency)
	for _, e := range t.Env {
		row("env", e.Name+"="+e.Value)
	}
	for i, s := range t.Stages {
		row("stage", fmt.Sprintf("%d. %s (%s)", i+1, s.Name, s.ID))
	}
	for _, d := range t.Parameters {
		desc := d.Type
		if d.Required {
			desc += ", required"
		}
		if d.HasDefault {
			def := d.Default
			if params.IsSensitive(d) {
				def = "(hidden)"
			}
			desc += ", default " + strconv.Quote(def)
		}
		if len(d.Choices) > 0 {
			desc += ", one of " + strings.Join(d.Choices, "|")
		}
		if d.Pattern != "" {
			desc += ", matching " + d.Pattern
		}
		row("parameter", fmt.Sprintf("%s (%s)", d.Name, desc))
	}
	if t.StatusSchema != "" {
		row("status schema", t.StatusSchema)
	}
	for _, w := range t.Warnings {
		row("warning", w)
	}
}

// workspace is the resolved configuration of this user.
type workspace struct {
	dirs xdg.Dirs
	cfg  *config.Config
}

func loadWorkspace() (*workspace, error) {
	dirs, err := xdg.Resolve()
	if err != nil {
		return nil, err
	}
	cfg, err := config.Load(dirs, os.Getenv)
	if err != nil {
		return nil, err
	}
	return &workspace{dirs: dirs, cfg: cfg}, nil
}

// project loads one project by name.
func (w *workspace) project(name string) (*project.Project, error) {
	for _, ref := range w.cfg.Projects {
		if ref.Name == name {
			return project.Load(ref, w.dirs, bashenv.EnvironMap(os.Environ()))
		}
	}
	return nil, fmt.Errorf("unknown project %q", name)
}

// projects loads all projects, reporting the ones that fail on stderr.
func (w *workspace) projects() []*project.Project {
	var out []*project.Project
	environ := bashenv.EnvironMap(os.Environ())
	for _, ref := range w.cfg.Projects {
		p, err := project.Load(ref, w.dirs, environ)
		if err != nil {
			fmt.Fprintln(os.Stderr, "admingui: skipping:", err)
			continue
		}
		out = append(out, p)
	}
	return out
}

func (w *workspace) store() (*store.Store, error) { return store.Open(w.dirs.DatabasePath()) }

// loadProject finds and loads one project by name.
func loadProject(name string) (*project.Project, error) {
	w, err := loadWorkspace()
	if err != nil {
		return nil, err
	}
	return w.project(name)
}

// paramFlags collects repeated -p KEY=VALUE flags.
type paramFlags map[string]string

func (p paramFlags) String() string { return "" }
func (p paramFlags) Set(s string) error {
	k, v, ok := strings.Cut(s, "=")
	if !ok || k == "" {
		return fmt.Errorf("want KEY=VALUE, got %q", s)
	}
	p[k] = v
	return nil
}

func runCmd(args []string) error {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	values := paramFlags{}
	fs.Var(values, "p", "parameter `KEY=VALUE` (repeatable)")
	wait := fs.Bool("wait", false, "follow the output and exit with the task's exit status")
	// Allow flags before and after the positional arguments.
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return err
		}
		if fs.NArg() == 0 {
			break
		}
		pos = append(pos, fs.Arg(0))
		args = fs.Args()[1:]
	}
	if len(pos) != 2 {
		return errors.New("usage: admingui run [--wait] [-p KEY=VALUE]... <project> <task>")
	}
	w, err := loadWorkspace()
	if err != nil {
		return err
	}
	p, err := w.project(pos[0])
	if err != nil {
		return err
	}
	t, err := task.Load(p, pos[1])
	if err != nil {
		return err
	}
	db, err := w.store()
	if err != nil {
		return err
	}
	defer db.Close()
	r, err := (&runner.Starter{Secrets: secrets.New()}).Start(runner.Request{Project: p, Task: t, Params: values})
	if err != nil {
		return err
	}
	index := func() {
		if m, err := runner.Inspect(r.Dir); err == nil {
			if err := db.Put(m, r.Dir); err != nil {
				fmt.Fprintln(os.Stderr, "admingui: updating the run index:", err)
			}
		}
	}
	index()
	fmt.Fprintf(os.Stderr, "run %s started\n  run dir: %s\n", r.ID, r.Dir)
	if !*wait {
		return nil
	}
	m, err := follow(r.Dir, logOptions(false))
	if err != nil {
		return err
	}
	index()
	fmt.Fprintf(os.Stderr, "run %s: %s after %s", r.ID, m.State, m.Duration(time.Now()).Round(time.Millisecond))
	if m.Error != "" {
		fmt.Fprintf(os.Stderr, " (%s)", m.Error)
	}
	fmt.Fprintln(os.Stderr)
	switch {
	case m.State == runner.StateSuccess:
		return nil
	case m.State == runner.StateCancelled:
		return exitStatus(130)
	case m.ExitCode != nil && *m.ExitCode != 0:
		return exitStatus(*m.ExitCode)
	default:
		return exitStatus(1)
	}
}

// logOptions returns how to format records for this terminal.
func logOptions(attrs bool) runlog.FormatOptions {
	fi, err := os.Stdout.Stat()
	tty := err == nil && fi.Mode()&os.ModeCharDevice != 0
	return runlog.FormatOptions{Color: tty && os.Getenv("NO_COLOR") == "", Attributes: attrs}
}

func printRecords(recs []runlog.Record, o runlog.FormatOptions) {
	for _, r := range recs {
		fmt.Println(runlog.Format(r, o))
	}
}

// traceIDOf returns the trace ID of a run directory's run, or "".
func traceIDOf(runDir string) string {
	id, err := runner.ParseRunID(filepath.Base(filepath.Clean(runDir)))
	if err != nil {
		return ""
	}
	return id.TraceID()
}

// follow prints a run's records as they arrive until the run ends.
func follow(runDir string, o runlog.FormatOptions) (*runner.Meta, error) {
	f := runlog.NewFollower(runDir, traceIDOf(runDir))
	for {
		m, err := runner.Inspect(runDir) // before Poll, so the final Poll sees everything
		if err != nil {
			return nil, err
		}
		recs, err := f.Poll()
		if err != nil {
			return nil, err
		}
		printRecords(recs, o)
		if m.State.Done() {
			printRecords(f.Flush(), o)
			return m, nil
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func logsCmd(args []string) error {
	fs := flag.NewFlagSet("logs", flag.ContinueOnError)
	follows := fs.Bool("f", false, "follow the log until the run ends")
	attrs := fs.Bool("attrs", false, "show attributes")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: admingui logs [-f] [--attrs] <run dir>")
	}
	dir := fs.Arg(0)
	o := logOptions(*attrs)
	if *follows {
		_, err := follow(dir, o)
		return err
	}
	if _, err := os.Stat(filepath.Join(dir, runner.MetaFile)); err != nil {
		return fmt.Errorf("%s is not a run directory: %w", dir, err)
	}
	recs, err := runlog.ReadAll(dir, traceIDOf(dir))
	if err != nil {
		return err
	}
	printRecords(recs, o)
	return nil
}

func cancelCmd(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: admingui cancel <run dir>")
	}
	return runner.Cancel(args[0])
}

func superviseCmd(args []string) error {
	fs := flag.NewFlagSet("supervise", flag.ContinueOnError)
	dir := fs.String("run-dir", "", "run directory prepared by admingui run")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *dir == "" {
		return errors.New("--run-dir is required")
	}
	return runner.Supervise(*dir)
}

// checkStatusSchema compiles the task's status.schema and checks the status.json of
// the task's latest run that has one.
func checkStatusSchema(p *project.Project, t *task.Task) error {
	row := func(k, v string) { fmt.Printf("  %-14s %s\n", k, v) }
	if t.StatusSchema != "" {
		if _, err := status.CompileSchema(t.StatusSchema); err != nil {
			return err
		}
		row("status schema", "compiles")
	}
	runs, err := runner.ListRuns(filepath.Join(p.CacheDir, t.ID))
	if err != nil {
		return err
	}
	for _, m := range runs {
		path := filepath.Join(p.RunDir(t.ID, m.RunID), runner.StatusFile)
		b, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		if err := status.ValidateAgainstSchema(b, t.StatusSchema); err != nil {
			return fmt.Errorf("latest status file %s: %w", path, err)
		}
		row("latest status", "valid ("+path+")")
		return nil
	}
	return nil
}

func historyCmd(args []string) error {
	fs := flag.NewFlagSet("history", flag.ContinueOnError)
	limit := fs.Int("n", 20, "number of runs to show (0: all)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 2 {
		return errors.New("usage: admingui history [-n N] <project> <task>")
	}
	w, err := loadWorkspace()
	if err != nil {
		return err
	}
	p, err := w.project(fs.Arg(0))
	if err != nil {
		return err
	}
	db, err := w.store()
	if err != nil {
		return err
	}
	defer db.Close()
	if err := db.SyncTask(p, fs.Arg(1)); err != nil {
		return err
	}
	runs, err := db.Runs(p.Name, fs.Arg(1), *limit)
	if err != nil {
		return err
	}
	if len(runs) == 0 {
		fmt.Println("no runs")
		return nil
	}
	fmt.Printf("%-36s  %-19s  %-9s  %4s  %10s  %s\n", "RUN", "STARTED", "STATE", "EXIT", "DURATION", "PARAMETERS")
	for _, r := range runs {
		exit := "-"
		if r.ExitCode != nil {
			exit = strconv.Itoa(*r.ExitCode)
		}
		dur := "-"
		switch {
		case r.EndedAt != nil:
			dur = r.Duration.Round(time.Millisecond).String()
		case r.StartedAt != nil:
			dur = time.Since(*r.StartedAt).Round(time.Second).String() + "…"
		}
		var ps []string
		for k, v := range r.Parameters {
			ps = append(ps, k+"="+v)
		}
		sort.Strings(ps)
		fmt.Printf("%-36s  %-19s  %-9s  %4s  %10s  %s\n", r.RunID, r.CreatedAt.Local().Format("2006-01-02 15:04:05"),
			r.State, exit, dur, strings.Join(ps, " "))
	}
	return nil
}

func reindexCmd(args []string) error {
	if len(args) != 0 {
		return errors.New("usage: admingui reindex")
	}
	w, err := loadWorkspace()
	if err != nil {
		return err
	}
	db, err := w.store()
	if err != nil {
		return err
	}
	defer db.Close()
	st, err := db.Reindex(w.projects())
	if err != nil {
		return err
	}
	fmt.Printf("indexed %d runs of %d tasks in %d projects (%s)\n", st.Runs, st.Tasks, st.Projects, w.dirs.DatabasePath())
	return nil
}

func pruneCmd(args []string) error {
	fs := flag.NewFlagSet("prune", flag.ContinueOnError)
	keep := fs.Int("keep", 0, "finished runs to keep per task (default: ui.history_keep)")
	dryRun := fs.Bool("dry-run", false, "only show what would be deleted")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 2 {
		return errors.New("usage: admingui prune [--keep N] [--dry-run] [project [task]]")
	}
	w, err := loadWorkspace()
	if err != nil {
		return err
	}
	if *keep == 0 {
		*keep = w.cfg.UI.HistoryKeep
	}
	db, err := w.store()
	if err != nil {
		return err
	}
	defer db.Close()
	var projects []*project.Project
	if fs.NArg() >= 1 {
		p, err := w.project(fs.Arg(0))
		if err != nil {
			return err
		}
		projects = []*project.Project{p}
	} else {
		projects = w.projects()
	}
	verb := "deleted"
	if *dryRun {
		verb = "would delete"
	}
	total := 0
	for _, p := range projects {
		var tasks []string
		if fs.NArg() == 2 {
			tasks = []string{fs.Arg(1)}
		} else {
			entries, _ := os.ReadDir(p.CacheDir)
			for _, e := range entries {
				if e.IsDir() {
					tasks = append(tasks, e.Name())
				}
			}
		}
		for _, t := range tasks {
			pruned, err := db.Prune(p, t, *keep, *dryRun)
			if err != nil {
				return err
			}
			for _, id := range pruned {
				fmt.Printf("%s %s\n", verb, p.RunDir(t, id))
			}
			total += len(pruned)
		}
	}
	fmt.Printf("%s %d run directories, keeping %d finished runs per task\n", verb, total, *keep)
	return nil
}
