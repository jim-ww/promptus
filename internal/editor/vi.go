// SPDX-License-Identifier: GPL-3.0-only

package editor

import (
	"strconv"
	"strings"
	"unicode"
)

// vi command mode, as readline's: keys are looked up in bash's vi-command
// keymap (readline's defaults otherwise) and run by function name. Insert
// mode uses the regular key handling with the vi-insert keymap.
type viState struct {
	normal     bool
	count      int
	countKeys  []Key // keys of the count being typed, for redo
	op         rune  // pending operator: d, c, y
	opCount    int
	waitChar   rune // f, F, t, T, r, m, ` waiting for their character
	lastFind   rune // last f/F/t/T, for ; and ,
	findChar   rune
	marks      map[rune]int
	rec        []Key // keys of the change being made, for redo
	lastChange []Key
	replace    bool   // R: typed characters replace
	replOrig   []rune // the line when R started
}

const (
	cursorBar   = "\x1b[6 q"
	cursorBlock = "\x1b[2 q"
	cursorReset = "\x1b[0 q"
)

// viDefault is readline's vi movement keymap (vi_keymap.c) with bash's
// additions (bashline.c): v, and its own *, =, \ completion.
var viDefault = map[string]string{
	"C-d": "vi-eof-maybe", "C-g": "abort", "C-h": "backward-char", "backspace": "backward-char",
	"C-j": "accept-line", "enter": "accept-line", "C-k": "kill-line", "C-l": "clear-screen",
	"C-n": "next-history", "C-p": "previous-history", "C-q": "quoted-insert", "C-v": "quoted-insert",
	"C-r": "reverse-search-history", "C-s": "forward-search-history", "C-t": "transpose-chars",
	"C-u": "unix-line-discard", "C-w": "vi-unix-word-rubout", "C-y": "yank", "C-_": "vi-undo",
	"SPC": "forward-char", "#": "insert-comment", "$": "end-of-line", "%": "vi-match", "&": "vi-tilde-expand",
	"*": "bash-vi-complete", "+": "next-history", ",": "vi-char-search", "-": "previous-history",
	".": "vi-redo", "/": "vi-search", "0": "beginning-of-line", ";": "vi-char-search", "=": "bash-vi-complete",
	"?": "vi-search", "A": "vi-append-eol", "B": "vi-prev-word", "C": "vi-change-to", "D": "vi-delete-to",
	"E": "vi-end-word", "F": "vi-char-search", "G": "vi-fetch-history", "I": "vi-insert-beg",
	"N": "vi-search-again", "P": "vi-put", "R": "vi-replace", "S": "vi-subst", "T": "vi-char-search",
	"U": "revert-line", "W": "vi-next-word", "X": "vi-rubout", "Y": "vi-yank-to", "\\": "bash-vi-complete",
	"^": "vi-first-print", "_": "vi-yank-arg", "`": "vi-goto-mark", "a": "vi-append-mode", "b": "vi-prev-word",
	"c": "vi-change-to", "d": "vi-delete-to", "e": "vi-end-word", "f": "vi-char-search", "h": "backward-char",
	"i": "vi-insertion-mode", "j": "next-history", "k": "previous-history", "l": "forward-char",
	"m": "vi-set-mark", "n": "vi-search-again", "p": "vi-put", "r": "vi-change-char", "s": "vi-subst",
	"t": "vi-char-search", "u": "vi-undo", "v": "vi-edit-and-execute-command", "w": "vi-next-word",
	"x": "vi-delete", "y": "vi-yank-to", "|": "vi-column", "~": "vi-change-case",
	"left": "backward-char", "right": "forward-char", "up": "previous-history", "down": "next-history",
	"home": "beginning-of-line", "end": "end-of-line", "delete": "delete-char",
}

// viMotions are the functions that move the cursor, by the vi key they
// stand for; an upper case key picks the second one (w W, ...).
var viMotions = map[string][2]rune{
	"backward-char": {'h'}, "forward-char": {'l'}, "vi-next-word": {'w', 'W'}, "vi-prev-word": {'b', 'B'},
	"vi-end-word": {'e', 'E'}, "beginning-of-line": {'0'}, "vi-first-print": {'^'}, "end-of-line": {'$'},
	"vi-column": {'|'}, "vi-char-search": {'f'}, "vi-match": {'%'}, "vi-goto-mark": {'`'},
}

// viOperators take a motion.
var viOperators = map[string]rune{"vi-delete-to": 'd', "vi-change-to": 'c', "vi-yank-to": 'y'}

// viChanges start a change that . repeats.
var viChanges = map[string]bool{
	"vi-delete-to": true, "vi-change-to": true, "vi-delete": true, "vi-rubout": true, "vi-subst": true,
	"vi-change-char": true, "vi-change-case": true, "vi-put": true, "vi-insertion-mode": true,
	"vi-append-mode": true, "vi-insert-beg": true, "vi-append-eol": true, "vi-replace": true,
}

func (e *Editor) viEnterNormal() {
	e.vi.normal = true
	e.vi.count, e.vi.op, e.vi.waitChar, e.vi.countKeys = 0, 0, 0, nil
	if e.vi.replace {
		e.vi.replace, e.overwrite = false, false
	}
	if e.pos > 0 {
		e.pos--
	}
}

func (e *Editor) viInsert(pos int) {
	e.vi.normal = false
	e.pos = min(max(pos, 0), len(e.buf))
}

func (e *Editor) viBinding(k Key) string {
	if e.sh.ViBindings != nil {
		return e.sh.ViBindings[k.String()]
	}
	return viDefault[k.String()]
}

// viRune is the vi key a function stands for, for motions and operators.
func viRune(name string, k Key) rune {
	if name == "vi-char-search" && strings.ContainsRune("fFtT;,", k.Rune) {
		return k.Rune
	}
	m := viMotions[name]
	if m[1] != 0 && k.Rune != 0 && unicode.IsUpper(k.Rune) {
		return m[1]
	}
	return m[0]
}

// viKey handles a key in command mode.
func (e *Editor) viKey(k Key) result {
	v := &e.vi
	if v.rec != nil { // the rest of a change (motion, character), for redo
		v.rec = append(v.rec, k)
	}
	if v.waitChar != 0 {
		return e.viChar(k)
	}
	if k.Name == "C-c" {
		return resCancel
	}
	if k.Name == "C-d" && len(e.buf) == 0 {
		return resEOF
	}
	if k.Name == "esc" {
		v.op, v.count, v.countKeys = 0, 0, nil
		return resNone
	}
	name := e.viBinding(k)
	if name == "vi-arg-digit" || k.Rune >= '1' && k.Rune <= '9' && (name == "" || name == "vi-arg-digit") ||
		k.Rune == '0' && v.count > 0 {
		v.count = min(v.count*10+int(k.Rune-'0'), maxArg)
		v.countKeys = append(v.countKeys, k)
		return resNone
	}
	n := max(v.count, 1)
	explicit := v.count > 0

	if v.op != 0 {
		v.countKeys = nil                                                // recorded with the operator
		if op := viRune(name, k); op == 0 && viOperators[name] == v.op { // dd, cc, yy: whole line
			e.viApply(v.op, 0, len(e.buf))
			v.op, v.count = 0, 0
			return resNone
		} else if op == 'f' || op == 'F' || op == 't' || op == 'T' || op == '`' {
			v.waitChar = op
			return resNone
		} else if op != 0 {
			e.viMotion(op, 0)
			return resNone
		}
		v.op, v.opCount, v.count = 0, 0, 0 // not a motion
		return resNone
	}
	if viChanges[name] && v.rec == nil {
		v.rec = append(append([]Key{}, v.countKeys...), k)
	}
	v.countKeys = nil
	defer func() {
		if v.waitChar == 0 { // else the count is for the character's command
			v.count = 0
		}
	}()

	if f := viActions[name]; f != nil {
		return f(e, viCmd{name, k, n, explicit})
	}
	if _, ok := viMotions[name]; ok {
		e.viMotion(viRune(name, k), 0)
		return resNone
	}
	if f := actions[name]; f != nil {
		return f(e)
	}
	return resNone
}

// viCmd is a command mode key and its count.
type viCmd struct {
	name     string // the function the key is bound to
	k        Key
	n        int  // count, 1 without
	explicit bool // a count was typed
}

type viAction func(*Editor, viCmd) result

// viDo adapts a function that never ends the edit.
func viDo(f func(*Editor, viCmd)) viAction {
	return func(e *Editor, c viCmd) result { f(e, c); return resNone }
}

// viActions are the functions command mode runs itself; motions and other
// functions run as in insert mode.
var viActions map[string]viAction

func init() {
	waitChar := func(r rune) viAction {
		return viDo(func(e *Editor, c viCmd) { e.vi.waitChar = r })
	}
	operator := viDo(func(e *Editor, c viCmd) {
		op := viOperators[c.name]
		if unicode.IsUpper(c.k.Rune) { // D, C, Y: to the end of the line
			e.viApply(op, e.pos, len(e.buf))
			return
		}
		e.vi.op, e.vi.opCount = op, e.vi.count
		e.vi.count = 0
	})
	undo := viDo(func(e *Editor, c viCmd) { e.undoLast(); e.clampNormal() })
	history := viDo(func(e *Editor, c viCmd) {
		d := 1
		if c.name == "next-history" {
			d = -1
		}
		for range c.n {
			e.historyMove(d)
		}
		e.pos = 0
	})
	// vi_mode.c rl_vi_search: / older, ? newer
	search := func(e *Editor, c viCmd) result {
		dir, pchar := -1, rune(0)
		if c.name == "non-incremental-forward-search-history" || c.name == "vi-search" && c.k.Rune == '?' {
			dir = 1
		}
		if c.k.Rune == '/' && dir < 0 || c.k.Rune == '?' && dir > 0 {
			pchar = c.k.Rune
		}
		return e.startNSearch(dir, pchar)
	}
	complete := viDo(func(e *Editor, c viCmd) {
		if e.pos < len(e.buf) && !unicode.IsSpace(e.buf[e.pos]) {
			if e.pos+1 < len(e.buf) && !unicode.IsSpace(e.buf[e.pos+1]) {
				e.pos = viWordEnd(e.buf, e.pos, true)
			}
			e.pos++
		}
		switch c.k.Rune {
		case '*':
			e.insertCompletions()
			e.viInsert(e.pos)
		case '=':
			e.listCompletions(e.completions())
		default:
			e.complete()
			e.viInsert(e.pos)
		}
	})
	editAndExecute := func(e *Editor, c viCmd) result { return e.editAndExecute() }
	accept := func(e *Editor, c viCmd) result { return resAccept }

	viActions = map[string]viAction{
		"vi-insertion-mode": viDo(func(e *Editor, c viCmd) { e.viInsert(e.pos) }),
		"vi-append-mode":    viDo(func(e *Editor, c viCmd) { e.viInsert(e.pos + 1) }),
		"vi-insert-beg":     viDo(func(e *Editor, c viCmd) { e.viInsert(firstNonBlank(e.buf)) }),
		"vi-append-eol":     viDo(func(e *Editor, c viCmd) { e.viInsert(len(e.buf)) }),
		"vi-delete-to":      operator,
		"vi-change-to":      operator,
		"vi-yank-to":        operator,
		"vi-subst": viDo(func(e *Editor, c viCmd) {
			if unicode.IsUpper(c.k.Rune) {
				e.viApply('c', 0, len(e.buf))
			} else {
				e.viApply('c', e.pos, min(e.pos+c.n, len(e.buf)))
			}
		}),
		"vi-delete":      viDo(func(e *Editor, c viCmd) { e.viApply('d', e.pos, min(e.pos+c.n, len(e.buf))) }),
		"vi-rubout":      viDo(func(e *Editor, c viCmd) { e.viApply('d', max(e.pos-c.n, 0), e.pos) }),
		"vi-change-char": waitChar('r'),
		"vi-set-mark":    waitChar('m'),
		"vi-goto-mark":   waitChar('`'),
		"vi-char-search": viDo(func(e *Editor, c viCmd) {
			if r := viRune(c.name, c.k); r == ';' || r == ',' {
				e.viMotion(r, 0)
			} else {
				e.vi.waitChar = r
			}
		}),
		"vi-change-case": viDo(func(e *Editor, c viCmd) {
			for i := 0; i < c.n && e.pos < len(e.buf); i++ {
				r := e.buf[e.pos]
				if unicode.IsUpper(r) {
					e.buf[e.pos] = unicode.ToLower(r)
				} else {
					e.buf[e.pos] = unicode.ToUpper(r)
				}
				e.pos++
			}
			e.clampNormal()
		}),
		"vi-put": viDo(func(e *Editor, c viCmd) {
			if len(e.yank) == 0 {
				return
			}
			if !unicode.IsUpper(c.k.Rune) && e.pos < len(e.buf) {
				e.pos++
			}
			for range c.n {
				e.insert(e.yank...)
			}
			e.pos = max(e.pos-1, 0)
		}),
		"vi-undo":          undo,
		"undo":             undo,
		"revert-line":      viDo(func(e *Editor, c viCmd) { e.revertLine(); e.clampNormal() }),
		"previous-history": history,
		"next-history":     history,
		"vi-redo":          func(e *Editor, c viCmd) result { return e.viRedo(c.explicit, c.n) },
		"vi-replace": viDo(func(e *Editor, c viCmd) {
			e.vi.replace, e.vi.replOrig = true, append([]rune{}, e.buf...)
			e.overwrite = true
			e.viInsert(e.pos)
		}),
		"vi-fetch-history": viDo(func(e *Editor, c viCmd) {
			if !c.explicit {
				e.beginningOfHistory()
				e.pos = 0
			} else if e.sh.HistExpand != nil {
				if line, ok := e.sh.HistExpand("!" + strconv.Itoa(c.n)); ok {
					e.buf, e.pos = []rune(line), 0
				}
			}
		}),
		"vi-search":                              search,
		"non-incremental-reverse-search-history": search,
		"non-incremental-forward-search-history": search,
		// rl_vi_search_again: n older, N newer, as patterns
		"vi-search-again": viDo(func(e *Editor, c viCmd) {
			if c.k.Rune == 'N' {
				e.nsSearch("", 1, true, false)
			} else {
				e.nsSearch("", -1, c.k.Rune == 'n', false)
			}
		}),
		"vi-yank-arg": viDo(func(e *Editor, c viCmd) {
			e.viInsert(e.pos + 1)
			e.insert(' ')
			w := -1
			if c.explicit {
				w = c.n - 1 // vi counts words from 1
			}
			if cmd, _, ok := e.hist.Older("", -1); ok {
				if s, ok := nthWord(cmd, w); ok {
					e.insert([]rune(s)...)
				}
			}
		}),
		"bash-vi-complete":            complete,
		"vi-complete":                 complete,
		"vi-tilde-expand":             viDo(func(e *Editor, c viCmd) { e.tildeExpand(); e.viInsert(e.pos) }),
		"vi-edit-and-execute-command": editAndExecute,
		"edit-and-execute-command":    editAndExecute,
		"vi-eof-maybe":                accept,
		"accept-line":                 accept,
		"vi-unix-word-rubout":         func(e *Editor, c viCmd) result { return actions["unix-word-rubout"](e) },
		"vi-movement-mode":            viDo(func(e *Editor, c viCmd) {}),
	}
}

// viChar handles the character after r, f, F, t, T, m and `.
func (e *Editor) viChar(k Key) result {
	v := &e.vi
	c := v.waitChar
	v.waitChar = 0
	if k.Rune == 0 {
		v.op, v.count = 0, 0
		return resNone
	}
	switch c {
	case 'r':
		end := min(e.pos+max(v.count, 1), len(e.buf))
		for i := e.pos; i < end; i++ {
			e.buf[i] = k.Rune
		}
		e.pos = max(end-1, e.pos) // on the last character changed
		v.count = 0
	case 'm':
		if v.marks == nil {
			v.marks = map[rune]int{}
		}
		v.marks[k.Rune] = e.pos
		v.count = 0
	case '`':
		e.viMotion('`', k.Rune)
	default:
		v.lastFind, v.findChar = c, k.Rune
		e.viMotion(c, k.Rune)
	}
	return resNone
}

// viRedo repeats the last change (vi-redo), with a new count if given.
func (e *Editor) viRedo(explicit bool, n int) result {
	keys := e.vi.lastChange
	if len(keys) == 0 {
		return resNone
	}
	e.vi.count = 0
	if explicit { // the new count replaces the recorded one
		i := 0
		for i < len(keys) && keys[i].Rune >= '0' && keys[i].Rune <= '9' {
			i++
		}
		var cnt []Key
		for _, d := range strconv.Itoa(n) {
			cnt = append(cnt, Key{Rune: d})
		}
		keys = append(cnt, keys[i:]...)
	}
	if r := e.replay(keys); r != resNone {
		return r
	}
	if !e.vi.normal { // the change ended in insert mode: leave it, as Esc did
		e.viEnterNormal()
	}
	return resNone
}

// viMotion moves the cursor, or applies the pending operator to the range
// the motion covers.
func (e *Editor) viMotion(r, ch rune) {
	v := &e.vi
	n := min(max(v.count, 1)*max(v.opCount, 1), maxArg)
	target, inclusive, ok := e.viTarget(r, ch, n)
	if !ok {
		v.op, v.opCount, v.count = 0, 0, 0
		return
	}
	if v.op != 0 {
		if v.op == 'c' && (r == 'w' || r == 'W') {
			target = cwEnd(e.buf, e.pos, target)
		}
		start, end := min(e.pos, target), max(e.pos, target)
		if inclusive {
			end++
		}
		e.viApply(v.op, start, min(end, len(e.buf)))
		v.op, v.opCount, v.count = 0, 0, 0
		return
	}
	e.pos = target
	e.clampNormal()
	v.count = 0
}

// cwEnd is where cw and cW stop, given where w or W would move: the end of
// the word, not the blanks after it, and at least one character
// (vi_mode.c _rl_vi_domove_motion_cleanup).
func cwEnd(b []rune, start, t int) int {
	if t > start && t < len(b) && !isSpace(b[t]) {
		t--
	}
	for t > start && t < len(b) && isSpace(b[t]) {
		t--
	}
	if t == start {
		return min(start+1, len(b))
	}
	if t < len(b)-1 && !isSpace(b[t]) {
		t++
	}
	return t
}

func (e *Editor) viTarget(r, ch rune, n int) (target int, inclusive, ok bool) {
	b, p := e.buf, e.pos
	switch r {
	case 'h':
		return max(p-n, 0), false, true
	case 'l', ' ':
		return min(p+n, len(b)), false, true
	case '0':
		return 0, false, true
	case '^':
		return firstNonBlank(b), false, true
	case '$':
		return len(b), false, true
	case 'w', 'W':
		for range n {
			p = viWordStart(b, p, r == 'W')
		}
		return p, false, true
	case 'b', 'B':
		for range n {
			p = viPrevWordStart(b, p, r == 'B')
		}
		return p, false, true
	case 'e', 'E':
		for range n {
			p = viWordEnd(b, p, r == 'E')
		}
		return p, true, true
	case 'f', 'F', 't', 'T':
		return viFind(b, p, r, ch, n)
	case '|':
		return min(max(n-1, 0), len(b)), false, true
	case '%':
		return viMatch(b, p)
	case '`':
		if m, ok := e.vi.marks[ch]; ok {
			return min(m, len(b)), false, true
		}
		return 0, false, false
	case ';', ',':
		f := e.vi.lastFind
		if f == 0 {
			return 0, false, false
		}
		if r == ',' {
			f = map[rune]rune{'f': 'F', 'F': 'f', 't': 'T', 'T': 't'}[f]
		}
		return viFind(b, p, f, e.vi.findChar, n)
	}
	return 0, false, false
}

// viMatch finds the bracket matching the one at p, or after p on the line.
func viMatch(b []rune, p int) (int, bool, bool) {
	pairs := map[rune]rune{'(': ')', '[': ']', '{': '}', ')': '(', ']': '[', '}': '{'}
	for p < len(b) && pairs[b[p]] == 0 {
		p++
	}
	if p >= len(b) {
		return 0, false, false
	}
	open, close := b[p], pairs[b[p]]
	dir := 1
	if strings.ContainsRune(")]}", open) {
		dir = -1
	}
	depth := 0
	for i := p; i >= 0 && i < len(b); i += dir {
		switch b[i] {
		case open:
			depth++
		case close:
			if depth--; depth == 0 {
				return i, true, true
			}
		}
	}
	return 0, false, false
}

func viFind(b []rune, p int, r, ch rune, n int) (int, bool, bool) {
	switch r {
	case 'f', 't':
		i := p
		for range n {
			i++
			for i < len(b) && b[i] != ch {
				i++
			}
			if i >= len(b) {
				return 0, false, false
			}
		}
		if r == 't' {
			i--
		}
		return i, true, true
	case 'F', 'T':
		i := p
		for range n {
			i--
			for i >= 0 && b[i] != ch {
				i--
			}
			if i < 0 {
				return 0, false, false
			}
		}
		if r == 'T' {
			i++
		}
		return i, false, true
	}
	return 0, false, false
}

// viApply runs operator op on buf[start:end].
func (e *Editor) viApply(op rune, start, end int) {
	if start > end {
		return
	}
	e.yank = append([]rune{}, e.buf[start:end]...)
	switch op {
	case 'y':
		e.pos = start
	case 'd':
		e.buf = append(e.buf[:start], e.buf[end:]...)
		e.pos = start
		e.clampNormal()
	case 'c':
		e.buf = append(e.buf[:start], e.buf[end:]...)
		e.viInsert(start)
	}
}

// clampNormal keeps the cursor on a character, as in vi command mode.
func (e *Editor) clampNormal() {
	if e.vi.normal && e.pos >= len(e.buf) {
		e.pos = max(len(e.buf)-1, 0)
	}
}

func firstNonBlank(b []rune) int {
	i := 0
	for i < len(b) && unicode.IsSpace(b[i]) {
		i++
	}
	return i
}

// class of a rune for vi word motions: 0 blank, 1 word, 2 punctuation; with
// big (W, B, E) every non-blank is one class.
func class(r rune, big bool) int {
	switch {
	case unicode.IsSpace(r):
		return 0
	case big || r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r):
		return 1
	}
	return 2
}

func viWordStart(b []rune, i int, big bool) int {
	if i >= len(b) {
		return len(b)
	}
	c := class(b[i], big)
	for i < len(b) && c != 0 && class(b[i], big) == c {
		i++
	}
	for i < len(b) && class(b[i], big) == 0 {
		i++
	}
	return i
}

func viPrevWordStart(b []rune, i int, big bool) int {
	i--
	for i > 0 && class(b[i], big) == 0 {
		i--
	}
	if i <= 0 {
		return 0
	}
	c := class(b[i], big)
	for i > 0 && class(b[i-1], big) == c {
		i--
	}
	return i
}

func viWordEnd(b []rune, i int, big bool) int {
	i++
	for i < len(b) && class(b[i], big) == 0 {
		i++
	}
	if i >= len(b) {
		return max(len(b)-1, 0)
	}
	c := class(b[i], big)
	for i+1 < len(b) && class(b[i+1], big) == c {
		i++
	}
	return i
}
