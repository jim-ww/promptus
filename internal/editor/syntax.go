// SPDX-License-Identifier: GPL-3.0-only

package editor

import "strings"

// parser is a tolerant parser of bash's grammar for highlighting: it never
// fails, and gives every rune a style. Lists, pipelines, compound commands,
// reserved words in command position, case patterns, [[ ]], arithmetic,
// assignments and arrays, redirections, here-documents, quoting and
// expansions, with command substitutions parsed recursively.
type parser struct {
	h        *highlighter
	buf      []rune
	st       []style
	i        int
	heredocs []heredoc // bodies start after the next newline
	cases    []bool    // open case commands: true while reading patterns
	cmd      string    // the current simple command's name
	cdArg    bool      // cd's directory argument seen
}

type heredoc struct {
	delim     string
	stripTabs bool // <<-
}

var reserved = map[string]bool{
	"!": true, "case": true, "coproc": true, "do": true, "done": true, "elif": true, "else": true,
	"esac": true, "fi": true, "for": true, "function": true, "if": true, "in": true, "select": true,
	"then": true, "time": true, "until": true, "while": true, "{": true, "}": true, "[[": true, "]]": true,
}

// redirection operators, longest first
var redirOps = []string{"&>>", "<<<", "<<-", "&>", ">>", ">|", "<>", "<&", ">&", "<<", "<", ">"}

func (h *highlighter) styles(buf []rune) []style {
	p := &parser{h: h, buf: buf, st: make([]style, len(buf))}
	if h.vars != nil {
		h.mentioned = mentions(buf)
	}
	for p.i < len(p.buf) {
		p.list(0)
		if p.i < len(p.buf) { // a stray closer
			p.mark(1, stOperator)
		}
	}
	return p.st
}

func (p *parser) peek(k int) rune {
	if p.i+k < len(p.buf) {
		return p.buf[p.i+k]
	}
	return 0
}

// at reports whether the buffer continues with s (ASCII).
func (p *parser) at(s string) bool {
	for k := 0; k < len(s); k++ {
		if p.peek(k) != rune(s[k]) {
			return false
		}
	}
	return true
}

func (p *parser) mark(n int, s style) {
	n = min(n, len(p.buf)-p.i)
	fill(p.st, p.i, p.i+n, s)
	p.i += n
}

func (p *parser) done(stop rune) bool {
	return p.i >= len(p.buf) || stop != 0 && p.buf[p.i] == stop
}

// blanks skips spaces, tabs and line continuations.
func (p *parser) blanks() {
	for p.i < len(p.buf) {
		switch {
		case p.buf[p.i] == ' ' || p.buf[p.i] == '\t':
			p.i++
		case p.at("\\\n"):
			p.i += 2
		default:
			return
		}
	}
}

func (p *parser) comment() {
	for p.i < len(p.buf) && p.buf[p.i] != '\n' {
		p.mark(1, stComment)
	}
}

// list parses commands up to stop (')' or '`', not consumed) or the end.
func (p *parser) list(stop rune) {
	for {
		p.blanks()
		if p.done(stop) {
			return
		}
		start := p.i
		r := p.buf[p.i]
		switch {
		case r == '\n':
			p.i++
			p.bodies()
		case r == '#':
			p.comment()
		case p.at(";;&") || p.at(";;") || p.at(";&"):
			n := 2
			if p.at(";;&") {
				n = 3
			}
			p.mark(n, stOperator)
			if len(p.cases) > 0 {
				p.cases[len(p.cases)-1] = true
			}
		case p.at("&&") || p.at("||") || p.at("|&"):
			p.mark(2, stOperator)
		case r == ';' || r == '|' || r == '&' && !p.at("&>"):
			p.mark(1, stOperator)
		case r == ')':
			// nothing open: a syntax error, unless opened on an earlier line
			if p.h.continued {
				p.mark(1, stOperator)
			} else {
				p.mark(1, stError)
			}
		case len(p.cases) > 0 && p.cases[len(p.cases)-1]:
			p.patterns(stop)
		default:
			p.command(stop)
		}
		if p.i == start {
			p.i++
		}
	}
}

// command parses one command: a subshell, an arithmetic command, a reserved
// word, or a simple command with assignments, words and redirections.
func (p *parser) command(stop rune) {
	if p.at("((") {
		p.arith("((")
		return
	}
	if p.buf[p.i] == '(' {
		p.mark(1, stOperator)
		p.list(')')
		if p.i < len(p.buf) && p.buf[p.i] == ')' {
			p.mark(1, stOperator)
		}
		return
	}
	named := false
	p.cmd, p.cdArg = "", false
	for {
		p.blanks()
		if p.done(stop) {
			return
		}
		r := p.buf[p.i]
		switch {
		case r == '\n' || r == ';' || r == '|' || r == ')' || r == '#' || r == '&' && !p.at("&>"):
			return
		case p.at("<(") || p.at(">("):
			start := p.i
			p.procSubst()
			p.word(stop)
			if !named {
				p.commandName(start)
				named = true
			}
			continue
		case p.redirection(stop):
			continue
		case r == '(':
			p.mark(1, stOperator)
			continue
		}
		start := p.i
		p.word(stop)
		w := string(p.buf[start:p.i])
		if named {
			p.argument(start, w)
			continue
		}
		switch {
		case isAssignment(w):
			if strings.HasSuffix(w, "=") && p.i < len(p.buf) && p.buf[p.i] == '(' {
				p.array(stop)
			}
			continue
		case reserved[w]:
			p.keyword(start, w, stop)
			return
		}
		named = true
		// function definition: name ( )
		j := p.skip(p.i)
		if j < len(p.buf) && p.buf[j] == '(' {
			if k := p.skip(j + 1); k < len(p.buf) && p.buf[k] == ')' {
				fill(p.st, start, p.i, stCommand)
				p.st[j], p.st[k] = stOperator, stOperator
				p.i = k + 1
				return
			}
		}
		p.commandName(start)
		p.cmd = unescape(w)
	}
}

// skip returns the position after blanks from i.
func (p *parser) skip(i int) int {
	for i < len(p.buf) && (p.buf[i] == ' ' || p.buf[i] == '\t') {
		i++
	}
	return i
}

// nextWord scans the next word on the line and returns it with its start.
func (p *parser) nextWord(stop rune) (string, int) {
	p.blanks()
	start := p.i
	if !p.done(stop) && !strings.ContainsRune("\n;&|()<>", p.buf[p.i]) {
		p.word(stop)
	}
	return string(p.buf[start:p.i]), start
}

func (p *parser) keyword(start int, w string, stop rune) {
	fill(p.st, start, p.i, stCommand)
	switch w {
	case "for", "select":
		p.blanks()
		if p.at("((") {
			p.arith("((")
			return
		}
		_, s := p.nextWord(stop)
		fill(p.st, s, p.i, stVariable)
		save := p.i
		if in, s := p.nextWord(stop); in == "in" {
			fill(p.st, s, p.i, stCommand)
			for {
				w, s := p.nextWord(stop)
				if w == "" {
					return
				}
				p.argument(s, w)
			}
		}
		p.i = save
	case "case":
		p.nextWord(stop)
		save := p.i
		if in, s := p.nextWord(stop); in == "in" {
			fill(p.st, s, p.i, stCommand)
			p.cases = append(p.cases, true)
			return
		}
		p.i = save
	case "esac":
		if len(p.cases) > 0 {
			p.cases = p.cases[:len(p.cases)-1]
		}
	case "function":
		_, s := p.nextWord(stop)
		fill(p.st, s, p.i, stCommand)
		if j := p.skip(p.i); j < len(p.buf) && p.buf[j] == '(' {
			if k := p.skip(j + 1); k < len(p.buf) && p.buf[k] == ')' {
				p.st[j], p.st[k] = stOperator, stOperator
				p.i = k + 1
			}
		}
	case "time":
		save := p.i
		if w, s := p.nextWord(stop); strings.HasPrefix(w, "-") {
			fill(p.st, s, p.i, stOption)
		} else {
			p.i = save
		}
	case "[[":
		p.test(stop)
	}
}

// patterns parses case patterns: [(] pattern [| pattern]... ), or esac.
func (p *parser) patterns(stop rune) {
	if w, s := p.nextWord(stop); w == "esac" {
		fill(p.st, s, p.i, stCommand)
		p.cases = p.cases[:len(p.cases)-1]
		return
	} else if w != "" {
		p.i = s
	}
	if p.peek(0) == '(' {
		p.mark(1, stOperator)
	}
	for {
		p.blanks()
		if p.done(stop) {
			return
		}
		switch p.buf[p.i] {
		case ')':
			p.mark(1, stOperator)
			p.cases[len(p.cases)-1] = false
			return
		case '|':
			p.mark(1, stOperator)
		case '\n':
			p.i++
		default:
			start := p.i
			p.word(stop)
			if p.i == start {
				p.mark(1, stOperator)
			}
		}
	}
}

// test parses a [[ ]] expression, where <, >, (, ), !, && and || are its
// operators, up to ]].
func (p *parser) test(stop rune) {
	for {
		p.blanks()
		if p.done(stop) {
			return
		}
		switch {
		case p.buf[p.i] == '\n':
			p.i++
			continue
		case p.at("&&") || p.at("||"):
			p.mark(2, stOperator)
			continue
		case strings.ContainsRune("()<>!", p.buf[p.i]):
			p.mark(1, stOperator)
			continue
		case strings.ContainsRune(";&|", p.buf[p.i]):
			p.mark(1, stError)
			continue
		}
		start := p.i
		p.word(stop)
		w := string(p.buf[start:p.i])
		if w == "]]" {
			fill(p.st, start, p.i, stCommand)
			return
		}
		p.argument(start, w)
	}
}

// arith parses an arithmetic expression after open ("((" or "$((") up to
// the matching "))".
func (p *parser) arith(open string) {
	p.mark(len([]rune(open)), stOperator)
	depth := 0
	for p.i < len(p.buf) {
		switch r := p.buf[p.i]; {
		case r == ')' && depth == 0 && p.peek(1) == ')':
			p.mark(2, stOperator)
			return
		case r == '(':
			depth++
			p.i++
		case r == ')':
			depth--
			p.i++
		case r == '$' || r == '\'' || r == '"' || r == '`' || r == '\\':
			p.part(0)
		default:
			p.i++
		}
	}
}

// array parses the ( words ) of an array assignment.
func (p *parser) array(stop rune) {
	p.mark(1, stOperator)
	for {
		p.blanks()
		if p.done(stop) {
			return
		}
		switch p.buf[p.i] {
		case ')':
			p.mark(1, stOperator)
			return
		case '\n':
			p.i++
		case '#':
			p.comment()
		default:
			start := p.i
			p.word(stop)
			if p.i == start {
				p.mark(1, stError)
			}
		}
	}
}

// redirection parses [n]op word; false if there is none at the position.
func (p *parser) redirection(stop rune) bool {
	j := p.i
	for j < len(p.buf) && p.buf[j] >= '0' && p.buf[j] <= '9' {
		j++
	}
	op := ""
	for _, o := range redirOps {
		ok := true
		for k, r := range o {
			if j+k >= len(p.buf) || p.buf[j+k] != r {
				ok = false
				break
			}
		}
		if ok {
			op = o
			break
		}
	}
	if op == "" || j > p.i && op[0] == '&' {
		return false
	}
	fill(p.st, p.i, j+len(op), stOperator)
	p.i = j + len(op)
	target, s := p.nextWord(stop)
	switch {
	case target == "":
	case op == "<<" || op == "<<-":
		fill(p.st, s, p.i, stString)
		p.heredocs = append(p.heredocs, heredoc{delim: unescape(target), stripTabs: op == "<<-"})
	case op == "<&" || op == ">&":
		if strings.Trim(target, "0123456789-") != "" {
			p.argument(s, target)
		}
	case op == "<<<":
		p.argument(s, target)
	default:
		switch p.h.redirTarget(op, target) {
		case targetExists:
			underline(p.st, s, p.i)
		case targetBad:
			for k := s; k < p.i; k++ {
				if p.st[k] == stPlain {
					p.st[k] = stError
				}
			}
		}
	}
	return true
}

// bodies skips the bodies of pending here-documents after a newline.
func (p *parser) bodies() {
	for len(p.heredocs) > 0 {
		hd := p.heredocs[0]
		p.heredocs = p.heredocs[1:]
		for p.i < len(p.buf) {
			start := p.i
			for p.i < len(p.buf) && p.buf[p.i] != '\n' {
				p.i++
			}
			line := string(p.buf[start:p.i])
			if hd.stripTabs {
				line = strings.TrimLeft(line, "\t")
			}
			fill(p.st, start, p.i, stString)
			if p.i < len(p.buf) {
				p.i++
			}
			if line == hd.delim {
				break
			}
		}
	}
}

// word scans one word, styling its quoted parts and expansions.
func (p *parser) word(stop rune) {
	for !p.done(stop) {
		r := p.buf[p.i]
		if r == ' ' || r == '\t' || r == '\n' || strings.ContainsRune("|&;()<>", r) {
			return
		}
		p.part(stop)
	}
}

// part scans one element of a word: a character, an escape, a quoted
// string or an expansion.
func (p *parser) part(stop rune) {
	switch p.buf[p.i] {
	case '\\':
		p.i = min(p.i+2, len(p.buf))
	case '\'':
		p.single(1)
	case '"':
		p.double()
	case '`':
		p.backquote()
	case '$':
		p.dollar()
	default:
		p.i++
	}
}

// single scans a single-quoted string starting after its first skip runes
// ($'...' allows backslash escapes).
func (p *parser) single(skip int) {
	start := p.i
	escapes := skip == 2
	p.i += skip
	for p.i < len(p.buf) && p.buf[p.i] != '\'' {
		if escapes && p.buf[p.i] == '\\' {
			p.i++
		}
		p.i++
	}
	p.i = min(p.i+1, len(p.buf))
	fill(p.st, start, p.i, stString)
}

func (p *parser) double() {
	p.mark(1, stString)
	for p.i < len(p.buf) && p.buf[p.i] != '"' {
		switch p.buf[p.i] {
		case '\\':
			p.mark(2, stString)
		case '$':
			if r := p.peek(1); r == '(' || r == '{' || isNameRune(r) || strings.ContainsRune("?$!#@*-", r) {
				p.dollar()
			} else {
				p.mark(1, stString)
			}
		case '`':
			p.backquote()
		default:
			p.mark(1, stString)
		}
	}
	p.mark(1, stString)
}

func (p *parser) backquote() {
	p.mark(1, stOperator)
	p.list('`')
	if p.i < len(p.buf) {
		p.mark(1, stOperator)
	}
}

func (p *parser) procSubst() {
	p.mark(2, stOperator)
	p.list(')')
	if p.i < len(p.buf) {
		p.mark(1, stOperator)
	}
}

// dollar scans an expansion starting with $.
func (p *parser) dollar() {
	switch next := p.peek(1); {
	case next == '(' && p.peek(2) == '(':
		p.arith("$((")
	case next == '(':
		p.mark(2, stOperator)
		p.list(')')
		if p.i < len(p.buf) {
			p.mark(1, stOperator)
		}
	case next == '{':
		start := p.i
		depth := 0
		for p.i < len(p.buf) {
			r := p.buf[p.i]
			p.i++
			if r == '\\' {
				p.i = min(p.i+1, len(p.buf))
			} else if r == '{' {
				depth++
			} else if r == '}' {
				if depth--; depth == 0 {
					break
				}
			}
		}
		s := stVariable
		if name := string(p.buf[start+2 : max(start+2, p.i-1)]); p.buf[p.i-1] == '}' && isName(name) && p.h.unset(name) {
			s = stUnset
		}
		fill(p.st, start, p.i, s)
	case next == '\'':
		p.single(2)
	case next == '"':
		p.mark(1, stString)
		p.double()
	case next >= '0' && next <= '9' || strings.ContainsRune("?$!#@*-", next) && next != 0:
		p.mark(2, stVariable)
	case isNameRune(next) && next != 0:
		j := p.i + 1
		for j < len(p.buf) && isNameRune(p.buf[j]) {
			j++
		}
		s := stVariable
		if p.h.unset(string(p.buf[p.i+1 : j])) {
			s = stUnset
		}
		p.mark(j-p.i, s)
	default:
		p.i++
	}
}

// commandName styles the command word from start: green if it is a known
// command, red if not; unknown when it has expansions.
func (p *parser) commandName(start int) {
	w := string(p.buf[start:p.i])
	if strings.ContainsAny(w, "$`") || strings.HasPrefix(w, "<(") || strings.HasPrefix(w, ">(") {
		return
	}
	s := stCommand
	if !p.h.isCommand(unescape(w)) {
		s = stError
	}
	for k := start; k < p.i; k++ {
		if p.st[k] == stPlain {
			p.st[k] = s
		}
	}
}

func (p *parser) argument(start int, w string) {
	if p.cmd == "cd" && !p.cdArg && (!strings.HasPrefix(w, "-") || w == "-") {
		p.cdArg = true
		if dir, ok := p.h.cdDir(w); ok && !dir && w != "-" {
			for k := start; k < p.i; k++ {
				if p.st[k] == stPlain {
					p.st[k] = stError
				}
			}
			return
		}
	}
	switch {
	case strings.HasPrefix(w, "-"):
		fill(p.st, start, p.i, stOption)
	case p.h.pathExists(w):
		underline(p.st, start, p.i)
	}
}

// underline marks the plain runes of a word naming an existing path.
func underline(st []style, i, j int) {
	for k := i; k < j; k++ {
		if st[k] == stPlain {
			st[k] = stPath
		}
	}
}
