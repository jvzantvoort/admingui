// Package yamledit changes YAML files in place: it reads a file into a yaml.Node tree,
// lets the caller set or delete keys, and writes it back atomically. Comments, key order
// and keys the caller does not touch are kept.
package yamledit

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// Doc is a YAML document whose top level is a mapping.
type Doc struct {
	Path string
	root yaml.Node // document node
}

// Load reads path. A missing or empty file gives an empty mapping.
func Load(path string) (*Doc, error) {
	d := &Doc{Path: path}
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if len(bytes.TrimSpace(b)) > 0 {
		if err := yaml.Unmarshal(b, &d.root); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	}
	if d.root.Kind == 0 {
		// Empty, or only comments: keep those above the keys that will be added.
		var comment []string
		for _, line := range strings.Split(string(b), "\n") {
			if t := strings.TrimSpace(line); strings.HasPrefix(t, "#") {
				comment = append(comment, strings.TrimPrefix(strings.TrimPrefix(t, "#"), " "))
			}
		}
		d.root = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map",
			HeadComment: strings.Join(comment, "\n")}}}
	}
	if d.root.Kind != yaml.DocumentNode || len(d.root.Content) != 1 || d.root.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%s: the top level is not a mapping", path)
	}
	d.Map().Style &^= yaml.FlowStyle // "{}", as written for an empty file, would stay {k: v}
	return d, nil
}

// Map is the top-level mapping.
func (d *Doc) Map() *yaml.Node { return d.root.Content[0] }

// SetHeadComment sets the comment above the first key, for a new file.
func (d *Doc) SetHeadComment(c string) { d.Map().HeadComment = c }

// Save writes the document atomically, keeping the file's mode (0644 for a new file).
func (d *Doc) Save() error {
	var buf bytes.Buffer
	if m := d.Map(); len(m.Content) == 0 {
		// No keys: write only the comments, rather than "{}".
		comment := joinComments(d.root.HeadComment, m.HeadComment)
		for _, line := range strings.Split(comment, "\n") {
			line = strings.TrimPrefix(line, "#") // yaml.v3 keeps the # in parsed comments
			buf.WriteString(strings.TrimRight("# "+strings.TrimPrefix(line, " "), " ") + "\n")
		}
	} else {
		enc := yaml.NewEncoder(&buf)
		enc.SetIndent(2)
		if err := enc.Encode(&d.root); err != nil {
			return err
		}
		if err := enc.Close(); err != nil {
			return err
		}
	}
	mode := os.FileMode(0o644)
	if fi, err := os.Stat(d.Path); err == nil {
		mode = fi.Mode().Perm()
	}
	if err := os.MkdirAll(filepath.Dir(d.Path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(d.Path), "."+filepath.Base(d.Path)+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // after a successful rename this fails harmlessly
	if _, err := tmp.Write(buf.Bytes()); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), d.Path)
}

// Get returns the value of key in mapping m, or nil.
func Get(m *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

// Set sets key in mapping m to value, in place if the key exists (keeping its comments),
// else at the end.
func Set(m *yaml.Node, key string, value *yaml.Node) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			old := m.Content[i+1]
			value.LineComment, value.FootComment = old.LineComment, old.FootComment
			if value.HeadComment == "" {
				value.HeadComment = old.HeadComment
			}
			m.Content[i+1] = value
			return
		}
	}
	m.Content = append(m.Content, Str(key), value)
}

// SetString sets key to a string, or deletes it when s is empty.
func SetString(m *yaml.Node, key, s string) {
	if s == "" {
		Delete(m, key)
		return
	}
	Set(m, key, Str(s))
}

// Delete removes key from mapping m. A comment above the key moves to the next key, or
// to the mapping when it was the last one, so that a file's leading comment survives.
func Delete(m *yaml.Node, key string) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			head := m.Content[i].HeadComment
			m.Content = append(m.Content[:i], m.Content[i+2:]...)
			if head != "" {
				if i < len(m.Content) {
					m.Content[i].HeadComment = joinComments(head, m.Content[i].HeadComment)
				} else {
					m.HeadComment = joinComments(m.HeadComment, head)
				}
			}
			return
		}
	}
}

func joinComments(a, b string) string {
	switch {
	case a == "":
		return b
	case b == "":
		return a
	}
	return a + "\n\n" + b
}

// Str is a string scalar node.
func Str(s string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s}
}

// Strings is a sequence of string scalars.
func Strings(list []string) *yaml.Node {
	n := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	for _, s := range list {
		n.Content = append(n.Content, Str(s))
	}
	return n
}

// Mapping is an empty mapping node.
func Mapping() *yaml.Node { return &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"} }
