// Package xdg resolves the base directories admingui uses, honouring the XDG Base
// Directory variables (docs/DESIGN.md section 3).
package xdg

import (
	"errors"
	"os"
	"path/filepath"
)

// AppName is the directory name used below each base directory.
const AppName = "admingui"

// Dirs holds the resolved base directories, already including AppName.
type Dirs struct {
	Home   string // $HOME
	Config string // $XDG_CONFIG_HOME/admingui, default ~/.config/admingui
	Cache  string // $XDG_CACHE_HOME/admingui,  default ~/.cache/admingui
	State  string // $XDG_STATE_HOME/admingui,  default ~/.local/state/admingui
}

// Resolve computes Dirs from the process environment.
func Resolve() (Dirs, error) {
	return ResolveFrom(os.Getenv)
}

// ResolveFrom computes Dirs using getenv to look up variables, which keeps it testable.
func ResolveFrom(getenv func(string) string) (Dirs, error) {
	home := getenv("HOME")
	if home == "" {
		return Dirs{}, errors.New("xdg: HOME is not set")
	}
	base := func(env string, def ...string) string {
		// The XDG spec says relative paths must be ignored.
		if v := getenv(env); v != "" && filepath.IsAbs(v) {
			return filepath.Join(v, AppName)
		}
		return filepath.Join(append(append([]string{home}, def...), AppName)...)
	}
	return Dirs{
		Home:   home,
		Config: base("XDG_CONFIG_HOME", ".config"),
		Cache:  base("XDG_CACHE_HOME", ".cache"),
		State:  base("XDG_STATE_HOME", ".local", "state"),
	}, nil
}

// DatabasePath is the location of the SQLite run index.
func (d Dirs) DatabasePath() string { return filepath.Join(d.State, "admingui.db") }

// GlobalConfigPath is the location of the optional global config.yaml.
func (d Dirs) GlobalConfigPath() string { return filepath.Join(d.Config, "config.yaml") }
