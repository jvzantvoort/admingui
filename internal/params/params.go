// Package params defines task parameters: their definitions, the registry of parameter
// types, and resolution of user input into environment values (docs/DESIGN.md
// section 6).
//
// A parameter value is always a string, because it ends up in an environment variable.
// New types are added with Register; the UI chooses an input widget by Type.ID, so this
// package has no UI dependency.
package params

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
)

// Definition is one parameter as declared in task.yaml.
type Definition struct {
	Name        string // environment variable name
	Label       string // defaults to Name
	Type        string // a registered type ID; defaults to "string"
	Description string
	Default     string
	HasDefault  bool
	Required    bool
	Pattern     string   // regular expression the value must match (unanchored unless written with ^…$)
	Choices     []string // for type choice
	Extra       map[string]any
}

// Type is a parameter type.
type Type interface {
	ID() string
	// CheckDefinition validates the type-specific parts of a definition.
	CheckDefinition(d Definition) error
	// Validate checks one non-empty value.
	Validate(d Definition, value string) error
}

// Sensitive is implemented by types whose values must not be stored or shown, such as
// secrets. Their values are redacted in run metadata.
type Sensitive interface {
	Sensitive() bool
}

var (
	mu       sync.RWMutex
	registry = map[string]Type{}
)

// Register adds a type. It panics if the ID is already taken, which is a programming error.
func Register(t Type) {
	mu.Lock()
	defer mu.Unlock()
	if _, dup := registry[t.ID()]; dup {
		panic("params: type registered twice: " + t.ID())
	}
	registry[t.ID()] = t
}

// Lookup returns the registered type with the given ID.
func Lookup(id string) (Type, bool) {
	mu.RLock()
	defer mu.RUnlock()
	t, ok := registry[id]
	return t, ok
}

// TypeIDs lists the registered type IDs, sorted.
func TypeIDs() []string {
	mu.RLock()
	defer mu.RUnlock()
	ids := make([]string, 0, len(registry))
	for id := range registry {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// IsSensitive reports whether values of the definition's type must be redacted.
func IsSensitive(d Definition) bool {
	t, ok := Lookup(d.Type)
	if !ok {
		return false
	}
	s, ok := t.(Sensitive)
	return ok && s.Sensitive()
}

var nameRE = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)

// reserved holds names admingui sets itself or that would break the task shell.
var reserved = []string{
	"PROJDIR", "PROJ_ARTIFACT_DIR", "PROJ_CACHE_DIR",
	"TRACEPARENT", "OTEL_SERVICE_NAME", "OTEL_RESOURCE_ATTRIBUTES",
	"HOME", "PATH", "SHELL", "PWD", "OLDPWD", "IFS", "BASH_ENV", "ENV",
}

// ReservedName reports why name cannot be set by a task or parameter, or "" if it can.
func ReservedName(name string) string {
	switch {
	case slices.Contains(reserved, name):
		return name + " is set by admingui or the shell"
	case strings.HasPrefix(name, "ADMINGUI_"), strings.HasPrefix(name, "__AG_"):
		return "names starting with " + strings.SplitAfter(name, "_")[0] + " are reserved for admingui"
	}
	return ""
}

// Check validates a definition: its name, type, pattern and default.
func Check(d Definition) error {
	if !nameRE.MatchString(d.Name) {
		return fmt.Errorf("name %q must be an upper-case environment variable name ([A-Z_][A-Z0-9_]*)", d.Name)
	}
	if why := ReservedName(d.Name); why != "" {
		return fmt.Errorf("name %s cannot be used: %s", d.Name, why)
	}
	t, ok := Lookup(d.Type)
	if !ok {
		return fmt.Errorf("unknown type %q (known: %s)", d.Type, strings.Join(TypeIDs(), ", "))
	}
	if d.Pattern != "" {
		if _, err := regexp.Compile(d.Pattern); err != nil {
			return fmt.Errorf("pattern: %w", err)
		}
	}
	if err := t.CheckDefinition(d); err != nil {
		return err
	}
	if d.HasDefault && d.Default != "" {
		if err := Validate(d, d.Default); err != nil {
			return fmt.Errorf("default: %w", err)
		}
	}
	return nil
}

// Validate checks a value against the definition. An empty value is valid unless the
// parameter is required.
func Validate(d Definition, value string) error {
	if value == "" {
		if d.Required {
			return errors.New("a value is required")
		}
		return nil
	}
	t, ok := Lookup(d.Type)
	if !ok {
		return fmt.Errorf("unknown type %q", d.Type)
	}
	if d.Pattern != "" {
		re, err := regexp.Compile(d.Pattern)
		if err != nil {
			return fmt.Errorf("pattern: %w", err)
		}
		if !re.MatchString(value) {
			return fmt.Errorf("%q does not match %s", redact(d, value), d.Pattern)
		}
	}
	return t.Validate(d, value)
}

func redact(d Definition, value string) string {
	if IsSensitive(d) {
		return "(hidden)"
	}
	return value
}

// Value is a resolved parameter.
type Value struct {
	Name      string
	Value     string
	Sensitive bool
}

// ValueError reports problems with the supplied values, per parameter name.
type ValueError struct {
	Problems map[string]string // parameter name -> problem
}

func (e *ValueError) Error() string {
	names := make([]string, 0, len(e.Problems))
	for n := range e.Problems {
		names = append(names, n)
	}
	sort.Strings(names)
	parts := make([]string, len(names))
	for i, n := range names {
		parts[i] = n + ": " + e.Problems[n]
	}
	return "invalid parameters: " + strings.Join(parts, "; ")
}

// Resolve applies defaults to the supplied values and validates them. The result is in
// definition order. Values for unknown parameters are an error.
func Resolve(defs []Definition, supplied map[string]string) ([]Value, error) {
	problems := map[string]string{}
	known := map[string]bool{}
	out := make([]Value, 0, len(defs))
	for _, d := range defs {
		known[d.Name] = true
		v, ok := supplied[d.Name]
		if !ok {
			v = d.Default
		}
		if err := Validate(d, v); err != nil {
			problems[d.Name] = err.Error()
			continue
		}
		out = append(out, Value{Name: d.Name, Value: v, Sensitive: IsSensitive(d)})
	}
	for name := range supplied {
		if !known[name] {
			problems[name] = "unknown parameter"
		}
	}
	if len(problems) > 0 {
		return nil, &ValueError{Problems: problems}
	}
	return out, nil
}
