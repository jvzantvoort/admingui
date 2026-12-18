package bashenv

import (
	"fmt"
	"strings"
)

type ctxKind int

const (
	ctxNormal      ctxKind = iota // runs unconditionally in the sourcing shell
	ctxConditional                // may or may not run: assignments become unresolved
	ctxNoEffect                   // runs in a subshell (pipeline, background)
)

type execContext struct {
	kind       ctxKind
	reason     string // why a conditional assignment is unresolved
	inBlock    bool
	inFunction bool
}

// tildeMode controls where ~ is expanded.
type tildeMode int

const (
	tildeStart  tildeMode = iota // only at the start of the word
	tildeAssign                  // at the start and after each unquoted ':' (assignment values)
)

type evaluator struct {
	vars           map[string]Var
	readonly       map[string]int // readonlyYes or readonlyMaybe
	warnings       []Warning
	stopped        bool // an unconditional return/exit ended the sourcing
	condReturnLine int  // line of the first conditional return/exit, 0 if none
}

func (e *evaluator) warnf(line int, format string, args ...any) {
	e.warnings = append(e.warnings, Warning{Line: line, Msg: fmt.Sprintf(format, args...)})
}

const (
	readonlyYes   = 1 // made readonly unconditionally: assignments fail
	readonlyMaybe = 2 // made readonly conditionally: assignments may fail
)

// writable reports whether name may be changed. Bash refuses to change a readonly
// variable, prints an error and carries on with the file.
func (e *evaluator) writable(name string, line int) bool {
	switch e.readonly[name] {
	case readonlyYes:
		e.warnf(line, "%s is readonly: this assignment fails", name)
		return false
	case readonlyMaybe:
		e.vars[name] = Var{Name: name, Line: line, Reason: fmt.Sprintf("assigned while %s may be readonly (line %d)", name, line)}
		return false
	}
	return true
}

func (e *evaluator) setResolved(name, value string, line int) {
	if e.writable(name, line) {
		e.vars[name] = Var{Name: name, Value: value, Resolved: true, Line: line}
	}
}

func (e *evaluator) setUnresolved(name string, line int, reason string) {
	if e.readonly[name] == readonlyYes {
		return // a conditional or unknown assignment to a readonly variable fails too
	}
	if e.writable(name, line) {
		e.vars[name] = Var{Name: name, Line: line, Reason: reason}
	}
}

func (e *evaluator) markReadonly(name string, ctx execContext) {
	if ctx.kind == ctxConditional {
		if e.readonly[name] != readonlyYes {
			e.readonly[name] = readonlyMaybe
		}
		return
	}
	e.readonly[name] = readonlyYes
}

func (e *evaluator) exec(c command, ctx execContext) {
	if ctx.kind == ctxNoEffect {
		return
	}
	n := 0
	for n < len(c.words) && isAssignment(c.words[n]) {
		n++
	}
	if n == len(c.words) {
		for _, w := range c.words {
			e.assignWord(w, ctx, c.line)
		}
		return
	}
	// Assignments before a command name only set that command's environment.
	name, _ := literal(c.words[n])
	args := c.words[n+1:]
	switch name {
	case "export", "readonly", "declare", "typeset":
		e.declare(name, args, ctx, c.line)
	case "local":
		if ctx.inFunction {
			e.declare(name, args, ctx, c.line)
		}
	case "unset":
		e.unset(args, ctx, c.line)
	case "source", ".":
		target := "a file"
		if len(args) > 0 {
			if s, ok := literal(args[0]); ok {
				target = s
			}
		}
		e.warnf(c.line, "%s %s is not followed: variables set there are not known here", name, target)
	case "eval":
		e.warnf(c.line, "eval is not evaluated: variables set by it are not known here")
	case "return", "exit":
		switch {
		case ctx.inFunction:
		case ctx.kind == ctxNormal:
			e.stopped = true
			e.warnf(c.line, "%s at top level: the rest of the file is never sourced", name)
		case e.condReturnLine == 0:
			e.condReturnLine = c.line
		}
	default:
		// Arguments of other commands matter only for ${NAME:=word} side effects.
		for _, w := range c.words[n:] {
			e.expand(w.parts, tildeStart, ctx, c.line)
		}
	}
}

// declare handles export, readonly, declare, typeset and local.
func (e *evaluator) declare(builtin string, args []word, ctx execContext, line int) {
	var flags string
	i := 0
	for ; i < len(args); i++ {
		s, ok := literal(args[i])
		if !ok || len(s) < 2 || (s[0] != '-' && s[0] != '+') {
			break
		}
		if s == "--" {
			i++
			break
		}
		if s[0] == '-' {
			flags += s[1:]
		}
	}
	if strings.ContainsAny(flags, "fFp") {
		return // functions or printing; no assignments
	}
	var unsupportedFlags string
	if builtin != "export" {
		for _, f := range "aAilun" {
			if strings.ContainsRune(flags, f) {
				unsupportedFlags += string(f)
			}
		}
	}
	// All arguments are expanded before the builtin runs, so in "export A=1 B=$A" the
	// value of B uses the old A.
	type pending struct {
		name      string
		appendMod bool
		value     string
		ok        bool
		reason    string
	}
	var todo []pending
	for _, a := range args[i:] {
		name, appendMode, value, ok := splitAssignment(a)
		if !ok {
			if elem, isElem := arrayElementName(a); isElem {
				todo = append(todo, pending{name: elem, reason: fmt.Sprintf("array element assignment (line %d)", line)})
				continue
			}
			// A quoted "NAME=value" is still an assignment after expansion.
			s, resolved, _ := e.expand(a.parts, tildeStart, ctx, line)
			if k := strings.IndexByte(s, '='); resolved && k > 0 && isName(s[:k]) {
				todo = append(todo, pending{name: s[:k], value: s[k+1:], ok: true})
			}
			continue // a bare NAME only changes attributes
		}
		v, vok, reason := e.expand(value, tildeAssign, ctx, line)
		switch {
		case unsupportedFlags != "":
			todo = append(todo, pending{name: name, reason: fmt.Sprintf("%s -%s cannot be evaluated statically (line %d)", builtin, unsupportedFlags, line)})
		case !vok:
			todo = append(todo, pending{name: name, reason: fmt.Sprintf("%s (line %d)", reason, line)})
		default:
			todo = append(todo, pending{name: name, appendMod: appendMode, value: v, ok: true})
		}
	}
	if builtin == "readonly" || strings.ContainsRune(flags, 'r') {
		defer func() {
			for _, a := range args[i:] {
				if name, _, _, ok := splitAssignment(a); ok {
					e.markReadonly(name, ctx)
				} else if s, ok := literal(a); ok && isName(s) {
					e.markReadonly(s, ctx)
				}
			}
		}()
	}
	for _, t := range todo {
		switch {
		case ctx.kind == ctxConditional:
			e.setUnresolved(t.name, line, ctx.reason)
		case !t.ok:
			e.setUnresolved(t.name, line, t.reason)
		default:
			e.setValue(t.name, t.appendMod, t.value, line)
		}
	}
}

func (e *evaluator) unset(args []word, ctx execContext, line int) {
	for _, a := range args {
		s, ok := literal(a)
		switch {
		case !ok:
		case s == "-f" || s == "-fv" || s == "-vf":
			return
		case strings.HasPrefix(s, "-"):
		case !isName(s):
		case ctx.kind == ctxConditional:
			e.setUnresolved(s, line, strings.Replace(ctx.reason, "assigned", "unset", 1))
		case e.writable(s, line):
			delete(e.vars, s)
		}
	}
}

func (e *evaluator) assignWord(w word, ctx execContext, line int) {
	if elem, ok := arrayElementName(w); ok {
		e.setUnresolved(elem, line, fmt.Sprintf("array element assignment (line %d)", line))
		return
	}
	name, appendMode, value, _ := splitAssignment(w)
	e.assign(name, appendMode, value, ctx, line)
}

func (e *evaluator) assign(name string, appendMode bool, value []part, ctx execContext, line int) {
	v, ok, reason := e.expand(value, tildeAssign, ctx, line)
	switch {
	case ctx.kind == ctxConditional:
		e.setUnresolved(name, line, ctx.reason)
	case !ok:
		e.setUnresolved(name, line, fmt.Sprintf("%s (line %d)", reason, line))
	default:
		e.setValue(name, appendMode, v, line)
	}
}

// setValue sets or, for NAME+=value, appends a known value.
func (e *evaluator) setValue(name string, appendMode bool, v string, line int) {
	old, set := e.vars[name]
	switch {
	case !appendMode || !set:
		e.setResolved(name, v, line)
	case !old.Resolved:
		e.setUnresolved(name, line, fmt.Sprintf("appends to %s, which is unresolved: %s", name, old.Reason))
	default:
		e.setResolved(name, old.Value+v, line)
	}
}

// expand evaluates a word without field splitting or globbing, as bash does for
// assignment values. It evaluates every part, so ${NAME:=word} side effects happen even
// when another part cannot be evaluated. ok is false if the result is not known.
func (e *evaluator) expand(parts []part, mode tildeMode, ctx execContext, line int) (value string, ok bool, reason string) {
	var sb strings.Builder
	ok = true
	fail := func(r string) {
		if ok {
			ok, reason = false, r
		}
	}
	tildeOK := true // a ~ here starts a tilde prefix
	for i, p := range parts {
		switch p.kind {
		case partLit:
			if p.quoted {
				sb.WriteString(p.text)
				tildeOK = false
				continue
			}
			text := p.text
			for j := 0; j < len(text); {
				if tildeOK && text[j] == '~' {
					k := j + 1
					for k < len(text) && text[k] != '/' && !(mode == tildeAssign && text[k] == ':') {
						k++
					}
					tildeOK = false
					// A tilde prefix that runs into quotes or an expansion is not expanded.
					if k == len(text) && i+1 < len(parts) {
						sb.WriteString(text[j:k])
						j = k
						continue
					}
					if prefix := text[j+1 : k]; prefix != "" {
						fail(fmt.Sprintf("tilde expansion ~%s cannot be evaluated statically", prefix))
					} else if home, set := e.vars["HOME"]; !set {
						fail("uses ~ while HOME is unset")
					} else if !home.Resolved {
						fail("uses ~, but HOME is unresolved: " + home.Reason)
					} else {
						sb.WriteString(home.Value)
					}
					j = k
					continue
				}
				sb.WriteByte(text[j])
				tildeOK = mode == tildeAssign && text[j] == ':'
				j++
			}
		case partParam:
			v, pok, r := e.expandParam(p, ctx, line)
			if !pok {
				fail(r)
			}
			sb.WriteString(v)
			tildeOK = false
		case partUnsupported:
			fail(p.text + " cannot be evaluated statically")
			tildeOK = false
		}
	}
	if !ok {
		return "", false, reason
	}
	return sb.String(), true, ""
}

func (e *evaluator) expandParam(p part, ctx execContext, line int) (string, bool, string) {
	v, set := e.vars[p.text]
	if set && !v.Resolved {
		return "", false, fmt.Sprintf("uses $%s, which is unresolved: %s", p.text, v.Reason)
	}
	var use bool // whether the word after the operator is used
	switch p.op {
	case "":
		return v.Value, true, ""
	case "-", "=", "?":
		use = !set
	case ":-", ":=", ":?":
		use = v.Value == ""
	case "+":
		use = set
	case ":+":
		use = v.Value != ""
	}
	switch p.op {
	case "-", ":-":
		if use {
			return e.expand(p.arg, tildeStart, ctx, line)
		}
		return v.Value, true, ""
	case "+", ":+":
		if use {
			return e.expand(p.arg, tildeStart, ctx, line)
		}
		return "", true, ""
	case "?", ":?":
		if use {
			return "", false, fmt.Sprintf("${%s%s…} aborts sourcing when %s is unset or empty", p.text, p.op, p.text)
		}
		return v.Value, true, ""
	default: // "=", ":="
		if !use {
			return v.Value, true, ""
		}
		val, ok, reason := e.expand(p.arg, tildeStart, ctx, line)
		switch {
		case ctx.kind == ctxConditional:
			e.setUnresolved(p.text, line, ctx.reason)
		case ok:
			e.setResolved(p.text, val, line)
		default:
			e.setUnresolved(p.text, line, fmt.Sprintf("%s (line %d)", reason, line))
		}
		return val, ok, reason
	}
}

// splitAssignment splits NAME=value or NAME+=value. The name must be unquoted.
func splitAssignment(w word) (name string, appendMode bool, value []part, ok bool) {
	if len(w.parts) == 0 || w.parts[0].kind != partLit || w.parts[0].quoted {
		return "", false, nil, false
	}
	first := w.parts[0].text
	i := strings.IndexByte(first, '=')
	if i <= 0 {
		return "", false, nil, false
	}
	name = first[:i]
	if strings.HasSuffix(name, "+") {
		appendMode, name = true, name[:len(name)-1]
	}
	if !isName(name) {
		return "", false, nil, false
	}
	if rest := first[i+1:]; rest != "" {
		value = append(value, part{kind: partLit, text: rest})
	}
	return name, appendMode, append(value, w.parts[1:]...), true
}

// arrayElementName recognises NAME[subscript]=value and returns NAME.
func arrayElementName(w word) (string, bool) {
	if len(w.parts) == 0 || w.parts[0].kind != partLit || w.parts[0].quoted {
		return "", false
	}
	first := w.parts[0].text
	open := strings.IndexByte(first, '[')
	if open <= 0 || !isName(first[:open]) {
		return "", false
	}
	closeEq := strings.Index(first[open:], "]=")
	closeAppend := strings.Index(first[open:], "]+=")
	if closeEq < 0 && closeAppend < 0 {
		return "", false
	}
	return first[:open], true
}

func isAssignment(w word) bool {
	if _, _, _, ok := splitAssignment(w); ok {
		return true
	}
	_, ok := arrayElementName(w)
	return ok
}
