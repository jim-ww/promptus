// SPDX-License-Identifier: GPL-3.0-only

package editor

import (
	"strings"
	"unicode"

	"github.com/jim-ww/promptus/internal/complete"
)

// More of readline's bindable functions (readline(3), bash(1) "Readline
// Command Names"), registered into actions.
func addReadlineActions() {
	for name, f := range map[string]action{
		"beginning-of-history":      do((*Editor).beginningOfHistory),
		"end-of-history":            do((*Editor).endOfHistory),
		"character-search":          func(e *Editor) result { return e.charSearch(1) },
		"character-search-backward": func(e *Editor) result { return e.charSearch(-1) },
		"delete-horizontal-space":   do((*Editor).deleteHorizontalSpace),
		"set-mark":                  do(func(e *Editor) { e.mark = e.pos }),
		"exchange-point-and-mark":   do((*Editor).exchangePointAndMark),
		"kill-region":               do(func(e *Editor) { e.region(true) }),
		"copy-region-as-kill":       do(func(e *Editor) { e.region(false) }),
		"copy-backward-word":        do(func(e *Editor) { e.copyKill(wordLeft(e.buf, e.pos), e.pos) }),
		"copy-forward-word":         do(func(e *Editor) { e.copyKill(e.pos, wordRight(e.buf, e.pos)) }),
		"insert-comment":            (*Editor).insertComment,
		"quoted-insert":             (*Editor).quotedInsert,
		"tab-insert":                do(func(e *Editor) { e.insert('\t') }),
		"revert-line":               do((*Editor).revertLine),
		"transpose-words":           do(func(e *Editor) { e.transposeWords(wordLeft, wordRight) }),
		"shell-transpose-words":     do(func(e *Editor) { e.transposeWords(shellWordLeft, shellWordRight) }),
		"shell-forward-word":        do(func(e *Editor) { e.pos = shellWordRight(e.buf, e.pos) }),
		"shell-backward-word":       do(func(e *Editor) { e.pos = shellWordLeft(e.buf, e.pos) }),
		"shell-kill-word":           do(func(e *Editor) { e.kill(e.pos, shellWordRight(e.buf, e.pos)) }),
		"shell-backward-kill-word":  do(func(e *Editor) { e.kill(shellWordLeft(e.buf, e.pos), e.pos) }),
		"yank-last-arg":             do((*Editor).yankLastArg),
		"insert-last-argument":      do((*Editor).yankLastArg),
		"yank-nth-arg":              do((*Editor).yankNthArg),
		"yank-pop":                  do((*Editor).yankPop),
		"vi-undo":                   do((*Editor).undoLast),
		"vi-movement-mode": do(func(e *Editor) {
			if e.sh.Vi {
				e.viEnterNormal()
			}
		}),
		"clear-display":         do(func(e *Editor) { e.clear("\x1b[H\x1b[2J\x1b[3J") }),
		"overwrite-mode":        do(func(e *Editor) { e.overwrite = !e.overwrite }),
		"display-shell-version": do((*Editor).displayShellVersion),
		"re-read-init-file":     do((*Editor).reReadInit),
		"tilde-expand":          do((*Editor).tildeExpand),
		"operate-and-get-next":  (*Editor).operateAndGetNext,
		"start-kbd-macro":       do(func(e *Editor) { e.recording, e.recorded = true, nil }),
		"end-kbd-macro":         do((*Editor).endKbdMacro),
		"call-last-kbd-macro":   (*Editor).callKbdMacro,
		"possible-completions":  do(func(e *Editor) { e.listCompletions(e.completions()) }),
		"insert-completions":    do((*Editor).insertCompletions),
		"menu-complete-backward": do(func(e *Editor) {
			e.complete()
			if e.menu != nil {
				e.menu.move(-1)
				e.replace(e.menu.start, e.menu.end, []rune(e.menu.cands[e.menu.sel].Insert))
				e.menu.end = e.pos
			}
		}),
		"complete-into-braces":     do((*Editor).completeIntoBraces),
		"dynamic-complete-history": do((*Editor).completeHistoryWords),
		"dabbrev-expand":           do((*Editor).completeHistoryWords),
		"glob-complete-word":       do(func(e *Editor) { e.forced("glob", false) }),
		"glob-list-expansions":     do(func(e *Editor) { e.forced("glob-expand", true) }),
		"glob-expand-word":         do((*Editor).globExpandWord),
		"history-expand-line":      do((*Editor).historyExpand),
		"magic-space": do(func(e *Editor) {
			e.historyExpand()
			e.insert(' ')
		}),
		"non-incremental-reverse-search-history":       func(e *Editor) result { return e.startNSearch(-1, 0) },
		"non-incremental-forward-search-history":       func(e *Editor) result { return e.startNSearch(1, 0) },
		"non-incremental-reverse-search-history-again": do(func(e *Editor) { e.nsSearch("", -1, false, false) }),
		"non-incremental-forward-search-history-again": do(func(e *Editor) { e.nsSearch("", 1, false, false) }),
	} {
		actions[name] = f
	}
	for _, kind := range []string{"filename", "command", "variable", "username", "hostname"} {
		k := map[string]string{"filename": "file", "username": "user", "hostname": "host"}[kind]
		if k == "" {
			k = kind
		}
		actions["complete-"+kind] = do(func(e *Editor) { e.forced(k, false) })
		actions["possible-"+kind+"-completions"] = do(func(e *Editor) { e.forced(k, true) })
	}
}

// countAware functions use the numeric argument themselves; others are
// repeated.
var countAware = map[string]bool{
	"yank-last-arg": true, "insert-last-argument": true, "yank-nth-arg": true, "insert-comment": true,
	"character-search": true, "character-search-backward": true, "set-mark": true,
	"digit-argument": true, "universal-argument": true,
}

// opposite functions run for a negative numeric argument.
var opposite = map[string]string{
	"forward-char": "backward-char", "backward-char": "forward-char",
	"forward-word": "backward-word", "backward-word": "forward-word",
	"delete-char": "backward-delete-char", "backward-delete-char": "delete-char",
	"kill-word": "backward-kill-word", "backward-kill-word": "kill-word",
	"kill-line": "backward-kill-line", "backward-kill-line": "kill-line",
	"next-history": "previous-history", "previous-history": "next-history",
	"shell-forward-word": "shell-backward-word", "shell-backward-word": "shell-forward-word",
}

// maxArg limits numeric arguments, as readline does (misc.c _rl_arg_overflow).
const maxArg = 1000000

// argument handles digit-argument (M-0..M-9, M--) and universal-argument.
func (e *Editor) argument(name string, k Key) result {
	if name == "universal-argument" {
		if e.arg.set {
			e.arg.n = min(e.arg.n*4, maxArg)
		} else {
			e.arg.n, e.arg.set = 4, true
		}
		e.arg.digits = false
		return resNone
	}
	e.thisFn = e.lastFn // readline's last function stays the one before
	d := strings.TrimPrefix(k.String(), "M-")
	switch {
	case d == "-" && !e.arg.digits:
		e.arg.neg = !e.arg.neg
		e.arg.set = true
	case len(d) == 1 && d[0] >= '0' && d[0] <= '9':
		if !e.arg.digits {
			e.arg.n = 0
		}
		e.arg.n = min(e.arg.n*10+int(d[0]-'0'), maxArg)
		e.arg.set, e.arg.digits = true, true
	}
	return resNone
}

// takeCount returns and clears the numeric argument (1 without one).
func (e *Editor) takeCount() int {
	if !e.arg.set {
		return 1
	}
	n := e.arg.n
	if !e.arg.digits && n == 0 {
		n = 1
	}
	if e.arg.neg {
		n = -n
	}
	e.arg = numArg{}
	return n
}

func (e *Editor) beginningOfHistory() {
	cmd, pos, ok := e.hist.Older("", -1)
	for ok {
		var c string
		var p int
		if c, p, ok = e.hist.Older("", pos); ok {
			cmd, pos = c, p
		}
	}
	if cmd != "" {
		if e.histIdx == -1 {
			e.histQuery = append([]rune{}, e.buf...)
		}
		e.buf, e.pos = []rune(cmd), len([]rune(cmd))
	}
}

func (e *Editor) endOfHistory() {
	if e.histIdx != -1 || e.histQuery != nil {
		e.buf = append([]rune{}, e.histQuery...)
		e.pos = len(e.buf)
		e.histIdx = -1
	}
}

// charSearch reads a character and moves to its count'th occurrence after
// point (dir 1) or before it (dir -1).
func (e *Editor) charSearch(dir int) result {
	n := e.count
	if n < 0 {
		dir, n = -dir, -n
	}
	e.pending = func(k Key) result {
		c := keyRune(k)
		if c == 0 {
			return resNone
		}
		for i, found := e.pos, 0; ; {
			i += dir
			if i < 0 || i >= len(e.buf) {
				return resNone
			}
			if e.buf[i] == c {
				if found++; found == n {
					e.pos = i
					return resNone
				}
			}
		}
	}
	return resNone
}

func (e *Editor) deleteHorizontalSpace() {
	i, j := e.pos, e.pos
	for i > 0 && (e.buf[i-1] == ' ' || e.buf[i-1] == '\t') {
		i--
	}
	for j < len(e.buf) && (e.buf[j] == ' ' || e.buf[j] == '\t') {
		j++
	}
	e.buf = append(e.buf[:i], e.buf[j:]...)
	e.pos = i
}

func (e *Editor) exchangePointAndMark() {
	if e.mark < 0 || e.mark > len(e.buf) {
		return
	}
	e.pos, e.mark = e.mark, e.pos
}

// region kills (or copies) the text between point and mark.
func (e *Editor) region(kill bool) {
	if e.mark < 0 || e.mark > len(e.buf) {
		return
	}
	i, j := min(e.pos, e.mark), max(e.pos, e.mark)
	if kill {
		e.kill(i, j)
	} else {
		e.copyKill(i, j)
	}
}

// insertComment inserts comment-begin ("#") at the start of the line and
// accepts it; with a numeric argument it removes it if present instead.
func (e *Editor) insertComment() result {
	if e.argWasSet && strings.HasPrefix(string(e.buf), "#") {
		e.buf = e.buf[1:]
	} else {
		e.buf = append([]rune{'#'}, e.buf...)
	}
	e.pos = len(e.buf)
	return resAccept
}

// quotedInsert inserts the next key as typed.
func (e *Editor) quotedInsert() result {
	n := max(e.count, 1)
	e.pending = func(k Key) result {
		if r := quotedRune(k); r != 0 {
			for range n {
				e.insert(r)
			}
		}
		return resNone
	}
	return resNone
}

// quotedRune is the character a key inserts with quoted-insert.
func quotedRune(k Key) rune {
	switch k.Name {
	case "enter":
		return '\r'
	case "tab":
		return '\t'
	case "esc":
		return 0x1b
	case "backspace":
		return rune(k.raw)
	}
	return keyRune(k)
}

func (e *Editor) revertLine() {
	e.buf = append([]rune{}, e.origLine...)
	e.pos = min(e.origPos, len(e.buf))
}

// transposeWords drags the word before point past the word after it, as
// readline's transpose-words: at the end of the line, the last two words.
func (e *Editor) transposeWords(left, right func([]rune, int) int) {
	orig := e.pos
	w2end := right(e.buf, e.pos)
	w2beg := left(e.buf, w2end)
	w1beg := left(e.buf, w2beg)
	w1end := right(e.buf, w1beg)
	if w1beg == w2beg || w2beg < w1end {
		e.pos = orig
		return
	}
	w1 := append([]rune{}, e.buf[w1beg:w1end]...)
	w2 := append([]rune{}, e.buf[w2beg:w2end]...)
	mid := append([]rune{}, e.buf[w1end:w2beg]...)
	out := append(append(append(append([]rune{}, e.buf[:w1beg]...), w2...), mid...), w1...)
	e.buf = append(out, e.buf[w2end:]...)
	e.pos = w2end
}

// shellWordRight and shellWordLeft move over shell words: separated by
// unquoted blanks and metacharacters.
func shellWordRight(buf []rune, pos int) int {
	i := pos
	for i < len(buf) && isShellBreak(buf[i]) {
		i++
	}
	var q rune
	for i < len(buf) {
		c := buf[i]
		switch {
		case q != 0:
			if c == q {
				q = 0
			} else if c == '\\' && q == '"' {
				i++
			}
		case c == '\\':
			i++
		case c == '\'' || c == '"':
			q = c
		case isShellBreak(c):
			return i
		}
		i++
	}
	return min(i, len(buf))
}

func shellWordLeft(buf []rune, pos int) int {
	// the start of the word containing or before pos, scanning from the
	// line start for quotes
	starts := []int{}
	for i := 0; i < len(buf); {
		for i < len(buf) && isShellBreak(buf[i]) {
			i++
		}
		if i >= len(buf) {
			break
		}
		starts = append(starts, i)
		i = shellWordRight(buf, i)
	}
	for k := len(starts) - 1; k >= 0; k-- {
		if starts[k] < pos {
			return starts[k]
		}
	}
	return 0
}

func isShellBreak(c rune) bool { return strings.ContainsRune(" \t\n;&()|<>", c) }

// histWords splits a history line into words as readline's
// history_tokenize: shell words, with operators as words of their own.
func histWords(line string) []string {
	r := []rune(line)
	var out []string
	for i := 0; i < len(r); {
		c := r[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n':
			i++
			continue
		case strings.ContainsRune(";&()|<>", c):
			j := i + 1
			if j < len(r) && (r[j] == c && c != '(' && c != ')' || c == '>' && r[j] == '&' || c == '<' && r[j] == '&' || c == '&' && r[j] == '>') {
				j++
			}
			out = append(out, string(r[i:j]))
			i = j
			continue
		}
		j := shellWordRight(r, i)
		out = append(out, string(r[i:j]))
		i = j
	}
	return out
}

// nthWord returns word n of a history line; negative n counts from the
// end, -1 being the last word.
func nthWord(line string, n int) (string, bool) {
	w := histWords(line)
	if n < 0 {
		n += len(w)
	}
	if n < 0 || n >= len(w) {
		return "", false
	}
	return w[n], true
}

// yankLastArg inserts the last word of the previous history entry;
// repeated, the last word of older entries in turn, replacing the inserted
// one. With a numeric argument, that word (as yank-nth-arg).
func (e *Editor) yankLastArg() {
	st := &e.lastArg
	if e.lastFn == "yank-last-arg" || e.lastFn == "insert-last-argument" {
		// a negative argument moves to newer entries
		next := e.hist.Older
		if e.count < 0 {
			next = e.hist.Newer
		}
		_, p, ok := next("", st.from)
		if !ok {
			return
		}
		st.from = p
	} else {
		st.n = -1
		if e.argWasSet {
			st.n = e.count
		}
		_, p, ok := e.hist.Older("", -1)
		if !ok {
			return
		}
		st.from, st.start, st.end = p, e.pos, e.pos
	}
	cmd, ok := e.hist.At(st.from)
	if !ok {
		return
	}
	w, ok := nthWord(cmd, st.n)
	if !ok {
		return
	}
	e.replace(st.start, st.end, []rune(w))
	st.end = e.pos
}

// yankNthArg inserts word n (default 1) of the previous history entry.
func (e *Editor) yankNthArg() {
	n := 1
	if e.argWasSet {
		n = e.count
	}
	cmd, _, ok := e.hist.Older("", -1)
	if !ok {
		return
	}
	if w, ok := nthWord(cmd, n); ok {
		e.insert([]rune(w)...)
	}
}

// yankPop replaces the text just yanked with the next older kill, rotating
// the kill ring; only right after a yank.
func (e *Editor) yankPop() {
	if (e.lastFn != "yank" && e.lastFn != "yank-pop") || len(e.killRing) < 2 {
		return
	}
	n := len(e.yanked)
	start := e.pos - n
	if start < 0 {
		return
	}
	e.killRing = append(e.killRing[1:], e.killRing[0])
	e.yank = e.killRing[0]
	e.replace(start, e.pos, e.yank)
	e.yanked = append([]rune{}, e.yank...)
}

// tildeExpand expands a leading ~ or ~user of the word at point.
func (e *Editor) tildeExpand() {
	start := shellWordLeft(e.buf, min(e.pos+1, len(e.buf)))
	if start >= len(e.buf) || e.buf[start] != '~' {
		return
	}
	end := shellWordRight(e.buf, start)
	name, rest, slash := strings.Cut(string(e.buf[start+1:end]), "/")
	home := complete.HomeOf(name)
	if home == "" {
		return
	}
	if slash {
		home += "/" + rest
	}
	e.replace(start, end, []rune(home))
}

// operateAndGetNext accepts the line, and the next edit starts with the
// history entry after it.
func (e *Editor) operateAndGetNext() result {
	e.Next = ""
	if i := e.prevHistIdx; i > 0 {
		e.Next = e.histMatches[i-1]
	} else if i == 0 {
		e.Next = string(e.histQuery)
	}
	return resAccept
}

func (e *Editor) endKbdMacro() {
	if !e.recording {
		return
	}
	e.recording = false
	// drop the keys of this binding (C-x ))
	n := len(e.keyseqDone)
	if n <= len(e.recorded) {
		e.recorded = e.recorded[:len(e.recorded)-n]
	}
	e.kbdMacro = e.recorded
}

func (e *Editor) callKbdMacro() result { return e.replay(e.kbdMacro) }

// completions returns the candidates Tab would offer.
func (e *Editor) completions() (int, []complete.Candidate) {
	start, cands, ok := e.programmable()
	if !ok {
		start, cands = complete.Complete(e.buf, e.pos, e.source())
	}
	return start, cands
}

func (e *Editor) source() complete.Source {
	return complete.Source{
		Cwd:        e.sh.Cwd,
		Commands:   e.sh.Commands,
		Vars:       e.sh.Vars,
		AutoCD:     e.sh.AutoCD,
		IgnoreCase: e.sh.IgnoreCase,
		Compgen:    e.sh.Compgen,
	}
}

// listCompletions shows candidates in the menu without changing the line.
func (e *Editor) listCompletions(start int, cands []complete.Candidate) {
	if len(cands) == 0 {
		return
	}
	e.menu = &menu{cands: cands, start: start, end: e.pos, orig: append([]rune{}, e.buf[start:e.pos]...), sel: -1}
}

// forced completes with one completer; list only shows the candidates.
func (e *Editor) forced(kind string, list bool) {
	start, cands := complete.Forced(e.buf, e.pos, e.source(), kind)
	if list {
		e.listCompletions(start, cands)
		return
	}
	e.applyCompletions(start, cands)
}

// applyCompletions inserts a single candidate or the common prefix and
// opens the menu, as Tab does.
func (e *Editor) applyCompletions(start int, cands []complete.Candidate) {
	switch len(cands) {
	case 0:
		return
	case 1:
		e.replace(start, e.pos, []rune(cands[0].Insert))
		return
	}
	// the common prefix of inner matches may not contain what was typed
	if p := []rune(complete.CommonPrefix(cands)); !cands[0].Inner && len(p) > e.pos-start {
		e.replace(start, e.pos, p)
	}
	e.listCompletions(start, cands)
}

func (e *Editor) insertCompletions() { e.insertAll(e.completions()) }

// insertAll replaces the word with all candidates, without the space or
// slash completion adds (complete.c insert_all_matches).
func (e *Editor) insertAll(start int, cands []complete.Candidate) {
	if len(cands) == 0 {
		return
	}
	parts := make([]string, len(cands))
	for i, c := range cands {
		parts[i] = strings.TrimSuffix(c.Insert, " ")
		if c.Dir {
			parts[i] = strings.TrimSuffix(parts[i], "/")
		}
	}
	e.replace(start, e.pos, []rune(strings.Join(parts, " ")+" "))
}

// completeIntoBraces inserts the candidates as a brace expansion: the
// common prefix, then {rest,rest,...}.
func (e *Editor) completeIntoBraces() {
	start, cands := complete.Forced(e.buf, e.pos, e.source(), "file")
	if len(cands) == 0 {
		return
	}
	if len(cands) == 1 {
		e.replace(start, e.pos, []rune(cands[0].Insert))
		return
	}
	var ins []string
	for _, c := range cands {
		ins = append(ins, strings.TrimRight(c.Insert, " "))
	}
	p := commonPrefix(ins)
	for i := range ins {
		ins[i] = ins[i][len(p):]
	}
	e.replace(start, e.pos, []rune(p+"{"+strings.Join(ins, ",")+"}"))
}

func commonPrefix(s []string) string {
	p := s[0]
	for _, x := range s[1:] {
		for !strings.HasPrefix(x, p) {
			p = p[:len(p)-1]
		}
	}
	return p
}

// completeHistoryWords completes the word before point from the words of
// recent history entries.
func (e *Editor) completeHistoryWords() {
	var words []string
	from := -1
	for n := 0; n < 1000; n++ {
		cmd, p, ok := e.hist.Older("", from)
		if !ok {
			break
		}
		from = p
		words = append(words, histWords(cmd)...)
	}
	start, cands := complete.Words(e.buf, e.pos, words)
	e.applyCompletions(start, cands)
}

// globExpandWord replaces the word with the files its pattern matches.
func (e *Editor) globExpandWord() {
	start, cands := complete.Forced(e.buf, e.pos, e.source(), "glob-expand")
	e.insertAll(start, cands)
}

// historyExpand performs history expansion on the line (bash: history -p).
func (e *Editor) historyExpand() {
	if e.sh.HistExpand == nil || !strings.ContainsAny(string(e.buf), "!^") {
		return
	}
	if out, ok := e.sh.HistExpand(string(e.buf)); ok && out != string(e.buf) {
		e.buf = []rune(out)
		e.pos = len(e.buf)
	}
}

// reReadInit applies the inputrc again, on top of the current bindings, as
// readline's re-read-init-file does.
func (e *Editor) reReadInit() {
	if e.sh.ReReadInit == nil {
		return
	}
	e.sh.ReReadInit(e.sh.Vi)
	for seq := range e.sh.Bindings {
		e.addPrefixes(seq)
	}
}

// displayShellVersion prints bash's version under the line, which stays,
// and continues editing below, as bash's display-shell-version does.
func (e *Editor) displayShellVersion() {
	if e.sh.Version == "" {
		return
	}
	e.finish()
	e.write(e.content("").out.String() + "\x1b[0m\r\nGNU bash, version " + e.sh.Version + "\r\n")
	e.cursorRow = 0
}

// lowerKey is the key with its letter lowercased (do-lowercase-version).
func lowerKey(k Key) Key {
	if k.Rune != 0 {
		k.Rune = unicode.ToLower(k.Rune)
		return k
	}
	if rest, ok := strings.CutPrefix(k.Name, "M-"); ok && len(rest) == 1 {
		k.Name = "M-" + strings.ToLower(rest)
	}
	return k
}
