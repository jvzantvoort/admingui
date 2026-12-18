// Package bashenv evaluates a bash environment file statically: it works out which
// variables the file sets, without running it (docs/DESIGN.md section 4.2).
//
// The file is read top to bottom, starting from an initial environment. Simple top-level
// assignments (NAME=value, export/declare/readonly NAME=value, NAME+=value) are evaluated
// with bash's quoting, parameter expansion (${NAME}, ${NAME:-word}, ${NAME:=word}, …) and
// tilde expansion. Everything else is skipped.
//
// A variable whose value cannot be known without running the file is reported as
// unresolved, with a reason. This happens when it is set by command substitution,
// arithmetic or an array; inside a block, function or subshell; after && or ||; or after
// a conditional return. Values that use an unresolved variable are unresolved too.
//
// Assignments in pipelines and background commands have no effect, as in bash. Files
// pulled in with source or eval are not followed; a Warning says so.
package bashenv

import (
	"cmp"
	"fmt"
	"os"
	"slices"
	"strings"
)

// Var is the static value of one variable.
type Var struct {
	Name     string
	Value    string // empty when not Resolved
	Resolved bool
	Line     int    // line of the last assignment; 0 if inherited from the initial environment
	Reason   string // why the value is not known, when not Resolved
}

// Warning notes something that makes the static view incomplete.
type Warning struct {
	Line int
	Msg  string
}

func (w Warning) String() string { return fmt.Sprintf("line %d: %s", w.Line, w.Msg) }

// Result is the outcome of evaluating an environment file.
type Result struct {
	vars     map[string]Var
	Warnings []Warning
}

// Parse evaluates src, starting from the initial environment. It returns a *SyntaxError
// when src cannot be tokenized, for example because of an unterminated quote.
func Parse(src string, initial map[string]string) (*Result, error) {
	e := &evaluator{vars: make(map[string]Var, len(initial)), readonly: map[string]int{}}
	for k, v := range initial {
		e.vars[k] = Var{Name: k, Value: v, Resolved: true}
	}
	if i := strings.Index(src, "\r\n"); i >= 0 {
		e.warnf(strings.Count(src[:i], "\n")+1, "file has Windows (CRLF) line endings: bash keeps the \\r in values")
	}
	p := &parser{lex: lexer{src: src, line: 1}, eval: e}
	if err := p.run(); err != nil {
		return nil, err
	}
	warnings := append(p.lex.warnings, e.warnings...)
	slices.SortStableFunc(warnings, func(a, b Warning) int { return cmp.Compare(a.Line, b.Line) })
	return &Result{vars: e.vars, Warnings: warnings}, nil
}

// ParseFile reads and evaluates the file at path.
func ParseFile(path string, initial map[string]string) (*Result, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	r, err := Parse(string(b), initial)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return r, nil
}

// Lookup returns the variable; ok is false if it is unset after the file.
func (r *Result) Lookup(name string) (v Var, ok bool) {
	v, ok = r.vars[name]
	return v, ok
}

// Assigned returns the variables the file assigned, ordered by line and name.
func (r *Result) Assigned() []Var {
	var out []Var
	for _, v := range r.vars {
		if v.Line > 0 {
			out = append(out, v)
		}
	}
	slices.SortFunc(out, func(a, b Var) int {
		return cmp.Or(cmp.Compare(a.Line, b.Line), cmp.Compare(a.Name, b.Name))
	})
	return out
}

// EnvironMap converts os.Environ() style "KEY=value" entries into a map.
func EnvironMap(environ []string) map[string]string {
	m := make(map[string]string, len(environ))
	for _, kv := range environ {
		if k, v, ok := strings.Cut(kv, "="); ok {
			m[k] = v
		}
	}
	return m
}
