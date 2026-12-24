package editor

import "unicode"

// vi command mode, following readline's vi-command keymap for the common
// commands. Insert mode uses the regular key handling.
type viState struct {
	normal   bool
	count    int
	op       rune // pending operator: d, c, y
	opCount  int
	waitChar rune // f, F, t, T, r waiting for their character
	lastFind rune // last f/F/t/T, for ; and ,
	findChar rune
}

const (
	cursorBar   = "\x1b[6 q"
	cursorBlock = "\x1b[2 q"
	cursorReset = "\x1b[0 q"
)

func (e *Editor) viEnterNormal() {
	e.vi.normal = true
	e.vi.count, e.vi.op, e.vi.waitChar = 0, 0, 0
	if e.pos > 0 {
		e.pos--
	}
}

func (e *Editor) viInsert(pos int) {
	e.vi.normal = false
	e.pos = min(max(pos, 0), len(e.buf))
}

// viControl is readline's vi movement keymap for control keys.
var viControl = map[string]string{
	"C-g": "abort", "C-h": "backward-char", "backspace": "backward-char",
	"C-k": "kill-line", "C-l": "clear-screen", "C-n": "next-history", "C-p": "previous-history",
	"C-r": "reverse-search-history", "C-s": "forward-search-history", "C-t": "transpose-chars",
	"C-u": "unix-line-discard", "C-w": "unix-word-rubout", "C-y": "yank", "C-_": "undo",
}

// viKey handles a key in command mode.
func (e *Editor) viKey(k Key) result {
	v := &e.vi
	if v.waitChar != 0 {
		c := v.waitChar
		v.waitChar = 0
		if k.Rune == 0 {
			v.op, v.count = 0, 0
			return resNone
		}
		if c == 'r' {
			for i := 0; i < max(v.count, 1) && e.pos+i < len(e.buf); i++ {
				e.buf[e.pos+i] = k.Rune
			}
			v.count = 0
			return resNone
		}
		v.lastFind, v.findChar = c, k.Rune
		e.viMotion(c, k.Rune)
		return resNone
	}
	if k.Rune == 0 {
		switch k.Name {
		case "enter":
			return resAccept
		case "C-c":
			return resCancel
		case "C-d":
			if len(e.buf) == 0 {
				return resEOF
			}
		case "left", "right", "home", "end", "up", "down", "delete":
			return e.handleEmacs(k)
		case "esc":
			v.op, v.count = 0, 0
		}
		if name, ok := viControl[k.Name]; ok {
			v.op, v.count = 0, 0
			return actions[name](e)
		}
		return resNone
	}
	if k.Rune == ' ' && v.op == 0 {
		k.Rune = 'l'
	}

	r := k.Rune
	if r >= '1' && r <= '9' || (r == '0' && v.count > 0) {
		v.count = v.count*10 + int(r-'0')
		return resNone
	}
	n := max(v.count, 1)

	if v.op != 0 {
		if r == v.op { // dd, cc, yy: whole line
			e.viApply(v.op, 0, len(e.buf))
			v.op, v.count = 0, 0
			return resNone
		}
		if r == 'f' || r == 'F' || r == 't' || r == 'T' {
			v.waitChar = r
			return resNone
		}
		e.viMotion(r, 0)
		return resNone
	}

	switch r {
	case 'i':
		e.viInsert(e.pos)
	case 'a':
		e.viInsert(e.pos + 1)
	case 'I':
		e.viInsert(firstNonBlank(e.buf))
	case 'A':
		e.viInsert(len(e.buf))
	case 'd', 'c', 'y':
		v.op, v.opCount = r, v.count
		v.count = 0
		return resNone
	case 'D':
		e.viApply('d', e.pos, len(e.buf))
	case 'C':
		e.viApply('c', e.pos, len(e.buf))
	case 'S':
		e.viApply('c', 0, len(e.buf))
	case 'x':
		e.viApply('d', e.pos, min(e.pos+n, len(e.buf)))
	case 'X':
		e.viApply('d', max(e.pos-n, 0), e.pos)
	case 's':
		e.viApply('c', e.pos, min(e.pos+n, len(e.buf)))
	case 'r', 'f', 'F', 't', 'T':
		v.waitChar = r
		return resNone
	case '~':
		for i := 0; i < n && e.pos < len(e.buf); i++ {
			c := e.buf[e.pos]
			if unicode.IsUpper(c) {
				e.buf[e.pos] = unicode.ToLower(c)
			} else {
				e.buf[e.pos] = unicode.ToUpper(c)
			}
			e.pos++
		}
		e.clampNormal()
	case 'p':
		if len(e.yank) > 0 {
			at := min(e.pos+1, len(e.buf))
			if len(e.buf) == 0 {
				at = 0
			}
			for range n {
				e.pos = at
				e.insert(e.yank...)
				at = e.pos
			}
			e.pos--
		}
	case 'P':
		for range n {
			e.insert(e.yank...)
		}
		e.pos = max(e.pos-1, 0)
	case 'u':
		e.undoLast()
		e.clampNormal()
	case 'k', '-':
		e.historyMove(1)
		e.clampNormal()
	case 'j', '+':
		e.historyMove(-1)
		e.clampNormal()
	default:
		e.viMotion(r, 0)
	}
	v.count = 0
	return resNone
}

// viMotion moves the cursor, or applies the pending operator to the range
// the motion covers.
func (e *Editor) viMotion(r, ch rune) {
	v := &e.vi
	n := max(v.count, 1) * max(v.opCount, 1)
	target, inclusive, ok := e.viTarget(r, ch, n)
	if !ok {
		v.op, v.opCount, v.count = 0, 0, 0
		return
	}
	if v.op != 0 {
		// cw on a word changes to its end, like ce
		if v.op == 'c' && (r == 'w' || r == 'W') && e.pos < len(e.buf) && !unicode.IsSpace(e.buf[e.pos]) {
			target, inclusive, _ = e.viTarget(r+('e'-'w'), 0, n)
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
