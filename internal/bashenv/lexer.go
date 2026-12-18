package bashenv

import (
	"fmt"
	"strings"
)

// partKind classifies a piece of a shell word.
type partKind int

const (
	partLit         partKind = iota // literal text
	partParam                       // $NAME or ${NAME[op word]}
	partUnsupported                 // anything that cannot be evaluated statically
)

// part is one piece of a shell word, after quote removal.
type part struct {
	kind   partKind
	text   string // literal text, parameter name, or description of an unsupported construct
	quoted bool   // literal came from quotes or a backslash escape (no tilde expansion)
	op     string // parameter operator: "", "-", ":-", "=", ":=", "+", ":+", "?", ":?"
	arg    []part // the word after a parameter operator
}

type word struct {
	parts []part
	line  int
}

type tokenKind int

const (
	tokWord     tokenKind = iota
	tokOp                 // control operator, including "\n"
	tokRedirect           // redirection operator; word holds its target
	tokEOF
)

type token struct {
	kind tokenKind
	op   string
	word word
	line int
}

// SyntaxError reports input the lexer cannot tokenize, such as an unterminated quote.
type SyntaxError struct {
	Line int
	Msg  string
}

func (e *SyntaxError) Error() string { return fmt.Sprintf("line %d: %s", e.Line, e.Msg) }

type heredoc struct {
	delim     string
	stripTabs bool
	line      int
}

type lexer struct {
	src      string
	pos      int
	line     int
	heredocs []heredoc
	warnings []Warning
}

// Operators, longest first so that prefixes match last.
var operators = []string{
	"&>>", ";;&", "<<<", "<<-",
	";;", ";&", "&&", "||", "|&", "&>", "<<", "<>", "<&", ">&", ">>", ">|",
	";", "|", "&", "(", ")", "<", ">",
}

func isRedirect(op string) bool {
	return strings.ContainsAny(op[:1], "<>") || strings.HasPrefix(op, "&>")
}

func (l *lexer) errorf(format string, args ...any) error {
	return &SyntaxError{Line: l.line, Msg: fmt.Sprintf(format, args...)}
}

func (l *lexer) peek(off int) byte {
	if l.pos+off < len(l.src) {
		return l.src[l.pos+off]
	}
	return 0
}

func (l *lexer) eof() bool { return l.pos >= len(l.src) }

// advance consumes one byte, counting lines.
func (l *lexer) advance() byte {
	c := l.src[l.pos]
	l.pos++
	if c == '\n' {
		l.line++
	}
	return c
}

func (l *lexer) skipBlanks() {
	for !l.eof() {
		switch c := l.peek(0); {
		case c == ' ' || c == '\t':
			l.pos++
		case c == '\\' && l.peek(1) == '\n':
			l.pos += 2
			l.line++
		default:
			return
		}
	}
}

func (l *lexer) next() (token, error) {
	l.skipBlanks()
	if l.peek(0) == '#' {
		for !l.eof() && l.peek(0) != '\n' {
			l.pos++
		}
	}
	line := l.line
	if l.eof() {
		return token{kind: tokEOF, line: line}, nil
	}
	if l.peek(0) == '\n' {
		l.advance()
		l.readHeredocs()
		return token{kind: tokOp, op: "\n", line: line}, nil
	}
	// A file descriptor number directly before a redirection, as in 2>&1.
	digits := 0
	for c := l.peek(digits); c >= '0' && c <= '9'; c = l.peek(digits) {
		digits++
	}
	if digits > 0 && (l.peek(digits) == '<' || l.peek(digits) == '>') {
		l.pos += digits
	}
	// Process substitution <(…) / >(…) is a word, not a redirection.
	if c := l.peek(0); (c == '<' || c == '>') && l.peek(1) == '(' {
		w, err := l.readWord()
		return token{kind: tokWord, word: w, line: line}, err
	}
	for _, op := range operators {
		if strings.HasPrefix(l.src[l.pos:], op) {
			l.pos += len(op)
			if !isRedirect(op) {
				return token{kind: tokOp, op: op, line: line}, nil
			}
			return l.readRedirect(op, line)
		}
	}
	w, err := l.readWord()
	return token{kind: tokWord, word: w, line: line}, err
}

func (l *lexer) readRedirect(op string, line int) (token, error) {
	l.skipBlanks()
	if l.eof() || strings.IndexByte(" \t\n;&|<>()", l.peek(0)) >= 0 {
		return token{}, l.errorf("missing target after %q", op)
	}
	target, err := l.readWord()
	if err != nil {
		return token{}, err
	}
	if op == "<<" || op == "<<-" {
		var delim strings.Builder
		for _, p := range target.parts {
			delim.WriteString(p.text)
		}
		l.heredocs = append(l.heredocs, heredoc{delim: delim.String(), stripTabs: op == "<<-", line: line})
	}
	return token{kind: tokRedirect, op: op, word: target, line: line}, nil
}

// readHeredocs skips the bodies of here-documents started on the line just ended. Like
// bash, an unterminated here-document runs to the end of the file, with a warning.
func (l *lexer) readHeredocs() {
	for _, h := range l.heredocs {
		for {
			if l.eof() {
				l.warnings = append(l.warnings, Warning{Line: h.line,
					Msg: fmt.Sprintf("here-document delimited by %q runs to the end of the file", h.delim)})
				break
			}
			end := strings.IndexByte(l.src[l.pos:], '\n')
			var text string
			if end < 0 {
				text, l.pos = l.src[l.pos:], len(l.src)
			} else {
				text = l.src[l.pos : l.pos+end]
				l.pos += end + 1
				l.line++
			}
			if h.stripTabs {
				text = strings.TrimLeft(text, "\t")
			}
			if text == h.delim {
				break
			}
		}
	}
	l.heredocs = l.heredocs[:0]
}

// wordBuilder collects parts and merges adjacent literals.
type wordBuilder struct{ parts []part }

func (b *wordBuilder) lit(s string, quoted bool) {
	if n := len(b.parts); n > 0 && b.parts[n-1].kind == partLit && b.parts[n-1].quoted == quoted {
		b.parts[n-1].text += s
		return
	}
	b.parts = append(b.parts, part{kind: partLit, text: s, quoted: quoted})
}

func (b *wordBuilder) add(ps ...part) {
	for _, p := range ps {
		if p.kind == partLit {
			b.lit(p.text, p.quoted)
		} else {
			b.parts = append(b.parts, p)
		}
	}
}

func unsupported(desc string) part { return part{kind: partUnsupported, text: desc} }

// isAssignPrefix reports whether the parts so far are exactly NAME= or NAME+=.
func isAssignPrefix(parts []part) bool {
	if len(parts) != 1 || parts[0].kind != partLit || parts[0].quoted {
		return false
	}
	s := strings.TrimSuffix(strings.TrimSuffix(parts[0].text, "="), "+")
	return len(s) < len(parts[0].text) && strings.HasSuffix(parts[0].text, "=") && isName(s)
}

func (l *lexer) readWord() (word, error) {
	w := word{line: l.line}
	var b wordBuilder
	for !l.eof() {
		c := l.peek(0)
		switch {
		case (c == '<' || c == '>') && l.peek(1) == '(' && len(b.parts) == 0:
			l.pos++
			if err := l.skipParens(); err != nil {
				return w, err
			}
			b.add(unsupported("process substitution"))
		case c == '(' && isAssignPrefix(b.parts):
			if err := l.skipParens(); err != nil {
				return w, err
			}
			b.add(unsupported("array assignment"))
		case strings.IndexByte(" \t\n;&|<>()", c) >= 0:
			w.parts = b.parts
			return w, nil
		case c == '\'':
			l.pos++
			s, err := l.readSingle()
			if err != nil {
				return w, err
			}
			b.lit(s, true)
		case c == '"':
			l.pos++
			ps, err := l.readDouble()
			if err != nil {
				return w, err
			}
			b.lit("", true) // "" is still a (quoted, empty) word
			b.add(ps...)
		case c == '\\':
			switch n := l.peek(1); {
			case n == '\n':
				l.pos += 2
				l.line++
			case l.pos+1 >= len(l.src):
				l.pos++
				b.lit("\\", false)
			default:
				l.pos += 2
				b.lit(string(n), true)
			}
		case c == '$':
			p, err := l.readDollar(false)
			if err != nil {
				return w, err
			}
			b.add(p...)
		case c == '`':
			if err := l.skipBacktick(); err != nil {
				return w, err
			}
			b.add(unsupported("command substitution `…`"))
		default:
			b.lit(string(l.advance()), false)
		}
	}
	w.parts = b.parts
	return w, nil
}

func (l *lexer) readSingle() (string, error) {
	start, line := l.pos, l.line
	for !l.eof() {
		if l.advance() == '\'' {
			return l.src[start : l.pos-1], nil
		}
	}
	return "", &SyntaxError{Line: line, Msg: "unterminated single quote"}
}

// readDouble reads the rest of a "…" string; the opening quote is consumed.
func (l *lexer) readDouble() ([]part, error) {
	var b wordBuilder
	line := l.line
	for !l.eof() {
		switch c := l.peek(0); c {
		case '"':
			l.pos++
			return b.parts, nil
		case '\\':
			switch n := l.peek(1); {
			case n == '\n':
				l.pos += 2
				l.line++
			case n != 0 && strings.IndexByte("$`\"\\", n) >= 0:
				l.pos += 2
				b.lit(string(n), true)
			default:
				l.pos++
				b.lit("\\", true)
			}
		case '$':
			p, err := l.readDollar(true)
			if err != nil {
				return nil, err
			}
			b.add(p...)
		case '`':
			if err := l.skipBacktick(); err != nil {
				return nil, err
			}
			b.add(unsupported("command substitution `…`"))
		default:
			b.lit(string(l.advance()), true)
		}
	}
	return nil, &SyntaxError{Line: line, Msg: "unterminated double quote"}
}

// readDollar reads an expansion starting at '$'.
func (l *lexer) readDollar(quoted bool) ([]part, error) {
	l.pos++ // '$'
	c := l.peek(0)
	switch {
	case c == '\'' && !quoted:
		l.pos++
		return l.readANSIC()
	case c == '"' && !quoted:
		l.pos++
		return l.readDouble()
	case c == '(':
		desc := "command substitution $(…)"
		if l.peek(1) == '(' {
			desc = "arithmetic expansion $((…))"
		}
		if err := l.skipParens(); err != nil {
			return nil, err
		}
		return []part{unsupported(desc)}, nil
	case c == '{':
		p, err := l.readBrace(quoted)
		return []part{p}, err
	case isNameStart(c):
		start := l.pos
		for isNameChar(l.peek(0)) {
			l.pos++
		}
		return []part{{kind: partParam, text: l.src[start:l.pos]}}, nil
	case c != 0 && (c >= '0' && c <= '9' || strings.IndexByte("@*#?$!-", c) >= 0):
		l.pos++
		return []part{unsupported("special parameter $" + string(c))}, nil
	default:
		return []part{{kind: partLit, text: "$", quoted: quoted}}, nil
	}
}

var ansiEscapes = map[byte]string{
	'a': "\a", 'b': "\b", 'e': "\x1b", 'E': "\x1b", 'f': "\f", 'n': "\n", 'r': "\r",
	't': "\t", 'v': "\v", '\\': "\\", '\'': "'", '"': "\"", '?': "?",
}

// readANSIC reads the rest of a $'…' string.
func (l *lexer) readANSIC() ([]part, error) {
	var sb strings.Builder
	line := l.line
	ok := true
	for !l.eof() {
		c := l.advance()
		switch {
		case c == '\'':
			if !ok {
				return []part{unsupported("$'…' escape sequence")}, nil
			}
			return []part{{kind: partLit, text: sb.String(), quoted: true}}, nil
		case c == '\\' && !l.eof():
			n := l.advance()
			if s, found := ansiEscapes[n]; found {
				sb.WriteString(s)
			} else {
				ok = false // octal, hex, unicode and control escapes are not evaluated
			}
		default:
			sb.WriteByte(c)
		}
	}
	return nil, &SyntaxError{Line: line, Msg: "unterminated $'…' string"}
}

// readBrace reads ${…}; l.pos is at '{'.
func (l *lexer) readBrace(quoted bool) (part, error) {
	start := l.pos
	skip := func(desc string) (part, error) {
		l.pos = start
		if err := l.skipBraces(); err != nil {
			return part{}, err
		}
		return unsupported(desc), nil
	}
	l.pos++
	if !isNameStart(l.peek(0)) {
		return skip("parameter expansion ${" + l.excerpt(start+1) + "}")
	}
	nameStart := l.pos
	for isNameChar(l.peek(0)) {
		l.pos++
	}
	p := part{kind: partParam, text: l.src[nameStart:l.pos]}
	c := l.peek(0)
	switch {
	case c == '}':
		l.pos++
		return p, nil
	case c == ':' && l.peek(1) != 0 && strings.IndexByte("-=+?", l.peek(1)) >= 0:
		p.op = l.src[l.pos : l.pos+2]
		l.pos += 2
	case c != 0 && strings.IndexByte("-=+?", c) >= 0:
		p.op = string(c)
		l.pos++
	default:
		return skip("parameter expansion ${" + l.excerpt(start+1) + "}")
	}
	arg, err := l.readBraceArg(quoted)
	p.arg = arg
	return p, err
}

// excerpt returns a short piece of the source from pos, for messages.
func (l *lexer) excerpt(pos int) string {
	end := pos
	for end < len(l.src) && end-pos < 20 && l.src[end] != '}' && l.src[end] != '\n' {
		end++
	}
	return l.src[pos:end]
}

// readBraceArg reads the word after a ${NAME op …} operator, up to the closing brace.
func (l *lexer) readBraceArg(quoted bool) ([]part, error) {
	var b wordBuilder
	line := l.line
	for !l.eof() {
		switch c := l.peek(0); {
		case c == '}':
			l.pos++
			return b.parts, nil
		case c == '\'' && !quoted:
			l.pos++
			s, err := l.readSingle()
			if err != nil {
				return nil, err
			}
			b.lit(s, true)
		case c == '"':
			l.pos++
			ps, err := l.readDouble()
			if err != nil {
				return nil, err
			}
			b.lit("", true)
			b.add(ps...)
		case c == '\\':
			n := l.peek(1)
			switch {
			case n == '\n':
				l.pos += 2
				l.line++
			case n == 0:
				l.pos++
			case !quoted || strings.IndexByte("$`\"\\}", n) >= 0:
				l.pos += 2
				b.lit(string(n), true)
			default:
				l.pos++
				b.lit("\\", true)
			}
		case c == '$':
			ps, err := l.readDollar(quoted)
			if err != nil {
				return nil, err
			}
			b.add(ps...)
		case c == '`':
			if err := l.skipBacktick(); err != nil {
				return nil, err
			}
			b.add(unsupported("command substitution `…`"))
		default:
			b.lit(string(l.advance()), quoted)
		}
	}
	return nil, &SyntaxError{Line: line, Msg: "unterminated ${…}"}
}

// skipParens skips a balanced (…) group; l.pos is at '('.
func (l *lexer) skipParens() error { return l.skipBalanced('(', ')', "unterminated (…)") }

// skipBraces skips a balanced {…} group; l.pos is at '{'.
func (l *lexer) skipBraces() error { return l.skipBalanced('{', '}', "unterminated ${…}") }

func (l *lexer) skipBalanced(open, close byte, msg string) error {
	line := l.line
	depth := 0
	for !l.eof() {
		switch c := l.peek(0); c {
		case open:
			depth++
			l.pos++
		case close:
			depth--
			l.pos++
			if depth == 0 {
				return nil
			}
		case '\'':
			l.pos++
			if _, err := l.readSingle(); err != nil {
				return err
			}
		case '"':
			l.pos++
			if _, err := l.readDouble(); err != nil {
				return err
			}
		case '`':
			if err := l.skipBacktick(); err != nil {
				return err
			}
		case '\\':
			l.advance()
			if !l.eof() {
				l.advance()
			}
		default:
			l.advance()
		}
	}
	return &SyntaxError{Line: line, Msg: msg}
}

// skipBacktick skips a `…` command substitution; l.pos is at the opening backtick.
func (l *lexer) skipBacktick() error {
	line := l.line
	l.pos++
	for !l.eof() {
		switch l.advance() {
		case '`':
			return nil
		case '\\':
			if !l.eof() {
				l.advance()
			}
		}
	}
	return &SyntaxError{Line: line, Msg: "unterminated `…`"}
}

func isNameStart(c byte) bool { return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }
func isNameChar(c byte) bool  { return isNameStart(c) || c >= '0' && c <= '9' }

// IsName reports whether s is a valid shell variable name.
func IsName(s string) bool { return isName(s) }

func isName(s string) bool {
	if s == "" || !isNameStart(s[0]) {
		return false
	}
	for i := 1; i < len(s); i++ {
		if !isNameChar(s[i]) {
			return false
		}
	}
	return true
}
