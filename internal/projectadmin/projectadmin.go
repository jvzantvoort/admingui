// Package projectadmin adds, changes and removes projects: it writes a project's
// settings.cfg and its entry in config.yaml. Files are edited in place, so comments and
// settings admingui does not know are kept. Nothing here deletes files: removing a
// project only makes admingui stop finding it.
package projectadmin

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/jvzantvoort/admingui/internal/bashenv"
	"github.com/jvzantvoort/admingui/internal/config"
	"github.com/jvzantvoort/admingui/internal/xdg"
	"github.com/jvzantvoort/admingui/internal/yamledit"
)

// RemovedSuffix is added to settings.cfg when a project is removed.
const RemovedSuffix = ".removed"

const settingsHeader = `Settings of project %s. Change them in admingui (Projects > Edit project)
or here; see Help > Projects. All settings are optional:

display_name: Billing             # the name shown in admingui
description: Monthly billing jobs
artifacts: ~/Reports/billing      # where runs put files (PROJ_ARTIFACT_DIR)
cache: /var/tmp/admingui/billing  # where run logs are kept (PROJ_CACHE_DIR)
env:                              # variables for every task of the project
  - REGION=eu-west-1
secrets:                           # keyring entries exposed to every task
  - API_TOKEN                       # or ENV_NAME=keyring-key`

// Spec is what the user can set for a project. Paths are kept as written (with ~ or
// $VAR); empty fields are left out of the files.
type Spec struct {
	Name            string
	DisplayName     string
	Description     string
	EnvironmentFile string   // config.yaml environment_file
	Artifacts       string   // settings.cfg artifacts (PROJ_ARTIFACT_DIR)
	Cache           string   // settings.cfg cache (PROJ_CACHE_DIR)
	Env             []string // settings.cfg env: NAME=value
	Secrets         []string // settings.cfg secrets: NAME or NAME=keyring-key
}

// FieldError is a problem with one field of a Spec.
type FieldError struct {
	Field string // Name, EnvironmentFile, Artifacts, Cache or Env
	Msg   string
}

func (e *FieldError) Error() string { return e.Msg }

// Admin changes the projects of one configuration directory.
type Admin struct {
	Dirs   xdg.Dirs
	Getenv func(string) string // expands $VAR in the environment file path
}

// Check validates a spec. existing reports whether a project name is taken; it is
// consulted for new projects only.
func (a *Admin) Check(s Spec, isNew bool, existing func(string) bool) error {
	switch {
	case s.Name == "":
		return &FieldError{"Name", "A name is required."}
	case !config.ValidProjectName(s.Name):
		return &FieldError{"Name", "Use letters, digits, \".\", \"_\" and \"-\", starting with a letter or digit."}
	case isNew && existing != nil && existing(s.Name):
		return &FieldError{"Name", fmt.Sprintf("There is already a project %q.", s.Name)}
	case isNew && fileExists(a.defaultSettings(s.Name)):
		return &FieldError{"Name", fmt.Sprintf("%s already exists.", a.defaultSettings(s.Name))}
	}
	if s.EnvironmentFile != "" {
		p := a.expand(s.EnvironmentFile)
		fi, err := os.Stat(p)
		switch {
		case err != nil:
			return &FieldError{"EnvironmentFile", fmt.Sprintf("Cannot use the environment file: %v", unwrapPath(err))}
		case !fi.Mode().IsRegular():
			return &FieldError{"EnvironmentFile", "The environment file is not a regular file."}
		}
	}
	for _, d := range []struct{ field, label, value string }{
		{"Artifacts", "artifacts", s.Artifacts}, {"Cache", "cache", s.Cache},
	} {
		if d.value != "" && !strings.HasPrefix(d.value, "/") && !strings.HasPrefix(d.value, "~") && !strings.HasPrefix(d.value, "$") {
			return &FieldError{d.field, fmt.Sprintf("The %s directory must be an absolute path (it may start with ~ or $VAR).", d.label)}
		}
	}
	for i, line := range s.Env {
		name, _, ok := strings.Cut(line, "=")
		if !ok || !bashenv.IsName(name) {
			return &FieldError{"Env", fmt.Sprintf("Variable %d: want NAME=value, got %q.", i+1, line)}
		}
	}
	for i, line := range s.Secrets {
		name, key, found := strings.Cut(line, "=")
		if !bashenv.IsName(name) || (found && key == "") {
			return &FieldError{"Secrets", fmt.Sprintf("Secret %d: want NAME or NAME=KEY, got %q.", i+1, line)}
		}
	}
	return nil
}

// Create adds a project: <config dir>/<name>/settings.cfg and an empty tasks folder, and
// a config.yaml entry if it has an environment file. Check the spec first.
func (a *Admin) Create(s Spec) error {
	dir := filepath.Join(a.Dirs.Config, s.Name)
	if err := os.MkdirAll(filepath.Join(dir, "tasks"), 0o755); err != nil {
		return err
	}
	settings := a.defaultSettings(s.Name)
	if fileExists(settings) {
		return fmt.Errorf("%s already exists", settings)
	}
	d, err := yamledit.Load(settings)
	if err != nil {
		return err
	}
	d.SetHeadComment(fmt.Sprintf(settingsHeader, s.Name))
	setSettings(d.Map(), s)
	if err := d.Save(); err != nil {
		return err
	}
	if s.EnvironmentFile != "" {
		return config.SetEnvironmentFile(a.Dirs, s.Name, s.EnvironmentFile)
	}
	return nil
}

// Read returns the current spec of a project, from its files, so that a project that
// fails to load can still be edited.
func (a *Admin) Read(ref config.ProjectRef) (Spec, error) {
	s := Spec{Name: ref.Name}
	d, err := yamledit.Load(ref.ConfigurationFile)
	if err != nil {
		return s, err
	}
	m := d.Map()
	str := func(key string) string {
		if n := yamledit.Get(m, key); n != nil && n.Kind == yaml.ScalarNode {
			return n.Value
		}
		return ""
	}
	s.DisplayName, s.Description = str("display_name"), str("description")
	s.Artifacts, s.Cache = str("artifacts"), str("cache")
	if n := yamledit.Get(m, "env"); n != nil && n.Kind == yaml.SequenceNode {
		for _, item := range n.Content {
			s.Env = append(s.Env, item.Value)
		}
	}
	if n := yamledit.Get(m, "secrets"); n != nil && n.Kind == yaml.SequenceNode {
		for _, item := range n.Content {
			s.Secrets = append(s.Secrets, item.Value)
		}
	}
	s.EnvironmentFile, err = config.RegisteredEnvironmentFile(a.Dirs, ref.Name)
	return s, err
}

// Update writes a changed spec to the project's settings file and config.yaml. The name
// cannot change.
func (a *Admin) Update(ref config.ProjectRef, s Spec) error {
	if s.Name != ref.Name {
		return errors.New("a project cannot be renamed")
	}
	d, err := yamledit.Load(ref.ConfigurationFile)
	if err != nil {
		return err
	}
	setSettings(d.Map(), s)
	if err := d.Save(); err != nil {
		return err
	}
	current, err := config.RegisteredEnvironmentFile(a.Dirs, ref.Name)
	if err != nil || current == s.EnvironmentFile {
		return err
	}
	return config.SetEnvironmentFile(a.Dirs, ref.Name, s.EnvironmentFile)
}

// RemovePlan describes, one step per line, what Remove would do.
func (a *Admin) RemovePlan(ref config.ProjectRef) []string {
	var steps []string
	if ref.Source == config.SourceConfig {
		steps = append(steps, fmt.Sprintf("remove the entry for %s from %s", ref.Name, a.Dirs.GlobalConfigPath()))
	}
	if s := a.defaultSettings(ref.Name); fileExists(s) {
		steps = append(steps, fmt.Sprintf("rename %s to %s", s, a.removedName(s)))
	}
	return steps
}

// Remove makes admingui stop finding a project. It removes the project's config.yaml
// entry and renames <config dir>/<name>/settings.cfg to settings.cfg.removed (or
// settings.cfg.removed.2, …). It deletes nothing: the tasks, the environment file, run
// history and artifacts stay. It returns what it did, one step per line.
func (a *Admin) Remove(ref config.ProjectRef) ([]string, error) {
	var done []string
	if ok, err := config.Unregister(a.Dirs, ref.Name); err != nil {
		return done, err
	} else if ok {
		done = append(done, fmt.Sprintf("removed the entry for %s from %s", ref.Name, a.Dirs.GlobalConfigPath()))
	}
	if s := a.defaultSettings(ref.Name); fileExists(s) {
		to := a.removedName(s)
		if err := os.Rename(s, to); err != nil {
			return done, err
		}
		done = append(done, fmt.Sprintf("renamed %s to %s", s, to))
	}
	return done, nil
}

func (a *Admin) defaultSettings(name string) string {
	return filepath.Join(a.Dirs.Config, name, config.SettingsFileName)
}

func (a *Admin) removedName(settings string) string {
	to := settings + RemovedSuffix
	for i := 2; fileExists(to); i++ {
		to = fmt.Sprintf("%s%s.%d", settings, RemovedSuffix, i)
	}
	return to
}

func (a *Admin) expand(p string) string {
	getenv := a.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	return config.ExpandPath(p, a.Dirs.Home, a.Dirs.Config, getenv)
}

// setSettings writes the spec's settings.cfg keys into mapping m.
func setSettings(m *yaml.Node, s Spec) {
	yamledit.SetString(m, "display_name", s.DisplayName)
	yamledit.SetString(m, "description", s.Description)
	yamledit.SetString(m, "artifacts", s.Artifacts)
	yamledit.SetString(m, "cache", s.Cache)
	if len(s.Env) == 0 {
		yamledit.Delete(m, "env")
	} else {
		yamledit.Set(m, "env", yamledit.Strings(s.Env))
	}
	if len(s.Secrets) == 0 {
		yamledit.Delete(m, "secrets")
	} else {
		yamledit.Set(m, "secrets", yamledit.Strings(s.Secrets))
	}
}

func fileExists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

func unwrapPath(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}
