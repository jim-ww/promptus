// SPDX-License-Identifier: GPL-3.0-only

package editor

import "strings"

// Non-incremental history search, as readline's (search.c noninc_search):
// the search string is read after the prompt and a '/', '?' or ':'; Enter
// searches, an empty string repeats the previous search. In vi command
// mode '/' and '?' match a glob pattern anywhere in the line (fnmatch,
// anchored by a leading '^'); otherwise the string is a substring, anchored
// by '^'.
type nsearch struct {
	dir     int  // -1: older, 1: newer
	pchar   rune // shown after the prompt
	pattern bool
	text    []rune
	quote   bool // the next key is inserted as is
}

func (e *Editor) startNSearch(dir int, pchar rune) result {
	pattern := e.vi.normal && (pchar == '/' || pchar == '?')
	if pchar == 0 {
		pchar = ':'
	}
	e.ns = &nsearch{dir: dir, pchar: pchar, pattern: pattern}
	e.pending = e.nsKey
	return resNone
}

// nsKey reads the search string (search.c _rl_nsearch_dispatch).
func (e *Editor) nsKey(k Key) result {
	s := e.ns
	if s.quote {
		s.quote = false
		if r := quotedRune(k); r != 0 {
			s.text = append(s.text, r)
		}
		e.pending = e.nsKey
		return resNone
	}
	switch {
	case k.Name == "C-w":
		i := len(s.text)
		for i > 0 && isSpace(s.text[i-1]) {
			i--
		}
		for i > 0 && !isSpace(s.text[i-1]) {
			i--
		}
		s.text = s.text[:i]
	case k.Name == "C-u":
		s.text = s.text[:0]
	case k.Name == "C-q" || k.Name == "C-v":
		s.quote = true
	case k.Name == "enter":
		e.ns = nil
		e.nsSearch(string(s.text), s.dir, s.pattern, true)
		return resNone
	case k.Name == "backspace" || k.Name == "C-backspace":
		if len(s.text) == 0 {
			e.ns = nil // abort: the line is unchanged
			return resNone
		}
		s.text = s.text[:len(s.text)-1]
	case k.Name == "C-c" || k.Name == "C-g":
		e.ns = nil
		e.bell()
		return resNone
	case k.Name == "esc":
		s.text = append(s.text, 0x1b)
	case k.Name == "tab":
		s.text = append(s.text, '\t')
	case k.Rune != 0 && k.Name == "":
		s.text = append(s.text, k.Rune)
	}
	e.pending = e.nsKey
	return resNone
}

// nsSearch searches from the position of the last match (the line being
// edited at first) in direction dir and makes the match the line, with
// point at its start (search.c noninc_dosearch). A new search string is
// remembered; an empty one from the prompt repeats the last.
func (e *Editor) nsSearch(str string, dir int, pattern, fromPrompt bool) {
	if fromPrompt && str != "" {
		e.nsString = str
	}
	if e.nsString == "" {
		e.bell()
		return
	}
	str = e.nsString
	anchored := strings.HasPrefix(str, "^")
	if anchored {
		str = str[1:]
	}
	var match func(string) bool
	switch {
	case pattern:
		if !anchored && !strings.HasPrefix(str, "*") {
			str = "*" + str
		}
		if !strings.HasSuffix(str, "*") {
			str += "*"
		}
		match = func(line string) bool { return fnmatch(str, line) }
	case anchored:
		match = func(line string) bool { return strings.HasPrefix(line, str) }
	default:
		match = func(line string) bool { return strings.Contains(line, str) }
	}
	cmd, pos, ok := e.hist.Find(match, e.nsPos, dir < 0)
	if !ok {
		e.bell()
		return
	}
	if e.histIdx == -1 && e.histQuery == nil {
		e.histQuery = append([]rune{}, e.buf...)
	}
	e.nsPos = pos
	e.buf, e.pos = []rune(cmd), 0
}

// bell rings the terminal bell, as readline's rl_ding.
func (e *Editor) bell() {
	if e.tty != nil {
		e.tty.Write([]byte{'\a'})
	}
}

func isSpace(r rune) bool { return r == ' ' || r == '\t' || r == '\n' }

// fnmatch matches s against a shell pattern as fnmatch(3) without flags:
// * ? [...] (with ! or ^ negation, ranges and [:class:]) and backslash
// escapes; '/' and a leading '.' are ordinary characters.
func fnmatch(pattern, s string) bool {
	p, t := []rune(pattern), []rune(s)
	pi, ti := 0, 0
	starP, starT := -1, 0
	for ti < len(t) {
		if pi < len(p) {
			switch p[pi] {
			case '*':
				starP, starT = pi, ti
				pi++
				continue
			case '?':
				pi++
				ti++
				continue
			case '[':
				if ok, n := matchBracket(p[pi:], t[ti]); n > 0 {
					if ok {
						pi += n
						ti++
						continue
					}
				} else if t[ti] == '[' { // no closing ]: a literal [
					pi++
					ti++
					continue
				}
			case '\\':
				if pi+1 < len(p) && p[pi+1] == t[ti] {
					pi += 2
					ti++
					continue
				}
			default:
				if p[pi] == t[ti] {
					pi++
					ti++
					continue
				}
			}
		}
		if starP < 0 {
			return false
		}
		starT++
		pi, ti = starP+1, starT
	}
	for pi < len(p) && p[pi] == '*' {
		pi++
	}
	return pi == len(p)
}

// matchBracket matches r against the bracket expression at the start of
// p; n is its length, 0 if it is not closed.
func matchBracket(p []rune, r rune) (ok bool, n int) {
	i := 1
	neg := i < len(p) && (p[i] == '!' || p[i] == '^')
	if neg {
		i++
	}
	first := true
	for i < len(p) {
		c := p[i]
		if c == ']' && !first {
			return ok != neg, i + 1
		}
		first = false
		if c == '[' && i+1 < len(p) && p[i+1] == ':' {
			if end := strings.Index(string(p[i+2:]), ":]"); end >= 0 {
				name := string(p[i+2:])[:end]
				ok = ok || inClass(name, r)
				i += 2 + len([]rune(name)) + 2
				continue
			}
		}
		if c == '\\' && i+1 < len(p) {
			i++
			c = p[i]
		}
		if i+2 < len(p) && p[i+1] == '-' && p[i+2] != ']' {
			hi := p[i+2]
			if hi == '\\' && i+3 < len(p) {
				hi = p[i+3]
				i++
			}
			ok = ok || c <= r && r <= hi
			i += 3
			continue
		}
		ok = ok || c == r
		i++
	}
	return false, 0
}

func inClass(name string, r rune) bool {
	switch name {
	case "alpha":
		return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'
	case "digit":
		return r >= '0' && r <= '9'
	case "alnum":
		return inClass("alpha", r) || inClass("digit", r)
	case "upper":
		return r >= 'A' && r <= 'Z'
	case "lower":
		return r >= 'a' && r <= 'z'
	case "space":
		return r == ' ' || r >= '\t' && r <= '\r'
	case "blank":
		return r == ' ' || r == '\t'
	case "punct":
		return r > ' ' && r < 0x7f && !inClass("alnum", r)
	case "xdigit":
		return inClass("digit", r) || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F'
	case "cntrl":
		return r < ' ' || r == 0x7f
	case "print":
		return r >= ' ' && r != 0x7f
	case "graph":
		return r > ' ' && r != 0x7f
	}
	return false
}
