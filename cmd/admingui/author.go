package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/jvzantvoort/admingui/assets"
	"github.com/jvzantvoort/admingui/internal/task"
)

// Commands for task authors.

func initTaskCmd(args []string) error {
	fs := flag.NewFlagSet("init-task", flag.ContinueOnError)
	name := fs.String("name", "", "the task's display name (default: from the task ID)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 2 {
		return errors.New("usage: admingui init-task [--name NAME] <project> <task>")
	}
	id := fs.Arg(1)
	if !task.ValidID(id) {
		return fmt.Errorf("invalid task ID %q: use lower-case letters, digits, '.', '_' and '-', starting with a letter or digit", id)
	}
	p, err := loadProject(fs.Arg(0))
	if err != nil {
		return err
	}
	if *name == "" {
		*name = displayName(id)
	}
	dir := p.TaskDir(id)
	if err := assets.WriteTaskTemplate(dir, assets.TaskData{Project: p.Name, ID: id, Name: *name}); err != nil {
		return err
	}
	if _, err := task.Load(p, id); err != nil {
		return fmt.Errorf("the new task does not load (a bug in the template): %w", err)
	}
	fmt.Printf("created %s\n", dir)
	fmt.Printf("  edit task.yaml and run.sh, then: admingui run --wait %s %s\n", p.Name, id)
	fmt.Println("  the task contract: admingui contract")
	return nil
}

// displayName turns a task ID into a name: "invoice-report" becomes "Invoice report".
func displayName(id string) string {
	s := strings.NewReplacer("-", " ", "_", " ", ".", " ").Replace(id)
	return strings.ToUpper(s[:1]) + s[1:]
}

func initExampleCmd(args []string) error {
	fs := flag.NewFlagSet("init-example", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 1 {
		return fmt.Errorf("usage: admingui init-example [name]  (examples: %s)", strings.Join(assets.ExampleNames(), ", "))
	}
	name := "hello"
	if fs.NArg() == 1 {
		name = fs.Arg(0)
	}
	w, err := loadWorkspace()
	if err != nil {
		return err
	}
	for _, ref := range w.cfg.Projects {
		if ref.Name == name {
			return fmt.Errorf("there is already a project %q (%s)", name, ref.ConfigurationFile)
		}
	}
	dir := filepath.Join(w.dirs.Config, name)
	if err := assets.WriteExample(name, dir); err != nil {
		return err
	}
	fmt.Printf("created the example project %q in %s\n", name, dir)
	if envs, _ := filepath.Glob(filepath.Join(dir, "*.env")); len(envs) > 0 {
		fmt.Printf("\nIt works as it is. To also use its environment file, add to %s:\n\n", w.dirs.GlobalConfigPath())
		fmt.Printf("projects:\n  - name: %s\n    environment_file: %s\n", name, envs[0])
	}
	return nil
}

func libCmd(args []string) error {
	if len(args) != 0 {
		return errors.New("usage: admingui lib  (prints the bash helper library)")
	}
	_, err := os.Stdout.Write(assets.Lib())
	return err
}

func contractCmd(args []string) error {
	if len(args) != 0 {
		return errors.New("usage: admingui contract")
	}
	_, err := os.Stdout.Write(assets.TaskContract())
	return err
}
