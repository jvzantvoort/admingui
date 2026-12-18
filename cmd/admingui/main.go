// Command admingui is the DevOps task workbench. Without arguments it opens the GUI;
// the subcommands are described in docs/DESIGN.md section 12.1.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/jvzantvoort/admingui/assets"
	"github.com/jvzantvoort/admingui/internal/ui"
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
		{"run", "<project> <task> [-p KEY=VAL]...", "start a task run in the background", notImplemented},
		{"supervise", "--run-dir <dir>", "supervise one run (started by admingui itself)", notImplemented},
		{"reindex", "", "rebuild the run index from the run directories", notImplemented},
		{"validate", "<project> [task]", "validate project and task definitions", notImplemented},
		{"schema", "[name]", "list the shipped JSON Schemas, or print one", schemaCmd},
		{"init-task", "<project> <task>", "scaffold a new task directory", notImplemented},
		{"version", "", "print the version", func([]string) error { fmt.Println(version); return nil }},
	}
}

func main() {
	if err := run(os.Args[1:]); err != nil {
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
