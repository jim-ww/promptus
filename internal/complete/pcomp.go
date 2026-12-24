package complete

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Programmable completion: the parts of bash's algorithm that decide what a
// completion function sees. Ported from bash 5.3 bashline.c
// (attempt_shell_completion, find_cmd_start, find_cmd_end, find_cmd_name),
// subst.c (skip_to_delim, split_at_delims) and readline's
// _rl_find_completion_word. Offsets are byte offsets, as in bash.

// Request describes a programmable completion call.
type Request struct {
	Cmd       string   // command name as typed
	Text      string   // word being completed (readline's text), $2
	Prev      string   // previous word, $3
	Line      string   // COMP_LINE: the current command
	Point     int      // COMP_POINT: cursor offset in Line
	Words     []string // COMP_WORDS
	CWord     int      // COMP_CWORD
	TextStart int      // rune index in the buffer where Text starts
	Quote     rune     // open quote before Text, 0 if none
}

const commandSeparators = ";|&{(`"

// DefaultWordBreaks is bash's COMP_WORDBREAKS default.
const DefaultWordBreaks = " \t\n\"'@><=;|&(:"

// Prepare builds the request for completing at pos, or returns false when
// the word is in command position (bash then completes command names).
func Prepare(buf []rune, pos int, breaks string) (Request, bool) {
	line := string(buf)
	point := len(string(buf[:pos]))

	start := findCmdStart(line, point)
	end := skipToDelim(line, point, commandSeparators, true)

	// skip assignments preceding the command name
	var name string
	var s1, e1 int
	for s := start; ; s = e1 + 1 {
		if s > point || s > len(line) {
			return Request{}, false // completing an assignment or empty command
		}
		s1, e1 = findCmdName(line, s)
		name = line[s1:e1]
		if !isAssignmentWord(name) {
			break
		}
	}
	if name == "" || point <= e1 {
		return Request{}, false // in or before the command name
	}

	textStart, quote := completionWord(line, point, breaks)
	r := Request{
		Cmd:       name,
		Text:      line[textStart:point],
		Line:      line[s1:end],
		Point:     point - s1,
		TextStart: len([]rune(line[:textStart])),
		Quote:     quote,
	}
	r.Words, r.CWord = splitAtDelims(r.Line, breaks, r.Point)
	if r.CWord > 0 && r.CWord <= len(r.Words) {
		r.Prev = r.Words[r.CWord-1]
	}
	return r, true
}

func findCmdStart(line string, point int) int {
	os := 0
	for {
		s := skipToDelim(line, os, commandSeparators, true)
		if s > point || s >= len(line) {
			return os
		}
		// >| is a redirection, not a pipe; { only where a reserved word may be
		if (s > 0 && line[s] == '|' && line[s-1] == '>') || (line[s] == '{' && !reservedBrace(line, os, s)) {
			ns := skipToDelim(line, s+1, commandSeparators, true)
			if ns > point || ns >= len(line) {
				return os
			}
			os = ns + 1
			continue
		}
		os = s + 1
	}
}

// reservedBrace reports whether the { at s is the reserved word: first
// non-blank since the last separator (or after one), followed by a shell
// break character.
func reservedBrace(line string, os, s int) bool {
	pc := os
	if s > os {
		pc = s - 1
	}
	for pc > os && isBlank(line[pc]) {
		pc--
	}
	if pc > os && (line[s-1] == '{' || strings.IndexByte(commandSeparators, line[pc]) < 0) {
		return false
	}
	return s+1 >= len(line) || strings.IndexByte("()<>;&| \t\n", line[s+1]) >= 0
}

func findCmdName(line string, start int) (int, int) {
	s := start
	for s < len(line) && isBlank(line[s]) {
		s++
	}
	return s, skipToDelim(line, s, "()<>;&| \t\n", true)
}

func isBlank(c byte) bool { return c == ' ' || c == '\t' || c == '\n' }

func isAssignmentWord(w string) bool {
	i := strings.IndexByte(w, '=')
	if i <= 0 {
		return false
	}
	name := w[:i]
	if j := strings.IndexByte(name, '['); j > 0 && strings.HasSuffix(name, "]") {
		name = name[:j]
	}
	name = strings.TrimSuffix(name, "+")
	if name == "" || (name[0] >= '0' && name[0] <= '9') {
		return false
	}
	for _, c := range name {
		if !(c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

// skipToDelim returns the index of the first unquoted character of delims at
// or after start, skipping quoted strings, backquotes, $(...), ${...} and
// process substitutions. noQuoteDelim: quote characters are never
// delimiters (SD_NOQUOTEDELIM).
func skipToDelim(s string, start int, delims string, noQuoteDelim bool) int {
	i := start
	for i < len(s) {
		c := s[i]
		switch {
		case c == '\\':
			i += 2
			continue
		case c == '`':
			j := strings.IndexByte(s[i+1:], '`')
			if j < 0 {
				return len(s)
			}
			i += j + 2
			continue
		}
		isQuote := c == '\'' || c == '"'
		if !(noQuoteDelim && isQuote) && strings.IndexByte(delims, c) >= 0 {
			return i
		}
		switch {
		case c == '\'' && i > 0 && s[i-1] == '$':
			i = skipDollarSingle(s, i+1)
		case c == '\'':
			j := strings.IndexByte(s[i+1:], '\'')
			if j < 0 {
				return len(s)
			}
			i += j + 2
		case c == '"':
			i = skipDouble(s, i+1)
		case c == '$' && i+1 < len(s) && (s[i+1] == '(' || s[i+1] == '{'):
			i = skipBalanced(s, i+2, s[i+1])
		case (c == '<' || c == '>') && i+1 < len(s) && s[i+1] == '(':
			i = skipBalanced(s, i+2, '(')
		default:
			i++
		}
	}
	return len(s)
}

func skipDollarSingle(s string, i int) int {
	for i < len(s) {
		switch s[i] {
		case '\\':
			i += 2
		case '\'':
			return i + 1
		default:
			i++
		}
	}
	return len(s)
}

func skipDouble(s string, i int) int {
	for i < len(s) {
		switch s[i] {
		case '\\':
			i += 2
		case '"':
			return i + 1
		case '$':
			if i+1 < len(s) && (s[i+1] == '(' || s[i+1] == '{') {
				i = skipBalanced(s, i+2, s[i+1])
			} else {
				i++
			}
		case '`':
			j := strings.IndexByte(s[i+1:], '`')
			if j < 0 {
				return len(s)
			}
			i += j + 2
		default:
			i++
		}
	}
	return len(s)
}

// skipBalanced skips to just past the bracket closing open, honoring quotes.
func skipBalanced(s string, i int, open byte) int {
	closeB := byte(')')
	if open == '{' {
		closeB = '}'
	}
	depth := 1
	for i < len(s) {
		switch c := s[i]; c {
		case '\\':
			i += 2
			continue
		case '\'':
			j := strings.IndexByte(s[i+1:], '\'')
			if j < 0 {
				return len(s)
			}
			i += j + 2
			continue
		case '"':
			i = skipDouble(s, i+1)
			continue
		case open:
			depth++
		case closeB:
			depth--
			if depth == 0 {
				return i + 1
			}
		}
		i++
	}
	return len(s)
}

// splitAtDelims splits the command line into COMP_WORDS and returns the
// index of the word containing sentinel (split_at_delims with
// SD_NOQUOTEDELIM|SD_COMPLETE).
func splitAtDelims(s, delims string, sentinel int) ([]string, int) {
	if s == "" {
		return nil, 0
	}
	var d2 strings.Builder // non-whitespace delimiters
	for i := 0; i < len(delims); i++ {
		if !isBlank(delims[i]) {
			d2.WriteByte(delims[i])
		}
	}
	nonWS := d2.String()
	inDelims := func(c byte) bool { return strings.IndexByte(delims, c) >= 0 }
	inNonWS := func(c byte) bool { return strings.IndexByte(nonWS, c) >= 0 }

	i := 0
	for i < len(s) && inDelims(s[i]) && isBlank(s[i]) {
		i++
	}
	if i == len(s) {
		return nil, 0
	}
	var words []string
	cw := -1
	ts, te := i, i
	for {
		te = skipToDelim(s, ts, delims, true)
		if ts == te && te < len(s) && inNonWS(s[ts]) {
			te = ts + 1
			for te < len(s) && inNonWS(s[te]) && s[te] != '\'' && s[te] != '"' {
				te++
			}
		}
		words = append(words, s[ts:te])
		if sentinel >= ts && sentinel <= te {
			cw = len(words)
		}
		// cursor in whitespace between two words: an empty word there
		if cw == -1 && sentinel < ts {
			words = append(words[:len(words)-1], "", words[len(words)-1])
			cw = len(words) - 1
		}
		if te >= len(s) {
			break
		}
		i = te
		for i < len(s) && inDelims(s[i]) && isBlank(s[i]) {
			i++
		}
		if i >= len(s) {
			break
		}
		ts = i
	}
	// cursor at the end, after whitespace: a new empty word
	if cw == -1 && (sentinel >= len(s) || sentinel >= te) {
		if sentinel > 0 && sentinel <= len(s) && isBlank(s[sentinel-1]) {
			words = append(words, "")
		}
		cw = len(words)
	}
	// bash counts words from 1 here; COMP_CWORD is 0-based
	return words, cw - 1
}

// completionWord finds where readline's completion word starts: after the
// last unquoted word break character before point, or after the opening
// quote when point is inside an unclosed quote.
func completionWord(line string, point int, breaks string) (int, rune) {
	start := 0
	var quote byte
	quoteAt := 0
	for i := 0; i < point; i++ {
		c := line[i]
		switch {
		case quote == '\'':
			if c == '\'' {
				quote = 0
			}
		case quote == '"':
			if c == '\\' {
				i++
			} else if c == '"' {
				quote = 0
			}
		case c == '\\':
			i++
		case c == '\'' || c == '"':
			quote, quoteAt = c, i
		case strings.IndexByte(breaks, c) >= 0:
			start = i + 1
		}
	}
	if quote != 0 {
		return quoteAt + 1, rune(quote)
	}
	return min(start, point), 0
}

// Result of a programmable completion run in bash.
type Result struct {
	Found   bool            // a compspec applied
	Matches []string        // as returned by the spec
	Opts    map[string]bool // -o options in effect (filenames, nospace, ...)
}

// Fallback reports whether bash would fall back to its default completion.
func (r Result) Fallback() bool {
	return !r.Found || (len(r.Matches) == 0 && (r.Opts["default"] || r.Opts["bashdefault"]))
}

// Candidates turns matches into candidates the way readline inserts them:
// duplicates removed, sorted unless nosort; with filenames, quoted (unless
// noquote or inside quotes), directories marked with a slash and shown by
// their last component; a space appended unless nospace.
func (r Result) Candidates(req Request, cwd string) []Candidate {
	seen := map[string]bool{}
	var ms []string
	for _, m := range r.Matches {
		if !seen[m] {
			seen[m] = true
			ms = append(ms, m)
		}
	}
	if !r.Opts["nosort"] {
		sort.Strings(ms)
	}
	files := r.Opts["filenames"]
	out := make([]Candidate, 0, len(ms))
	for _, m := range ms {
		c := Candidate{Insert: m, Display: m}
		if files {
			c.Dir = isDir(m, cwd)
			if req.Quote == 0 && !r.Opts["noquote"] {
				c.Insert = quoteHome(m)
			}
			c.Display = lastComponent(m)
			if c.Dir {
				c.Display += "/"
				if !strings.HasSuffix(c.Insert, "/") {
					c.Insert += "/"
				}
				out = append(out, c)
				continue
			}
		}
		if !r.Opts["nospace"] {
			if req.Quote != 0 {
				c.Insert += string(req.Quote)
			}
			c.Insert += " "
		}
		out = append(out, c)
	}
	return out
}

func isDir(name, cwd string) bool {
	p := expandHome(name)
	if !filepath.IsAbs(p) {
		p = filepath.Join(cwd, p)
	}
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func lastComponent(p string) string {
	p = strings.TrimSuffix(p, "/")
	if i := strings.LastIndexByte(p, '/'); i >= 0 && i < len(p)-1 {
		return p[i+1:]
	}
	return p
}
