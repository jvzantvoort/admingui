package config

import (
	"fmt"

	"gopkg.in/yaml.v3"

	"github.com/jvzantvoort/admingui/internal/xdg"
	"github.com/jvzantvoort/admingui/internal/yamledit"
)

const globalConfigHeader = `admingui configuration (docs/DESIGN.md section 4.1). Projects in
~/.config/admingui/<name>/ are found without being listed here; list a project to give
it an environment file, or a settings file in another place. Task template sources are
used by Projects > Add task… and are rendered with ~/.cache/admingui/venv/bin/copier.`

// projectEntry finds a project's entry in config.yaml's projects list.
func projectEntry(d *yamledit.Doc, name string) (list *yaml.Node, index int) {
	list = yamledit.Get(d.Map(), "projects")
	if list == nil || list.Kind != yaml.SequenceNode {
		return list, -1
	}
	for i, item := range list.Content {
		if item.Kind == yaml.MappingNode {
			if n := yamledit.Get(item, "name"); n != nil && n.Value == name {
				return list, i
			}
		}
	}
	return list, -1
}

// RegisteredEnvironmentFile returns the environment_file of a project as written in
// config.yaml, before ~ and $VAR are expanded; "" if there is none.
func RegisteredEnvironmentFile(dirs xdg.Dirs, name string) (string, error) {
	d, err := yamledit.Load(dirs.GlobalConfigPath())
	if err != nil {
		return "", err
	}
	list, i := projectEntry(d, name)
	if i < 0 {
		return "", nil
	}
	if n := yamledit.Get(list.Content[i], "environment_file"); n != nil {
		return n.Value, nil
	}
	return "", nil
}

// SetEnvironmentFile sets a project's environment_file in config.yaml, adding an entry
// for the project if needed. An empty path removes the setting, and the whole entry if
// nothing but the name is left: the project is then found in the config directory, as
// long as its settings.cfg is there. Comments and other settings are kept.
func SetEnvironmentFile(dirs xdg.Dirs, name, path string) error {
	if !ValidProjectName(name) {
		return fmt.Errorf("invalid project name %q", name)
	}
	d, err := yamledit.Load(dirs.GlobalConfigPath())
	if err != nil {
		return err
	}
	list, i := projectEntry(d, name)
	if list != nil && list.Kind != yaml.SequenceNode {
		return fmt.Errorf("%s: projects is not a list", d.Path)
	}
	switch {
	case i >= 0:
		entry := list.Content[i]
		yamledit.SetString(entry, "environment_file", path)
		if len(entry.Content) == 2 { // only the name is left
			list.Content = append(list.Content[:i], list.Content[i+1:]...)
		}
	case path == "":
		return nil // nothing to remove
	default:
		if list == nil {
			list = &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
			if len(d.Map().Content) == 0 {
				d.SetHeadComment(globalConfigHeader)
			}
			yamledit.Set(d.Map(), "projects", list)
		}
		entry := yamledit.Mapping()
		yamledit.Set(entry, "name", yamledit.Str(name))
		yamledit.Set(entry, "environment_file", yamledit.Str(path))
		list.Content = append(list.Content, entry)
	}
	return d.Save()
}

// Unregister removes a project's entry from config.yaml. It reports whether there was
// one. Comments and the other entries are kept.
func Unregister(dirs xdg.Dirs, name string) (bool, error) {
	d, err := yamledit.Load(dirs.GlobalConfigPath())
	if err != nil {
		return false, err
	}
	list, i := projectEntry(d, name)
	if i < 0 {
		return false, nil
	}
	list.Content = append(list.Content[:i], list.Content[i+1:]...)
	return true, d.Save()
}
