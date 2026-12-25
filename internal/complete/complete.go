// SPDX-License-Identifier: GPL-3.0-only

// Package complete implements the built-in completers: commands, files,
// directories and variables. Programmable completion (bash `complete`
// specs) runs in bash and is not handled here.
package complete

import (
	"os"
	"os/user"
	"path/filepath"
	"sort"
	"strings"
)

type Candidate struct {
	Insert  string // replaces the word, already quoted, with a trailing space or slash
	Display string // shown in the menu
	Dir     bool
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
		for _, u := range src.Compgen("-u", word[1:]) {
			cands = append(cands, Candidate{Insert: "~" + quote(u) + "/", Display: "~" + u, Dir: true})
		}
		sortCands(cands)
	case at >= 0 && !strings.Contains(word[at:], "/") && src.Compgen != nil && hosts(word, at, src, &cands):
	case cmdPos && !strings.ContainsAny(word, "/") && !strings.HasPrefix(word, "~"):
		cands = commands(word, src)
		if src.AutoCD {
			cands = append(cands, files(word, src.Cwd, true, src.IgnoreCase)...)
		}
	case cmdPos:
		cands = filter(files(word, src.Cwd, false, src.IgnoreCase), func(c Candidate) bool { return c.Dir || isExec(src.Cwd, c) })
	case cmd == "cd" || cmd == "pushd" || cmd == "rmdir":
		cands = files(word, src.Cwd, true, src.IgnoreCase)
	default:
		cands = files(word, src.Cwd, false, src.IgnoreCase)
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
			name, tilde := strings.CutPrefix(word, "~")
			for _, u := range src.Compgen("-u", name) {
				c := Candidate{Insert: quote(u) + " ", Display: u}
				if tilde {
					c = Candidate{Insert: "~" + quote(u) + "/", Display: "~" + u, Dir: true}
				}
				cands = append(cands, c)
			}
			sortCands(cands)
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
			_, size := lastRune(p)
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
		w := string(line[j:i])
		if w == "sudo" || w == "env" || w == "exec" || w == "command" || w == "time" || w == "nohup" {
			if cmd == "" {
				return true, ""
			}
		}
		if !strings.Contains(w, "=") || cmd != "" {
			cmd = w
		}
		i = j
	}
}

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
	cands := filesIn(unquote(word), cwd, cmd == "cd" || cmd == "pushd" || cmd == "rmdir", false, read)
	if cmdPos {
		cands = filter(cands, func(c Candidate) bool { return c.Dir || isExec(cwd, c) })
	}
	if len(cands) != 1 || !strings.HasPrefix(cands[0].Insert, word) {
		return ""
	}
	return strings.TrimSuffix(cands[0].Insert[len(word):], " ")
}

// files completes word as a path relative to cwd.
func files(word, cwd string, dirsOnly, ignoreCase bool) []Candidate {
	return filesIn(word, cwd, dirsOnly, ignoreCase, os.ReadDir)
}

func filesIn(word, cwd string, dirsOnly, ignoreCase bool, readDir func(string) ([]os.DirEntry, error)) []Candidate {
	dirPart, base := "", word
	if i := strings.LastIndexByte(word, '/'); i >= 0 {
		dirPart, base = word[:i+1], word[i+1:]
	}
	dir := expandHome(dirPart)
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(cwd, dir)
	}
	ents, err := readDir(dir)
	if err != nil && len(ents) == 0 {
		return nil
	}
	match := func(fold bool) []Candidate {
		var out []Candidate
		for _, e := range ents {
			name := e.Name()
			if strings.HasPrefix(name, ".") && !strings.HasPrefix(base, ".") {
				continue
			}
			if fold {
				if !strings.HasPrefix(strings.ToLower(name), strings.ToLower(base)) {
					continue
				}
			} else if !strings.HasPrefix(name, base) {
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
	out := match(ignoreCase)
	if len(out) == 0 && !ignoreCase {
		out = match(true)
	}
	sortCands(out)
	return out
}

func isExec(cwd string, c Candidate) bool {
	p := expandHome(unquote(strings.TrimSuffix(c.Insert, " ")))
	if !filepath.IsAbs(p) {
		p = filepath.Join(cwd, p)
	}
	st, err := os.Stat(p)
	return err == nil && st.Mode()&0o111 != 0
}

func filter(cands []Candidate, keep func(Candidate) bool) []Candidate {
	out := cands[:0]
	for _, c := range cands {
		if keep(c) {
			out = append(out, c)
		}
	}
	return out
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
	if name == "" {
		if home, err := os.UserHomeDir(); err == nil {
			return home + p[1:]
		}
	} else if u, err := user.Lookup(name); err == nil {
		return filepath.Join(u.HomeDir, rest) + "/"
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

func lastRune(s string) (rune, int) {
	r := []rune(s)
	if len(r) == 0 {
		return 0, 0
	}
	return r[len(r)-1], len(string(r[len(r)-1]))
}
