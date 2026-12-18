package bashenv

import (
	"fmt"
	"strings"
)

// command is a simple command: words between control operators.
type command struct {
	words      []word
	line       int
	depth      int  // block nesting depth at its first word
	inFunction bool // inside a function body
}

// Block types on the parser stack.
const (
	blockFunction = "function"
	blockCase     = "case"
	blockParen    = "("
)

var (
	blockOpeners = map[string]bool{"if": true, "case": true, "for": true, "select": true, "while": true, "until": true, "{": true}
	blockClosers = map[string]bool{"fi": true, "esac": true, "done": true, "}": true}
	// Reserved words after which the next word is again in command position.
	commandPrefixes = map[string]bool{"then": true, "do": true, "else": true, "elif": true, "!": true, "time": true}
)

// parser turns tokens into simple commands and tracks block nesting. It recognises just
// enough shell grammar to tell top-level commands from commands inside blocks; it does
// not validate the script.
type parser struct {
	lex  lexer
	eval *evaluator

	stack           []string
	cur             command
	atStart         bool // next word is in command position
	condLine        int  // line of the && or || that makes the rest of this list conditional
	inPipe          bool // current command follows a |
	lastOp          string
	expectFuncName  bool
	pendingFunction bool // the next { opens a function body
}

func (p *parser) run() error {
	p.atStart = true
	for !p.eval.stopped {
		t, err := p.lex.next()
		if err != nil {
			return err
		}
		switch t.kind {
		case tokEOF:
			p.finish("")
			if len(p.stack) > 0 {
				p.eval.warnf(t.line, "unclosed %q block at end of file", p.stack[len(p.stack)-1])
			}
			return nil
		case tokRedirect:
			// Redirections do not change what a command assigns.
		case tokWord:
			p.word(t)
		case tokOp:
			p.operator(t)
		}
		if t.kind != tokRedirect {
			p.lastOp = t.op
		}
	}
	return nil
}

func (p *parser) top() string {
	if len(p.stack) == 0 {
		return ""
	}
	return p.stack[len(p.stack)-1]
}

// push opens a block. A pending function definition (after "NAME ()" or "function NAME")
// survives the "( )" and turns the next "{" into a function body.
func (p *parser) push(block string) {
	switch {
	case block == "{" && p.pendingFunction:
		block = blockFunction
		p.pendingFunction = false
	case block != blockParen:
		p.pendingFunction = false
	}
	p.stack = append(p.stack, block)
}

func (p *parser) pop(line int, closer string) {
	if len(p.stack) == 0 {
		p.eval.warnf(line, "unexpected %q", closer)
		return
	}
	p.stack = p.stack[:len(p.stack)-1]
}

func (p *parser) word(t token) {
	if p.expectFuncName { // function NAME [()] { … }
		p.expectFuncName = false
		p.pendingFunction = true
		p.atStart = true
		return
	}
	if p.atStart {
		if rw, ok := reservedWord(t.word); ok {
			switch {
			case blockOpeners[rw]:
				p.finish("")
				p.push(rw)
				// After for/case/select come words that are not commands.
				p.atStart = rw != "for" && rw != "case" && rw != "select"
				return
			case blockClosers[rw]:
				p.finish("")
				p.pop(t.line, rw)
				p.atStart = false
				return
			case commandPrefixes[rw]:
				p.finish("")
				return
			case rw == "function":
				p.expectFuncName = true
				return
			}
		}
	}
	if len(p.cur.words) == 0 {
		p.cur.line = t.line
		p.cur.depth = len(p.stack)
		for _, b := range p.stack {
			if b == blockFunction {
				p.cur.inFunction = true
			}
		}
	}
	p.cur.words = append(p.cur.words, t.word)
	p.atStart = false
}

func (p *parser) operator(t token) {
	switch t.op {
	case "\n":
		// A newline after &&, || or | continues the list.
		if p.lastOp == "&&" || p.lastOp == "||" || p.lastOp == "|" || p.lastOp == "|&" {
			return
		}
		fallthrough
	case ";", ";;", ";&", ";;&":
		p.finish(t.op)
		p.condLine, p.inPipe = 0, false
		p.atStart = true
	case "&":
		p.finish(t.op)
		p.condLine, p.inPipe = 0, false
		p.atStart = true
	case "&&", "||":
		p.finish(t.op)
		if p.condLine == 0 {
			p.condLine = t.line
		}
		p.inPipe = false
		p.atStart = true
	case "|", "|&":
		p.finish(t.op)
		p.inPipe = true
		p.atStart = true
	case "(":
		switch {
		case p.top() == blockCase:
			p.cur = command{} // optional ( before a case pattern
		case len(p.cur.words) > 0: // NAME ( ) — a function definition
			p.cur = command{}
			p.pendingFunction = true
			p.push(blockParen)
		default: // subshell or (( … ))
			p.push(blockParen)
		}
		p.atStart = true
	case ")":
		if p.top() == blockCase {
			p.cur = command{} // end of a case pattern
		} else {
			p.finish(t.op)
			p.pop(t.line, ")")
		}
		p.atStart = true
	}
}

// finish hands the current command to the evaluator. sep is the operator that ended it.
func (p *parser) finish(sep string) {
	c := p.cur
	p.cur = command{}
	if len(c.words) == 0 || p.eval.stopped {
		return
	}
	var ctx execContext
	switch {
	case c.depth > 0:
		what := "inside a block"
		if c.inFunction {
			what = "inside a function"
		}
		ctx = execContext{kind: ctxConditional, reason: fmt.Sprintf("assigned %s (line %d)", what, c.line), inFunction: c.inFunction, inBlock: true}
	case sep == "|" || sep == "|&" || sep == "&" || p.inPipe:
		ctx = execContext{kind: ctxNoEffect}
	case p.condLine > 0:
		ctx = execContext{kind: ctxConditional, reason: fmt.Sprintf("assigned conditionally after && or || (line %d)", p.condLine)}
	case p.eval.condReturnLine > 0:
		ctx = execContext{kind: ctxConditional, reason: fmt.Sprintf("assigned after a conditional return or exit (line %d)", p.eval.condReturnLine)}
	}
	p.eval.exec(c, ctx)
}

// reservedWord returns the word's text if it is an unquoted literal.
func reservedWord(w word) (string, bool) {
	if len(w.parts) != 1 || w.parts[0].kind != partLit || w.parts[0].quoted {
		return "", false
	}
	switch s := w.parts[0].text; s {
	case "if", "then", "else", "elif", "fi", "case", "esac", "for", "select", "while", "until",
		"do", "done", "{", "}", "!", "time", "function":
		return s, true
	}
	return "", false
}

// literal returns the text of a word made only of literal parts.
func literal(w word) (string, bool) {
	var sb strings.Builder
	for _, p := range w.parts {
		if p.kind != partLit {
			return "", false
		}
		sb.WriteString(p.text)
	}
	return sb.String(), true
}
