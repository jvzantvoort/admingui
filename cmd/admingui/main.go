// Command admingui is the DevOps task workbench. Without arguments it opens the GUI;
// the subcommands are described in docs/DESIGN.md section 12.1.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jvzantvoort/admingui/assets"
	"github.com/jvzantvoort/admingui/internal/bashenv"
	"github.com/jvzantvoort/admingui/internal/config"
	"github.com/jvzantvoort/admingui/internal/params"
	"github.com/jvzantvoort/admingui/internal/project"
	"github.com/jvzantvoort/admingui/internal/runner"
	"github.com/jvzantvoort/admingui/internal/task"
	"github.com/jvzantvoort/admingui/internal/ui"
	"github.com/jvzantvoort/admingui/internal/xdg"
)

// version is set at build time: -ldflags "-X main.version=…".
var version = "dev"

var errNotImplemented = errors.New("not implemented yet")

type command struct {
	name, args, help string
	run              func(args []string) error
}

func commands() []command {
	return []command{
		{"gui", "", "open the GUI (default)", func([]string) error { return ui.Run(ui.Options{Version: version}) }},
		{"run", "[--wait] [-p KEY=VAL]... <project> <task>", "start a task run in the background", runCmd},
		{"cancel", "<run dir>", "stop a running task", cancelCmd},
		{"supervise", "--run-dir <dir>", "supervise one run (started by admingui itself)", superviseCmd},
		{"reindex", "", "rebuild the run index from the run directories", notImplemented},
		{"validate", "[project [task]]", "check projects (all by default) and show what they resolve to", validateCmd},
		{"schema", "[name]", "list the shipped JSON Schemas, or print one", schemaCmd},
		{"init-task", "<project> <task>", "scaffold a new task directory", notImplemented},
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
		fmt.Fprintf(w, "  %-10s %-36s %s\n", c.name, c.args, c.help)
	}
}

func notImplemented([]string) error { return errNotImplemented }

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
		return nil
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

// loadProject finds and loads one project by name.
func loadProject(name string) (*project.Project, error) {
	dirs, err := xdg.Resolve()
	if err != nil {
		return nil, err
	}
	cfg, err := config.Load(dirs, os.Getenv)
	if err != nil {
		return nil, err
	}
	for _, ref := range cfg.Projects {
		if ref.Name == name {
			return project.Load(ref, dirs, bashenv.EnvironMap(os.Environ()))
		}
	}
	return nil, fmt.Errorf("unknown project %q", name)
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
	p, err := loadProject(pos[0])
	if err != nil {
		return err
	}
	t, err := task.Load(p, pos[1])
	if err != nil {
		return err
	}
	r, err := (&runner.Starter{}).Start(runner.Request{Project: p, Task: t, Params: values})
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "run %s started\n  run dir: %s\n", r.ID, r.Dir)
	if !*wait {
		return nil
	}
	m, err := follow(r.Dir)
	if err != nil {
		return err
	}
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

// follow prints console.jsonl as it grows until the run ends. Lines from stderr and
// admingui go to stderr.
func follow(runDir string) (*runner.Meta, error) {
	var offset int64
	var partial []byte
	printNew := func() {
		f, err := os.Open(runDir + "/" + runner.ConsoleFile)
		if err != nil {
			return
		}
		defer f.Close()
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			return
		}
		b, _ := io.ReadAll(f)
		offset += int64(len(b))
		partial = append(partial, b...)
		for {
			i := bytes.IndexByte(partial, '\n')
			if i < 0 {
				return
			}
			var rec struct{ Stream, Body string }
			if json.Unmarshal(partial[:i], &rec) == nil {
				switch rec.Stream {
				case "stdout":
					fmt.Println(rec.Body)
				case "admingui":
					fmt.Fprintln(os.Stderr, "admingui:", rec.Body)
				default:
					fmt.Fprintln(os.Stderr, rec.Body)
				}
			}
			partial = partial[i+1:]
		}
	}
	for {
		m, err := runner.Inspect(runDir)
		printNew()
		if err != nil || m.State.Done() {
			return m, err
		}
		time.Sleep(100 * time.Millisecond)
	}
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
