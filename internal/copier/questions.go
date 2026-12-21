package copier

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// Question is one question of a Copier template, as far as the GUI needs it to
// build a form. Jinja expressions are not evaluated: a templated default is left
// to Copier by not passing an answer.
type Question struct {
	Name        string
	Type        string // str, bool, int, float, json, yaml or path
	Help        string
	Placeholder string
	// Default is the literal default as text, empty when there is none or when
	// DefaultTemplated is set. A multiselect default is in DefaultList.
	Default          string
	DefaultList      []string
	DefaultTemplated bool
	Choices          []Choice
	Multiselect      bool
	Secret           bool
	Multiline        bool
	// Conditional is set when the question has a templated "when": the GUI cannot
	// tell whether Copier will ask it.
	Conditional bool
}

// Choice is one of a question's choices; Value is what is passed to Copier.
type Choice struct {
	Label, Value string
}

// HasLiteralDefault reports whether the question has a default the GUI can show.
func (q Question) HasLiteralDefault() bool {
	return !q.DefaultTemplated && (q.Default != "" || len(q.DefaultList) > 0)
}

// configNames are the file names Copier reads its configuration from.
var configNames = []string{"copier.yml", "copier.yaml"}

// ReadQuestions reads the questions of the template in dir, in the order of its
// copier.yml. Settings (keys starting with "_") and questions with a literally
// false "when" are left out.
func ReadQuestions(dir string) ([]Question, error) {
	var path string
	for _, name := range configNames {
		p := filepath.Join(dir, name)
		if _, err := os.Stat(p); err == nil {
			path = p
			break
		}
	}
	if path == "" {
		return nil, fmt.Errorf("no copier.yml or copier.yaml in %s", dir)
	}
	var order []string
	nodes := map[string]*yaml.Node{}
	secret := map[string]bool{}
	if err := readConfig(dir, path, &order, nodes, secret, 0); err != nil {
		return nil, err
	}
	var qs []Question
	for _, name := range order {
		q, skip, err := parseQuestion(name, nodes[name])
		if err != nil {
			return nil, fmt.Errorf("%s: question %s: %w", path, name, err)
		}
		if skip {
			continue
		}
		if secret[name] {
			q.Secret = true
		}
		qs = append(qs, q)
	}
	return qs, nil
}

// readConfig adds the questions of one configuration file, following document
// level "!include" the way Copier does: later definitions replace earlier ones.
func readConfig(root, path string, order *[]string, nodes map[string]*yaml.Node, secret map[string]bool, depth int) error {
	if depth > 10 {
		return fmt.Errorf("%s: includes nest too deep", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	for {
		var doc yaml.Node
		if err := dec.Decode(&doc); errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		if len(doc.Content) == 0 {
			continue
		}
		n := doc.Content[0]
		switch {
		case n.Kind == yaml.ScalarNode && n.Tag == "!include":
			matches, err := filepath.Glob(filepath.Join(root, n.Value))
			if err != nil {
				return fmt.Errorf("%s: !include %s: %w", path, n.Value, err)
			}
			for _, m := range matches {
				if err := readConfig(root, m, order, nodes, secret, depth+1); err != nil {
					return err
				}
			}
		case n.Kind == yaml.MappingNode:
			for i := 0; i+1 < len(n.Content); i += 2 {
				key, value := n.Content[i].Value, n.Content[i+1]
				if key == "_secret_questions" && value.Kind == yaml.SequenceNode {
					for _, s := range value.Content {
						secret[s.Value] = true
					}
				}
				if strings.HasPrefix(key, "_") {
					continue
				}
				if _, seen := nodes[key]; !seen {
					*order = append(*order, key)
				}
				nodes[key] = value
			}
		case n.Kind == yaml.ScalarNode && n.Tag == "!!null":
		default:
			return fmt.Errorf("%s: a document is not a mapping", path)
		}
	}
}

func isTemplated(s string) bool {
	return strings.Contains(s, "{{") || strings.Contains(s, "{%")
}

// parseQuestion reads either form Copier accepts: "name: default" or a mapping
// with type, help, default, choices and the like. skip is set for questions
// Copier never asks (a literally false "when").
func parseQuestion(name string, n *yaml.Node) (q Question, skip bool, err error) {
	q.Name = name
	if n.Kind != yaml.MappingNode {
		q.Type = typeOf(n)
		err = setDefault(&q, n)
		return q, false, err
	}
	var def *yaml.Node
	for i := 0; i+1 < len(n.Content); i += 2 {
		key, v := n.Content[i].Value, n.Content[i+1]
		switch key {
		case "type":
			q.Type = v.Value
		case "help":
			q.Help = strings.TrimSpace(v.Value)
		case "placeholder":
			q.Placeholder = v.Value
		case "default":
			def = v
		case "choices":
			q.Choices = parseChoices(v)
		case "multiselect":
			q.Multiselect = isTrue(v)
		case "secret":
			q.Secret = isTrue(v)
		case "multiline":
			q.Multiline = isTrue(v) || isTemplated(v.Value)
		case "when":
			if v.Kind == yaml.ScalarNode {
				if isTemplated(v.Value) {
					q.Conditional = true
				} else if !isTrue(v) {
					return q, true, nil
				}
			}
		}
	}
	if q.Type == "" {
		// Copier infers the type from the default, and uses yaml without one.
		q.Type = "yaml"
		if def != nil {
			q.Type = typeOf(def)
		}
	}
	if def != nil {
		err = setDefault(&q, def)
	}
	return q, false, err
}

// typeOf is the Copier type of a default value.
func typeOf(n *yaml.Node) string {
	if n.Kind != yaml.ScalarNode {
		return "yaml"
	}
	switch n.ShortTag() {
	case "!!bool":
		return "bool"
	case "!!int":
		return "int"
	case "!!float":
		return "float"
	case "!!null":
		return "yaml"
	}
	return "str"
}

func isTrue(n *yaml.Node) bool {
	if n.Kind != yaml.ScalarNode {
		return false
	}
	var b bool
	return n.Decode(&b) == nil && b
}

func setDefault(q *Question, n *yaml.Node) error {
	switch n.Kind {
	case yaml.ScalarNode:
		if n.ShortTag() == "!!null" {
			return nil
		}
		if isTemplated(n.Value) {
			q.DefaultTemplated = true
			return nil
		}
		if q.Multiselect {
			q.DefaultList = []string{n.Value}
			return nil
		}
		q.Default = n.Value
	case yaml.SequenceNode:
		if q.Multiselect {
			for _, item := range n.Content {
				if isTemplated(item.Value) {
					q.DefaultList, q.DefaultTemplated = nil, true
					return nil
				}
				q.DefaultList = append(q.DefaultList, item.Value)
			}
			return nil
		}
		fallthrough
	default:
		out, err := yaml.Marshal(n)
		if err != nil {
			return err
		}
		if isTemplated(string(out)) {
			q.DefaultTemplated = true
			return nil
		}
		q.Default = strings.TrimSpace(string(out))
	}
	return nil
}

// parseChoices reads a list of values, a list of [label, value] pairs, or a
// mapping of label to value (or to {value: ...}). Templated choices are left out:
// the question is then answered as free text.
func parseChoices(n *yaml.Node) []Choice {
	var cs []Choice
	switch n.Kind {
	case yaml.SequenceNode:
		for _, item := range n.Content {
			switch {
			case item.Kind == yaml.ScalarNode:
				cs = append(cs, Choice{item.Value, item.Value})
			case item.Kind == yaml.SequenceNode && len(item.Content) == 2:
				cs = append(cs, Choice{item.Content[0].Value, item.Content[1].Value})
			}
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			label, v := n.Content[i].Value, n.Content[i+1]
			if v.Kind == yaml.MappingNode {
				for j := 0; j+1 < len(v.Content); j += 2 {
					if v.Content[j].Value == "value" {
						cs = append(cs, Choice{label, v.Content[j+1].Value})
					}
				}
				continue
			}
			cs = append(cs, Choice{label, v.Value})
		}
	}
	for _, c := range cs {
		if isTemplated(c.Label) || isTemplated(c.Value) {
			return nil
		}
	}
	return cs
}

// Questions reads the questions of a template source: a local directory, or a
// Git repository (including Copier's gh: and gl: shortcuts) that is cloned into a
// temporary directory. Like Copier, a repository is read at its latest version
// tag, or at its default branch when it has none.
func (r *Runner) Questions(ctx context.Context, source string) ([]Question, error) {
	source = strings.TrimSpace(source)
	if source == "" {
		return nil, errors.New("copier source is empty")
	}
	if dir, ok := localDir(source); ok {
		return ReadQuestions(dir)
	}
	tmp, err := os.MkdirTemp("", "admingui-template-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	dir := filepath.Join(tmp, "src")
	if _, err := r.git(ctx, "", "clone", "--quiet", gitURL(source), dir); err != nil {
		return nil, err
	}
	if tag, err := latestTag(ctx, r, dir); err != nil {
		return nil, err
	} else if tag != "" {
		if _, err := r.git(ctx, dir, "checkout", "--quiet", tag); err != nil {
			return nil, err
		}
	}
	return ReadQuestions(dir)
}

// localDir resolves a source that is a directory on this machine.
func localDir(source string) (string, bool) {
	if strings.Contains(source, "://") || strings.HasPrefix(source, "gh:") || strings.HasPrefix(source, "gl:") || strings.HasPrefix(source, "git@") || strings.HasPrefix(source, "git+") {
		return "", false
	}
	if rest, ok := strings.CutPrefix(source, "~/"); ok {
		if home, err := os.UserHomeDir(); err == nil {
			source = filepath.Join(home, rest)
		}
	}
	if fi, err := os.Stat(source); err == nil && fi.IsDir() {
		return source, true
	}
	return "", false
}

// gitURL expands Copier's source shortcuts into a URL git understands.
func gitURL(source string) string {
	source = strings.TrimPrefix(source, "git+")
	for prefix, host := range map[string]string{"gh:": "https://github.com/", "gl:": "https://gitlab.com/"} {
		if rest, ok := strings.CutPrefix(source, prefix); ok {
			source = host + rest
			if !strings.HasSuffix(source, ".git") {
				source += ".git"
			}
		}
	}
	return source
}

// versionTag matches the tags Copier treats as releases (PEP 440, roughly).
var versionTag = regexp.MustCompile(`^v?\d+(\.\d+)*([._-]?[a-zA-Z0-9]+)*$`)

func latestTag(ctx context.Context, r *Runner, dir string) (string, error) {
	out, err := r.git(ctx, dir, "tag", "--list", "--sort=-v:refname")
	if err != nil {
		return "", err
	}
	for _, tag := range strings.Fields(out) {
		if versionTag.MatchString(tag) {
			return tag, nil
		}
	}
	return "", nil
}

func (r *Runner) git(ctx context.Context, dir string, args ...string) (string, error) {
	command := "git"
	if r != nil && r.Git != "" {
		command = r.Git
	}
	cmd := exec.CommandContext(ctx, command, args...)
	cmd.Dir = dir
	env := os.Environ()
	if r != nil && r.Environ != nil {
		env = r.Environ
	}
	cmd.Env = append(env, "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.Output()
	if err != nil {
		msg := ""
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			msg = strings.TrimSpace(string(exit.Stderr))
		}
		if msg != "" {
			return "", fmt.Errorf("git %s: %w: %s", args[0], err, msg)
		}
		return "", fmt.Errorf("git %s: %w", args[0], err)
	}
	return string(out), nil
}
