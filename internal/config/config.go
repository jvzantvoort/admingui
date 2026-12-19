// Package config loads the global admingui configuration and discovers projects
// (docs/DESIGN.md section 4.1).
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/spf13/viper"

	"github.com/jvzantvoort/admingui/internal/xdg"
)

// SettingsFileName is the project configuration file looked for in each project directory.
const SettingsFileName = "settings.cfg"

// Where a project reference came from.
const (
	SourceDiscovered = "discovered"
	SourceConfig     = "config.yaml"
)

var projectNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// ValidProjectName reports whether name can be used as a project name.
func ValidProjectName(name string) bool { return projectNameRE.MatchString(name) }

// ProjectRef says where a project's files are. Paths are absolute.
type ProjectRef struct {
	Name              string
	EnvironmentFile   string // empty: no environment file
	ConfigurationFile string // always set; defaults to <config dir>/<name>/settings.cfg
	Source            string // SourceDiscovered or SourceConfig
	// ConfigurationFileSet is true when config.yaml names the configuration file
	// explicitly, which makes it required.
	ConfigurationFileSet bool
}

// TemplateSource is a Copier source that can be used to create tasks.
type TemplateSource struct {
	Name string
	URL  string
}

// UI holds user-interface settings.
type UI struct {
	Theme       string // system, light or dark
	LogMaxLines int
	HistoryKeep int // finished runs kept per task
}

// Config is the global configuration.
type Config struct {
	Projects []ProjectRef // sorted by name
	Sources  []TemplateSource
	UI       UI
	Warnings []string
}

// Defaults for the ui section.
const (
	DefaultTheme       = "system"
	DefaultLogMaxLines = 50000
	DefaultHistoryKeep = 200
)

// Load reads the optional config.yaml and discovers projects in the config directory.
// getenv expands $VAR in paths in config.yaml.
func Load(dirs xdg.Dirs, getenv func(string) string) (*Config, error) {
	cfg := &Config{UI: UI{Theme: DefaultTheme, LogMaxLines: DefaultLogMaxLines, HistoryKeep: DefaultHistoryKeep}}
	byName := map[string]ProjectRef{}

	discovered, err := discover(dirs)
	if err != nil {
		return nil, err
	}
	for _, ref := range discovered {
		byName[ref.Name] = ref
	}

	path := dirs.GlobalConfigPath()
	if _, err := os.Stat(path); err == nil {
		registered, err := readGlobal(cfg, dirs, path, getenv)
		if err != nil {
			return nil, err
		}
		for _, ref := range registered {
			byName[ref.Name] = ref // explicit registration wins over discovery
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}

	for _, ref := range byName {
		cfg.Projects = append(cfg.Projects, ref)
	}
	slices.SortFunc(cfg.Projects, func(a, b ProjectRef) int { return strings.Compare(a.Name, b.Name) })
	return cfg, nil
}

// discover finds every <config dir>/<name>/settings.cfg.
func discover(dirs xdg.Dirs) ([]ProjectRef, error) {
	entries, err := os.ReadDir(dirs.Config)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("config: discover projects: %w", err)
	}
	var refs []ProjectRef
	for _, e := range entries {
		if !e.IsDir() || !ValidProjectName(e.Name()) {
			continue
		}
		settings := filepath.Join(dirs.Config, e.Name(), SettingsFileName)
		if fi, err := os.Stat(settings); err == nil && fi.Mode().IsRegular() {
			refs = append(refs, ProjectRef{Name: e.Name(), ConfigurationFile: settings, Source: SourceDiscovered})
		}
	}
	return refs, nil
}

var knownGlobalKeys = []string{"projects", "ui", "ui.theme", "ui.log_max_lines", "ui.history_keep", "sources"}

func readGlobal(cfg *Config, dirs xdg.Dirs, path string, getenv func(string) string) ([]ProjectRef, error) {
	v := viper.New()
	v.SetConfigFile(path)
	v.SetConfigType("yaml")
	if err := v.ReadInConfig(); err != nil {
		return nil, fmt.Errorf("config: %s: %w", path, err)
	}
	for _, k := range v.AllKeys() {
		if !slices.Contains(knownGlobalKeys, k) && !strings.HasPrefix(k, "sources.") {
			cfg.Warnings = append(cfg.Warnings, fmt.Sprintf("%s: unknown setting %q", path, k))
		}
	}
	if v.IsSet("ui.theme") {
		switch t := v.GetString("ui.theme"); t {
		case "system", "light", "dark":
			cfg.UI.Theme = t
		default:
			return nil, fmt.Errorf("config: %s: ui.theme must be system, light or dark, not %q", path, t)
		}
	}
	if v.IsSet("ui.history_keep") {
		if n := v.GetInt("ui.history_keep"); n > 0 {
			cfg.UI.HistoryKeep = n
		} else {
			return nil, fmt.Errorf("config: %s: ui.history_keep must be a positive number", path)
		}
	}
	if v.IsSet("ui.log_max_lines") {
		if n := v.GetInt("ui.log_max_lines"); n > 0 {
			cfg.UI.LogMaxLines = n
		} else {
			return nil, fmt.Errorf("config: %s: ui.log_max_lines must be a positive number", path)
		}
	}

	var sources []struct {
		Name string `mapstructure:"name"`
		URL  string `mapstructure:"url"`
	}
	if err := v.UnmarshalKey("sources", &sources); err != nil {
		return nil, fmt.Errorf("config: %s: sources: %w", path, err)
	}
	seenSources := map[string]bool{}
	for i, source := range sources {
		where := fmt.Sprintf("config: %s: sources[%d]", path, i)
		if source.Name == "" {
			return nil, fmt.Errorf("%s: source name is required", where)
		}
		if source.URL == "" {
			return nil, fmt.Errorf("%s: source url is required", where)
		}
		if seenSources[source.Name] {
			return nil, fmt.Errorf("%s: source %q is listed twice", where, source.Name)
		}
		seenSources[source.Name] = true
		cfg.Sources = append(cfg.Sources, TemplateSource{Name: source.Name, URL: source.URL})
	}

	var raw []struct {
		Name              string `mapstructure:"name"`
		EnvironmentFile   string `mapstructure:"environment_file"`
		ConfigurationFile string `mapstructure:"configuration_file"`
	}
	if err := v.UnmarshalKey("projects", &raw); err != nil {
		return nil, fmt.Errorf("config: %s: projects: %w", path, err)
	}
	seen := map[string]bool{}
	var refs []ProjectRef
	for i, r := range raw {
		where := fmt.Sprintf("config: %s: projects[%d]", path, i)
		if !ValidProjectName(r.Name) {
			return nil, fmt.Errorf("%s: invalid project name %q", where, r.Name)
		}
		if seen[r.Name] {
			return nil, fmt.Errorf("%s: project %q is listed twice", where, r.Name)
		}
		seen[r.Name] = true
		ref := ProjectRef{
			Name:              r.Name,
			ConfigurationFile: filepath.Join(dirs.Config, r.Name, SettingsFileName),
			Source:            SourceConfig,
		}
		if r.EnvironmentFile != "" {
			ref.EnvironmentFile = ExpandPath(r.EnvironmentFile, dirs.Home, dirs.Config, getenv)
		}
		if r.ConfigurationFile != "" {
			ref.ConfigurationFile = ExpandPath(r.ConfigurationFile, dirs.Home, dirs.Config, getenv)
			ref.ConfigurationFileSet = true
		}
		refs = append(refs, ref)
	}
	return refs, nil
}

// ExpandPath expands a leading ~ to home and $VAR / ${VAR} using getenv, then makes the
// result absolute relative to base.
func ExpandPath(p, home, base string, getenv func(string) string) string {
	if p == "~" {
		p = home
	} else if rest, ok := strings.CutPrefix(p, "~/"); ok {
		p = filepath.Join(home, rest)
	}
	p = os.Expand(p, getenv)
	if !filepath.IsAbs(p) {
		p = filepath.Join(base, p)
	}
	return filepath.Clean(p)
}
