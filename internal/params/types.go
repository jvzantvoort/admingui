package params

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Built-in type IDs.
const (
	TypeString = "string"
	TypeInt    = "int"
	TypeBool   = "bool"
	TypeChoice = "choice"
	TypePath   = "path"
	TypeSecret = "secret"
)

func init() {
	Register(stringType{TypeString})
	Register(stringType{TypePath}) // the UI offers a file chooser; the value is not checked
	Register(secretType{})
	Register(intType{})
	Register(boolType{})
	Register(choiceType{})
}

type stringType struct{ id string }

func (t stringType) ID() string                       { return t.id }
func (stringType) CheckDefinition(d Definition) error { return noChoices(d) }
func (stringType) Validate(Definition, string) error  { return nil }

type secretType struct{ stringType }

func (secretType) ID() string      { return TypeSecret }
func (secretType) Sensitive() bool { return true }

type intType struct{}

func (intType) ID() string                         { return TypeInt }
func (intType) CheckDefinition(d Definition) error { return noChoices(d) }
func (intType) Validate(_ Definition, v string) error {
	if _, err := strconv.ParseInt(v, 10, 64); err != nil {
		return fmt.Errorf("%q is not a whole number", v)
	}
	return nil
}

type boolType struct{}

func (boolType) ID() string { return TypeBool }
func (boolType) CheckDefinition(d Definition) error {
	if d.Pattern != "" {
		return errors.New("a bool parameter cannot have a pattern")
	}
	return noChoices(d)
}
func (boolType) Validate(_ Definition, v string) error {
	if v != "true" && v != "false" {
		return fmt.Errorf("%q must be true or false", v)
	}
	return nil
}

type choiceType struct{}

func (choiceType) ID() string { return TypeChoice }
func (choiceType) CheckDefinition(d Definition) error {
	if len(d.Choices) == 0 {
		return errors.New("a choice parameter needs choices")
	}
	seen := map[string]bool{}
	for _, c := range d.Choices {
		if c == "" {
			return errors.New("choices cannot be empty strings")
		}
		if seen[c] {
			return fmt.Errorf("choice %q is listed twice", c)
		}
		seen[c] = true
	}
	return nil
}
func (choiceType) Validate(d Definition, v string) error {
	if slices.Contains(d.Choices, v) {
		return nil
	}
	return fmt.Errorf("%q is not one of %s", v, strings.Join(d.Choices, ", "))
}

func noChoices(d Definition) error {
	if len(d.Choices) > 0 {
		return fmt.Errorf("choices are only allowed for type %s", TypeChoice)
	}
	return nil
}
