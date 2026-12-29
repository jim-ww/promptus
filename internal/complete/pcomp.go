// SPDX-License-Identifier: GPL-3.0-only

package complete

import (
	"os"
	"sort"
	"strings"
	"unicode/utf8"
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
	Point     int      // cursor offset in Line
	Words     []string // COMP_WORDS
	CWord     int      // COMP_CWORD
	TextStart int      // rune index in the buffer where Text starts
	Quote     rune     // open quote before Text, 0 if none
	// Steps are the compspecs to try, in order, until one is defined:
	// 'c' the command's (its name, basename, then -D), 'i' -I (initial
	// word), 'e' -E (empty command, then -D), 'C' the command's only if -I
	// is defined
	Steps string
}

const commandSeparators = ";|&{(`"

// DefaultWordBreaks is bash's COMP_WORDBREAKS default.
const DefaultWordBreaks = " \t\n\"'@><=;|&(:"

// Prepare decides whether bash would use programmable completion at pos
// and builds the request; false means bash's default completion (command
// names in command position, else file names). Port of
// attempt_shell_completion. Empty breaks are DefaultWordBreaks.
func Prepare(buf []rune, pos int, breaks string) (Request, bool) {
	if breaks == "" {
		breaks = DefaultWordBreaks
	}
	line := string(buf)
	point := len(string(buf[:pos]))
	start, quote := completionWord(line, point, breaks)
	end := point
	text := line[start:end]

	inCmd, ti := inCommandPosition(line, start, end, text)
	if inCmd > 0 && invalidCompletion(line, ti) {
		return Request{}, false
	}
	if strings.HasPrefix(text, "`") {
		return Request{}, false // command substitution completion
	}
	s := findCmdStart(line, start)
	// unlike bash, complete the command after a reserved word like any other
	for {
		s1, e1 := findCmdName(line, s)
		if e1 >= start || !beforeCommand[line[s1:e1]] {
			break
		}
		if s, _ = findCmdName(line, e1); s == start {
			inCmd = 1
		}
	}
	// programmable completion unless in command position with a word, where
	// only a -I compspec gets it
	gated := false
	if inCmd != 0 && text != "" {
		if inCmd < 0 {
			return Request{}, false
		}
		gated = true
	}

	e := skipToDelim(line, end, commandSeparators, true)
	var n string
	var s1, e1 int
	wasAssignment := false
	for {
		if s > len(line) || wasAssignment && s > point {
			s1, s = e1, e1
			break
		} else if s > e {
			s, s1, e, e1 = start, start, end, end
		}
		s1, e1 = findCmdName(line, s)
		n = line[s1:e1]
		s = e1 + 1
		if wasAssignment = isAssignmentWord(n); !wasAssignment {
			break
		}
	}
	s = s1

	steps := ""
	isWS := func(i int) bool { return i >= 0 && i < len(line) && (line[i] == ' ' || line[i] == '\t') }
	switch {
	case start == 0 && end == 0 && e != 0 && e1 < len(line) && text == "":
	case start == end && start == s1 && e != 0 && e1 > end:
	case start == 0 && start == end && start < s1 && e != 0 && e1 > end && text == "":
		steps = "e"
	case e == 0 && e == s && text == "":
		steps = "e"
	case start == end && text == "" && s1 > start && isWS(start):
	case e > s && !wasAssignment && e1 == end && e == len(line) && !isWS(e-1):
		inCmd = b2i(s == start && n == text)
	case e > s && !wasAssignment:
		// the command's compspec; for the command word a -I one wins
		steps, inCmd = "c", 0
		if s == start {
			steps = "ic"
		}
	case s >= e && n == "" && text == "" && start > 0 && !wasAssignment && strings.IndexByte(commandSeparators, line[start-1]) >= 0:
		inCmd = 1
	case s >= e && n == "" && text == "" && start > 0:
		inCmd += b2i(wasAssignment)
	case s == start && e == end && n == text && start > 0:
		inCmd = 1
	}
	if inCmd > 0 && !strings.Contains(steps, "i") {
		steps += "i"
	}
	if gated {
		// bash got here only because -I is defined
		steps = strings.ReplaceAll(steps, "c", "C")
	}
	if steps == "" {
		return Request{}, false
	}
	if strings.Contains(steps, "i") && s > point {
		s = point
	}
	e = min(e, len(line))

	r := Request{
		Cmd:       n,
		Text:      text,
		Line:      line[s:e],
		Point:     point - s,
		TextStart: len([]rune(line[:start])),
		Quote:     quote,
		Steps:     steps,
	}
	r.split(breaks)
	return r, true
}

// CompPoint is COMP_POINT: Point in characters (pcomplete.c
// bind_compfunc_variables).
func (r Request) CompPoint() int {
	return utf8.RuneCountInString(r.Line[:min(max(r.Point, 0), len(r.Line))])
}

// split sets the words of the line, the current one and the one before it
// (build_arg_list).
func (r *Request) split(breaks string) {
	r.Words, r.CWord = splitAtDelims(r.Line, breaks, r.Point)
	r.Prev = ""
	if len(r.Words) > 0 {
		r.Prev = r.Words[min(max(r.CWord-1, 0), len(r.Words)-1)]
	}
}

// WithAlias is the request with the command replaced by its alias value,
// for the progcomp_alias retry of bash's programmable_completions: the
// first word of the value becomes the command, the line and point shift by
// the length difference, the word being completed stays. False if the
// value has no first word.
func (r Request) WithAlias(value, breaks string) (Request, bool) {
	if breaks == "" {
		breaks = DefaultWordBreaks
	}
	ind := skipToDelim(value, 0, "()<>;&| \t\n", false)
	if ind <= 0 || !strings.HasPrefix(r.Line, r.Cmd) {
		return r, false
	}
	n := r
	n.Line = value + r.Line[len(r.Cmd):]
	n.Point = r.Point + len(value) - len(r.Cmd)
	n.Cmd = value[:ind]
	n.Steps = "c"
	n.split(breaks)
	return n, true
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// inCommandPosition: 1 if the word at start can be a command word, -1 if it
// follows a separator that is not one, 0 otherwise; and the index of the
// character before the word (bash's ti).
func inCommandPosition(line string, start, end int, text string) (int, int) {
	ti := start - 1
	ws := func() {
		for ti >= 0 && (line[ti] == ' ' || line[ti] == '\t') {
			ti--
		}
	}
	ws()
	if ti >= 0 && (line[ti] == '"' || line[ti] == '\'') {
		ti--
		ws()
	}
	in := 0
	switch {
	case ti < 0:
		in = 1
	case strings.IndexByte(commandSeparators, line[ti]) >= 0:
		if !charIsQuoted(line, ti) {
			in = 1
		}
		if in == 1 && line[ti] == '(' && ti > 0 && strings.IndexByte("?*+@!", line[ti-1]) >= 0 && !charIsQuoted(line, ti-1) {
			in = -1 // extglob pattern
		}
		if in == 1 && checkRedir(line, ti) {
			in = -1
		}
	}
	if in > 0 && ti >= 0 && line[ti] == '`' && !strings.HasPrefix(text, "`") && !unclosedPair(line, end, "`") {
		in = -1
	}
	return in, ti
}

// checkRedir: >&, <&, >| and ${ are not command separators.
func checkRedir(line string, ti int) bool {
	c := line[ti]
	var prev, next byte
	if ti > 0 {
		prev = line[ti-1]
	}
	if ti+1 < len(line) {
		next = line[ti+1]
	}
	return c == '&' && (prev == '<' || prev == '>') || c == '|' && prev == '>' ||
		c == '{' && prev == '$' && !(next == ' ' || next == '\t' || next == '\n' || next == '|')
}

// invalidCompletion flags a ( after a word: a syntax error.
func invalidCompletion(line string, ind int) bool {
	if ind > 0 && line[ind] == '(' && strings.IndexByte("$<>", line[ind-1]) >= 0 {
		return false
	}
	pind := ind - 1
	for pind > 0 && (line[pind] == ' ' || line[pind] == '\t') {
		pind--
	}
	if ind >= 0 && pind <= 0 && line[ind] == '(' {
		return false
	}
	return ind > 0 && line[ind] == '(' && strings.IndexByte(commandSeparators, line[pind]) < 0
}

// charIsQuoted reports whether line[i] is escaped or inside quotes.
func charIsQuoted(line string, eindex int) bool {
	i := 0
	for i <= eindex {
		c := line[i]
		switch {
		case c == '\\':
			if i+1 >= eindex {
				return i+1 == eindex
			}
			i += 2
		case c == '$' && i+2 < len(line) && line[i+1] == '\'':
			if i = skipDollarSingle(line, i+2); i > eindex {
				return true
			}
		case c == '\'' || c == '"':
			if i = skipQuoted(line, i); i > eindex {
				return true
			}
		default:
			i++
		}
	}
	return false
}

// skipQuoted returns the index after the quoted string starting at i.
func skipQuoted(line string, i int) int {
	if line[i] == '\'' {
		if j := strings.IndexByte(line[i+1:], '\''); j >= 0 {
			return i + j + 2
		}
		return len(line) + 1
	}
	return skipDouble(line, i+1)
}

// unclosedPair reports whether openstr occurs an odd number of times,
// unquoted, up to eindex.
func unclosedPair(line string, eindex int, openstr string) bool {
	i, open := 0, false
	for i <= eindex && i < len(line) {
		switch {
		case line[i] == '\\':
			if i+1 > eindex {
				return open
			} else if i+1 == eindex {
				return false
			}
			i += 2
		case strings.HasPrefix(line[i:], openstr):
			open = !open
			i += len(openstr)
		case line[i] == '\'' || line[i] == '"':
			if i = skipQuoted(line, i); i > eindex {
				return false
			}
		default:
			i++
		}
	}
	return open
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
			i = skipTo(s, i+1, '`')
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
			i = skipTo(s, i+1, '\'')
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

// skipTo returns the index after the next c from i, len(s) if there is none.
func skipTo(s string, i int, c byte) int {
	if j := strings.IndexByte(s[i:], c); j >= 0 {
		return i + j + 1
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
			i = skipTo(s, i+1, '`')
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
			i = skipTo(s, i+1, '\'')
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
		return nil, -1 // bash's cw 0, less one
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
	st, err := os.Stat(abs(name, cwd))
	return err == nil && st.IsDir()
}

func lastComponent(p string) string {
	p = strings.TrimSuffix(p, "/")
	if i := strings.LastIndexByte(p, '/'); i >= 0 && i < len(p)-1 {
		return p[i+1:]
	}
	return p
}
