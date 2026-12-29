// SPDX-License-Identifier: GPL-3.0-only

// Package complete implements the built-in completers: commands, files,
// directories and variables. Programmable completion (bash `complete`
// specs) runs in bash and is not handled here.
package complete

import (
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"
)

type Candidate struct {
	Insert  string // replaces the word, already quoted, with a trailing space or slash
	Display string // shown in the menu
	Dir     bool
	Inner   bool // matches the word inside the name, not at its start
}

// Source provides shell state.
type Source struct {
	Cwd        string
	Commands   func() []string // builtins, keywords, aliases, functions, PATH
	Vars       func() []string
	AutoCD     bool
	IgnoreCase bool // readline completion-ignore-case
	// Compgen runs bash's compgen with an action ("-u", "-A hostname") on a
	// word: user names come from getpwent, host names from HOSTFILE
	Compgen func(action, word string) []string
}

// Complete returns the candidates for the word ending at pos and the index
// where that word starts.
func Complete(line []rune, pos int, src Source) (start int, cands []Candidate) {
	start = wordStart(line, pos)
	word := unquote(string(line[start:pos]))
	cmdPos, cmd := context(line, start)

	// bash_default_completion: variables, then user names, then host names,
	// then command names
	at := strings.LastIndexByte(word, '@')
	switch {
	case strings.HasPrefix(word, "$") && !strings.ContainsAny(word, "/"):
		cands = vars(word, src)
	case strings.HasPrefix(word, "~") && !strings.Contains(word, "/") && src.Compgen != nil:
		cands = users(word, src)
	case at >= 0 && !strings.Contains(word[at:], "/") && src.Compgen != nil && hosts(word, at, src, &cands):
	case cmdPos && !strings.ContainsAny(word, "/") && !strings.HasPrefix(word, "~"):
		cands = commands(word, src)
		if src.AutoCD {
			cands = append(cands, filesIn(word, src.Cwd, true, src.IgnoreCase, false, os.ReadDir)...)
		}
	case cmdPos:
		cands = runnable(files(word, src.Cwd, false, src.IgnoreCase), src.Cwd)
	default:
		cands = files(word, src.Cwd, takesDir(cmd), src.IgnoreCase)
	}
	return start, cands
}

// Forced completes the word ending at pos with one completer, as readline's
// complete-filename, complete-command, complete-variable, complete-username
// and complete-hostname do: kind is "file", "command", "variable", "user" or
// "host". "glob" completes the word as a pattern with * appended
// (glob-complete-word), "glob-expand" without (glob-expand-word).
func Forced(line []rune, pos int, src Source, kind string) (start int, cands []Candidate) {
	start = wordStart(line, pos)
	word := unquote(string(line[start:pos]))
	switch kind {
	case "file":
		cands = files(word, src.Cwd, false, src.IgnoreCase)
	case "command":
		cands = commands(word, src)
	case "variable":
		cands = vars(word, src)
	case "user":
		if src.Compgen != nil {
			cands = users(word, src)
		}
	case "host":
		if src.Compgen != nil {
			at := strings.LastIndexByte(word, '@')
			hosts(word, at, src, &cands)
		}
	case "glob", "glob-expand":
		if src.Compgen != nil {
			pattern := word
			if kind == "glob" {
				pattern += "*"
			}
			for _, m := range src.Compgen("-G", pattern) {
				c := Candidate{Insert: quote(m) + " ", Display: m}
				if isDir(m, src.Cwd) {
					c = Candidate{Insert: quote(m) + "/", Display: m + "/", Dir: true}
				}
				cands = append(cands, c)
			}
		}
	}
	return start, cands
}

// Words completes the word ending at pos from words (dynamic-complete-history).
func Words(line []rune, pos int, words []string) (start int, cands []Candidate) {
	start = wordStart(line, pos)
	word := string(line[start:pos])
	seen := map[string]bool{}
	for _, w := range words {
		if strings.HasPrefix(w, word) && w != word && !seen[w] {
			seen[w] = true
			cands = append(cands, Candidate{Insert: w + " ", Display: w})
		}
	}
	sortCands(cands)
	return start, cands
}

// CommonPrefix of the candidates' insert texts, without the trailing space.
func CommonPrefix(cands []Candidate) string {
	if len(cands) == 0 {
		return ""
	}
	p := cands[0].Insert
	for _, c := range cands[1:] {
		for !strings.HasPrefix(c.Insert, p) {
			_, size := utf8.DecodeLastRuneInString(p)
			p = p[:len(p)-size]
		}
	}
	if len(cands) > 1 {
		p = strings.TrimSuffix(p, " ")
	}
	return p
}

const wordBreaks = " \t\n|&;()<>"

func wordStart(line []rune, pos int) int {
	i := pos
	for i > 0 {
		r := line[i-1]
		if strings.ContainsRune(wordBreaks, r) && !(i >= 2 && line[i-2] == '\\') {
			break
		}
		i--
	}
	return i
}

// beforeCommand are the reserved words a command follows.
var beforeCommand = map[string]bool{
	"if": true, "then": true, "elif": true, "else": true, "while": true, "until": true, "do": true,
	"!": true, "{": true, "time": true,
}

// context reports whether the word at start is in command position, and the
// command name otherwise.
func context(line []rune, start int) (cmdPos bool, cmd string) {
	i := start
	for first := true; ; first = false {
		for i > 0 && (line[i-1] == ' ' || line[i-1] == '\t') {
			i--
		}
		if i == 0 || strings.ContainsRune("|&;(\n", line[i-1]) {
			return cmd == "", cmd
		}
		if strings.ContainsRune("<>", line[i-1]) {
			if first {
				return false, "" // redirection target
			}
			for i > 0 && strings.ContainsRune("<>&", line[i-1]) {
				i--
			}
			continue
		}
		j := wordStart(line, i)
		for j > 0 && line[j-1] == ')' { // a substitution is part of the word
			open := openParen(line, j-1)
			if open < 1 || !strings.ContainsRune("$<>", line[open-1]) {
				break
			}
			j = wordStart(line, open-1)
		}
		if j == i { // the ) of a subshell, a case pattern or f()
			return cmd == "", cmd
		}
		w := string(line[j:i])
		if w == "sudo" || w == "env" || w == "exec" || w == "command" || w == "time" || w == "nohup" {
			if cmd == "" {
				return true, ""
			}
		}
		if cmd == "" && beforeCommand[w] {
			if pos, _ := context(line, j); pos {
				return true, ""
			}
		}
		if !strings.Contains(w, "=") || cmd != "" {
			cmd = w
		}
		i = j
	}
}

// openParen is the index of the ( that the ) at i closes, -1 without one.
func openParen(line []rune, i int) int {
	for depth := 0; i >= 0; i-- {
		switch line[i] {
		case ')':
			depth++
		case '(':
			if depth--; depth == 0 {
				return i
			}
		}
	}
	return -1
}

// users completes a user name, as ~user/ after a ~.
func users(word string, src Source) []Candidate {
	var out []Candidate
	name, tilde := strings.CutPrefix(word, "~")
	for _, u := range src.Compgen("-u", name) {
		c := Candidate{Insert: quote(u) + " ", Display: u}
		if tilde {
			c = Candidate{Insert: "~" + quote(u) + "/", Display: "~" + u, Dir: true}
		}
		out = append(out, c)
	}
	sortCands(out)
	return out
}

// takesDir reports whether a command's arguments are directories.
func takesDir(cmd string) bool { return cmd == "cd" || cmd == "pushd" || cmd == "rmdir" }

// hosts completes the host name after the last @ of word (readline breaks
// words at @ for bash and keeps it, rl_special_prefixes).
func hosts(word string, at int, src Source, cands *[]Candidate) bool {
	for _, h := range src.Compgen("-A hostname", word[at+1:]) {
		*cands = append(*cands, Candidate{Insert: quote(word[:at+1]+h) + " ", Display: h})
	}
	sortCands(*cands)
	return len(*cands) > 0
}

func commands(word string, src Source) []Candidate {
	seen := map[string]bool{}
	var out []Candidate
	match := strings.HasPrefix
	if src.IgnoreCase {
		match = func(s, p string) bool { return strings.HasPrefix(strings.ToLower(s), strings.ToLower(p)) }
	}
	for _, c := range src.Commands() {
		if c != "" && match(c, word) && !seen[c] {
			seen[c] = true
			out = append(out, Candidate{Insert: quote(c) + " ", Display: c})
		}
	}
	sortCands(out)
	return out
}

func vars(word string, src Source) []Candidate {
	if src.Vars == nil {
		return nil
	}
	brace := strings.HasPrefix(word, "${")
	dollar := strings.HasPrefix(word, "$")
	name := strings.TrimPrefix(strings.TrimPrefix(word, "$"), "{")
	var out []Candidate
	for _, v := range src.Vars() {
		if strings.HasPrefix(v, name) {
			ins := v // variable_completion_function keeps what was typed
			if brace {
				ins = "${" + v + "}"
			} else if dollar {
				ins = "$" + v
			}
			out = append(out, Candidate{Insert: ins, Display: v})
		}
	}
	sortCands(out)
	return out
}

// Suggest is the rest of the word at the end of line when exactly one file
// or directory completes it, as fish suggests paths; "" otherwise. Words
// with quotes, expansions or glob characters, options and command names
// (without a slash) get none. Directory listings are kept in cache, up to
// 5000 entries; larger directories get no suggestion.
func Suggest(line []rune, cwd string, cache map[string][]os.DirEntry) string {
	start := wordStart(line, len(line))
	word := string(line[start:])
	if word == "" || strings.HasPrefix(word, "-") || strings.ContainsAny(word, "'\"$`*?[{") ||
		strings.Contains(word, "@") && !strings.Contains(word, "/") ||
		strings.HasPrefix(word, "~") && !strings.Contains(word, "/") {
		return ""
	}
	cmdPos, cmd := context(line, start)
	if cmdPos && !strings.Contains(word, "/") {
		return ""
	}
	read := func(dir string) ([]os.DirEntry, error) {
		if ents, ok := cache[dir]; ok {
			return ents, nil
		}
		f, err := os.Open(dir)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		ents, err := f.ReadDir(5001)
		if len(ents) > 5000 {
			ents = nil
		}
		cache[dir] = ents
		return ents, err
	}
	cands := filesIn(unquote(word), cwd, takesDir(cmd), false, false, read)
	if cmdPos {
		cands = runnable(cands, cwd)
	}
	if len(cands) != 1 || !strings.HasPrefix(cands[0].Insert, word) {
		return ""
	}
	return strings.TrimSuffix(cands[0].Insert[len(word):], " ")
}

// files completes word as a path relative to cwd; if no name starts with
// its last component, names containing it match.
func files(word, cwd string, dirsOnly, ignoreCase bool) []Candidate {
	return filesIn(word, cwd, dirsOnly, ignoreCase, true, os.ReadDir)
}

func filesIn(word, cwd string, dirsOnly, ignoreCase, inner bool, readDir func(string) ([]os.DirEntry, error)) []Candidate {
	dirPart, base := "", word
	if i := strings.LastIndexByte(word, '/'); i >= 0 {
		dirPart, base = word[:i+1], word[i+1:]
	}
	dir := abs(dirPart, cwd)
	ents, err := readDir(dir)
	if err != nil && len(ents) == 0 {
		return nil
	}
	lower := strings.ToLower(base)
	exact := func(name string) bool { return strings.HasPrefix(name, base) }
	fold := func(name string) bool { return strings.HasPrefix(strings.ToLower(name), lower) }
	contains := func(name string) bool { return strings.Contains(strings.ToLower(name), lower) }
	match := func(matches func(string) bool) []Candidate {
		var out []Candidate
		for _, e := range ents {
			name := e.Name()
			if strings.HasPrefix(name, ".") && !strings.HasPrefix(base, ".") {
				continue
			}
			if !matches(name) {
				continue
			}
			isDir := e.IsDir()
			if e.Type()&os.ModeSymlink != 0 {
				if st, err := os.Stat(filepath.Join(dir, name)); err == nil {
					isDir = st.IsDir()
				}
			}
			if dirsOnly && !isDir {
				continue
			}
			c := Candidate{Insert: quoteHome(dirPart) + quote(name), Display: name, Dir: isDir}
			if isDir {
				c.Insert += "/"
				c.Display += "/"
			} else {
				c.Insert += " "
			}
			out = append(out, c)
		}
		return out
	}
	var out []Candidate
	if !ignoreCase {
		out = match(exact)
	}
	if len(out) == 0 {
		out = match(fold)
	}
	if len(out) == 0 && inner {
		out = match(contains)
		for i := range out {
			out[i].Inner = true
		}
	}
	sortCands(out)
	return out
}

// runnable keeps the directories and executable files.
func runnable(cands []Candidate, cwd string) []Candidate {
	return slices.DeleteFunc(cands, func(c Candidate) bool {
		if c.Dir {
			return false
		}
		st, err := os.Stat(abs(unquote(strings.TrimSuffix(c.Insert, " ")), cwd))
		return err != nil || st.Mode()&0o111 == 0
	})
}

func sortCands(c []Candidate) {
	sort.Slice(c, func(i, j int) bool {
		a, b := strings.ToLower(c[i].Display), strings.ToLower(c[j].Display)
		if a != b {
			return a < b
		}
		return c[i].Display < c[j].Display
	})
}

// HomeOf is the home directory of a user, or the current one for "".
func HomeOf(name string) string {
	if name == "" {
		home, _ := os.UserHomeDir()
		return home
	}
	if u, err := user.Lookup(name); err == nil {
		return u.HomeDir
	}
	return ""
}

// expandHome expands a leading ~ or ~user.
func expandHome(p string) string {
	if !strings.HasPrefix(p, "~") {
		return p
	}
	name, rest, _ := strings.Cut(p[1:], "/")
	switch home := HomeOf(name); {
	case home == "":
		return p
	case name == "":
		return home + p[1:]
	default:
		return filepath.Join(home, rest) + "/"
	}
}

// abs is the file a name refers to, after ~ expansion, relative to cwd.
func abs(name, cwd string) string {
	p := expandHome(name)
	if !filepath.IsAbs(p) {
		p = filepath.Join(cwd, p)
	}
	return p
}

// quoteHome quotes a directory prefix but keeps a leading ~ or ~user/ for
// expansion.
func quoteHome(p string) string {
	if strings.HasPrefix(p, "~") {
		if i := strings.IndexByte(p, '/'); i >= 0 {
			return p[:i+1] + quote(p[i+1:])
		}
	}
	return quote(p)
}

const special = " \t\n'\"\\$`!&;|<>()*?[]#{}"

func quote(s string) string {
	if !strings.ContainsAny(s, special) {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if strings.ContainsRune(special, r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// unquote removes backslash escapes and simple quotes from a partial word.
func unquote(s string) string {
	if !strings.ContainsAny(s, `\'"`) {
		return s
	}
	var b strings.Builder
	var q rune
	for i := 0; i < len(s); i++ {
		c := rune(s[i])
		switch {
		case q == 0 && c == '\\' && i+1 < len(s):
			i++
			b.WriteByte(s[i])
		case q == 0 && (c == '\'' || c == '"'):
			q = c
		case c == q:
			q = 0
		default:
			b.WriteByte(s[i])
		}
	}
	return b.String()
}
