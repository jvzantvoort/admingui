// Package project loads a project and resolves its environment (docs/DESIGN.md
// section 4).
//
// The three directories PROJDIR, PROJ_ARTIFACT_DIR and PROJ_CACHE_DIR are resolved in
// this order, later winning:
//
//  1. defaults (<config dir>/<name>, $HOME/Downloads/<name>, <cache dir>/<name>),
//  2. the environment file, evaluated statically with package bashenv,
//  3. the artifacts and cache settings in settings.cfg.
//
// The environment file is never executed here; at run time the task launcher sources it
// and then re-asserts the values resolved here.
package project

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/viper"

	"github.com/jvzantvoort/admingui/internal/bashenv"
	"github.com/jvzantvoort/admingui/internal/config"
	"github.com/jvzantvoort/admingui/internal/xdg"
)

// Names of the directory variables.
const (
	VarProjDir     = "PROJDIR"
	VarArtifactDir = "PROJ_ARTIFACT_DIR"
	VarCacheDir    = "PROJ_CACHE_DIR"
)

// SecretVar maps an environment variable to a keyring key.
type SecretVar struct {
	Name, Key string
}

// DirVars lists the directory variables in a fixed order.
var DirVars = []string{VarProjDir, VarArtifactDir, VarCacheDir}

// EnvVar is one NAME=value entry.
type EnvVar struct {
	Name, Value string
}

// Project is a loaded project with its resolved directories.
type Project struct {
	Name              string
	DisplayName       string
	Description       string
	EnvironmentFile   string // empty: none
	ConfigurationFile string

	ProjDir     string
	ArtifactDir string
	CacheDir    string

	// Env holds the env entries of settings.cfg, in file order. Values are literal.
	Env []EnvVar
	// Secrets names keyring entries that are exposed to every task.
	Secrets []SecretVar
	// Warnings are problems that do not stop the project from working.
	Warnings []string
}

// TasksDir is PROJDIR/tasks.
func (p *Project) TasksDir() string { return filepath.Join(p.ProjDir, "tasks") }

// TaskDir is the directory of one task.
func (p *Project) TaskDir(task string) string { return filepath.Join(p.TasksDir(), task) }

// RunDir is the directory of one run: PROJ_CACHE_DIR/<task>/<run id>.
func (p *Project) RunDir(task, runID string) string { return filepath.Join(p.CacheDir, task, runID) }

// DirEnv returns the resolved directory variables.
func (p *Project) DirEnv() []EnvVar {
	return []EnvVar{{VarProjDir, p.ProjDir}, {VarArtifactDir, p.ArtifactDir}, {VarCacheDir, p.CacheDir}}
}

// ConfigError explains why a project cannot be used.
type ConfigError struct {
	Project string
	File    string // file at fault, if any
	Line    int    // line in File, if known
	Msg     string
}

func (e *ConfigError) Error() string {
	var where string
	switch {
	case e.File != "" && e.Line > 0:
		where = fmt.Sprintf("%s:%d: ", e.File, e.Line)
	case e.File != "":
		where = e.File + ": "
	}
	return fmt.Sprintf("project %s: %s%s", e.Project, where, e.Msg)
}

// Load reads the project's files and resolves its directories. environ is the process
// environment (see bashenv.EnvironMap). A *ConfigError reports a project that cannot be
// used, and why.
func Load(ref config.ProjectRef, dirs xdg.Dirs, environ map[string]string) (*Project, error) {
	p := &Project{
		Name:              ref.Name,
		DisplayName:       ref.Name,
		EnvironmentFile:   ref.EnvironmentFile,
		ConfigurationFile: ref.ConfigurationFile,
	}
	fail := func(file string, line int, format string, args ...any) error {
		return &ConfigError{Project: ref.Name, File: file, Line: line, Msg: fmt.Sprintf(format, args...)}
	}

	// 1. Defaults, on top of the process environment.
	initial := make(map[string]string, len(environ)+3)
	for k, v := range environ {
		initial[k] = v
	}
	initial[VarProjDir] = filepath.Join(dirs.Config, ref.Name)
	initial[VarArtifactDir] = filepath.Join(dirs.Home, "Downloads", ref.Name)
	initial[VarCacheDir] = filepath.Join(dirs.Cache, ref.Name)

	// 2. The environment file, evaluated statically.
	var env *bashenv.Result
	var err error
	if ref.EnvironmentFile != "" {
		env, err = bashenv.ParseFile(ref.EnvironmentFile, initial)
		var se *bashenv.SyntaxError
		switch {
		case errors.As(err, &se):
			return nil, fail(ref.EnvironmentFile, se.Line, "%s", se.Msg)
		case errors.Is(err, fs.ErrNotExist):
			return nil, fail(ref.EnvironmentFile, 0, "environment file does not exist")
		case err != nil:
			return nil, fail(ref.EnvironmentFile, 0, "%v", err)
		}
		for _, w := range env.Warnings {
			p.Warnings = append(p.Warnings, fmt.Sprintf("%s:%d: %s", ref.EnvironmentFile, w.Line, w.Msg))
		}
	} else if env, err = bashenv.Parse("", initial); err != nil {
		return nil, err
	}

	// 3. settings.cfg overrides artifacts and cache.
	overridden, err := p.readSettings(ref, env)
	if err != nil {
		return nil, err
	}

	// Each directory must end up known and absolute. A value from settings.cfg makes
	// the environment file's value irrelevant: the launcher re-asserts it after sourcing.
	resolved := map[string]*string{VarProjDir: &p.ProjDir, VarArtifactDir: &p.ArtifactDir, VarCacheDir: &p.CacheDir}
	for _, name := range DirVars {
		file, line := ref.ConfigurationFile, 0
		if !slices.Contains(overridden, name) {
			v, ok := env.Lookup(name)
			file, line = ref.EnvironmentFile, v.Line
			switch {
			case !ok:
				return nil, fail(file, 0, "%s is unset by the environment file", name)
			case !v.Resolved:
				return nil, fail(file, line, "%s cannot be determined without running the file: %s", name, v.Reason)
			}
			*resolved[name] = v.Value
		}
		switch dir := *resolved[name]; {
		case dir == "":
			return nil, fail(file, line, "%s is empty", name)
		case !filepath.IsAbs(dir):
			return nil, fail(file, line, "%s must be an absolute path, not %q", name, dir)
		default:
			*resolved[name] = filepath.Clean(dir)
		}
	}
	return p, nil
}

var knownSettings = []string{"display_name", "description", "artifacts", "cache", "env", "secrets"}

// readSettings applies settings.cfg and returns the directory variables it overrode.
// Paths in it may use ~ and $VAR, expanded against the environment after the
// environment file.
func (p *Project) readSettings(ref config.ProjectRef, env *bashenv.Result) (overridden []string, err error) {
	file := ref.ConfigurationFile
	fail := func(format string, args ...any) ([]string, error) {
		return nil, &ConfigError{Project: p.Name, File: file, Msg: fmt.Sprintf(format, args...)}
	}
	if _, err := os.Stat(file); errors.Is(err, fs.ErrNotExist) {
		if ref.ConfigurationFileSet {
			return fail("configuration file does not exist")
		}
		return nil, nil // the default settings.cfg is optional for registered projects
	}

	v := viper.New()
	v.SetConfigFile(file)
	v.SetConfigType("yaml")
	if err := v.ReadInConfig(); err != nil {
		return fail("%v", err)
	}
	for _, k := range v.AllKeys() {
		if !slices.Contains(knownSettings, strings.SplitN(k, ".", 2)[0]) {
			p.Warnings = append(p.Warnings, fmt.Sprintf("%s: unknown setting %q", file, k))
		}
	}
	if s := v.GetString("display_name"); s != "" {
		p.DisplayName = s
	}
	p.Description = v.GetString("description")

	for _, o := range []struct {
		key, varName string
		dst          *string
	}{{"artifacts", VarArtifactDir, &p.ArtifactDir}, {"cache", VarCacheDir, &p.CacheDir}} {
		if !v.IsSet(o.key) {
			continue
		}
		val, err := expandSetting(v.GetString(o.key), env)
		if err != nil {
			return fail("%s: %v", o.key, err)
		}
		*o.dst = val
		overridden = append(overridden, o.varName)
	}

	if v.IsSet("env") {
		list, ok := v.Get("env").([]any)
		if !ok {
			return fail("env must be a list of NAME=value strings (a YAML map would lose the case of the names)")
		}
		for i, item := range list {
			s, ok := item.(string)
			name, value, found := strings.Cut(s, "=")
			if !ok || !found || !bashenv.IsName(name) {
				return fail("env[%d]: want NAME=value, got %v", i, item)
			}
			p.Env = append(p.Env, EnvVar{Name: name, Value: value})
		}
	}
	if v.IsSet("secrets") {
		list, ok := v.Get("secrets").([]any)
		if !ok {
			return fail("secrets must be a list of NAME or NAME=KEY strings")
		}
		for i, item := range list {
			s, ok := item.(string)
			name, key, found := strings.Cut(s, "=")
			if !ok || !bashenv.IsName(name) || (found && key == "") {
				return fail("secrets[%d]: want NAME or NAME=KEY, got %v", i, item)
			}
			if !found {
				key = name
			}
			p.Secrets = append(p.Secrets, SecretVar{Name: name, Key: key})
		}
	}
	return overridden, nil
}

// expandSetting expands a leading ~ and $VAR / ${VAR} using the statically evaluated
// environment. Using an unresolved variable is an error.
func expandSetting(s string, env *bashenv.Result) (string, error) {
	var expErr error
	lookup := func(name string) string {
		v, ok := env.Lookup(name)
		if ok && !v.Resolved && expErr == nil {
			expErr = fmt.Errorf("uses $%s, which cannot be determined without running the environment file: %s", name, v.Reason)
		}
		return v.Value
	}
	if s == "~" || strings.HasPrefix(s, "~/") {
		s = "${HOME}" + s[1:]
	}
	out := os.Expand(s, lookup)
	return out, expErr
}
