// SPDX-License-Identifier: GPL-3.0-only

package editor

import (
	"strconv"
	"strings"
)

// layout is the result of drawing the prompt and buffer.
type layout struct {
	out                  strings.Builder
	row, col             int // current position, relative to the prompt row
	cursorRow, cursorCol int
	cols                 int
	cur                  style
	theme                *Theme
}

// put draws one rune, wrapping explicitly at the right margin. Tabs, control
// characters and wide characters are laid out like readline does, so the
// PS0 overlay covers exactly the rows readline drew.
func (l *layout) put(r rune, s style) {
	if r == '\n' {
		l.setStyle(stPlain)
		l.out.WriteString("\x1b[K\r\n")
		l.row++
		l.col = 0
		return
	}
	if r == '\t' {
		n := 8 - l.col%8
		for range n {
			l.put(' ', s)
		}
		return
	}
	w := runeWidth(r)
	if l.col+w > l.cols {
		l.wrap()
	}
	l.setStyle(s)
	if r < 0x20 || r == 0x7f {
		l.out.WriteByte('^')
		l.out.WriteRune(r ^ 0x40)
	} else {
		l.out.WriteRune(r)
	}
	l.col += w
	if l.col >= l.cols {
		l.wrap()
	}
}

func (l *layout) wrap() {
	l.out.WriteString("\r\n")
	l.row++
	l.col = 0
}

func (l *layout) setStyle(s style) {
	if s != l.cur {
		l.out.WriteString(l.theme[s])
		l.cur = s
	}
}

// rows is the number of screen rows used so far.
func (l *layout) rows() int {
	if l.col == 0 && l.row > 0 {
		return l.row
	}
	return l.row + 1
}

// content draws prompt, buffer and optionally the ghost text.
func (e *Editor) content(ghost string) *layout {
	l := &layout{cols: e.cols, theme: &e.theme}
	l.out.WriteString(e.prompt)
	l.cur = stPlain
	l.out.WriteString(e.theme[stPlain])
	l.col = e.promptWidth % e.cols
	l.row = e.promptWidth / e.cols
	if l.col == 0 && l.row > 0 {
		l.row--
		l.wrap()
	}
	if e.ns != nil { // the search string after the prompt
		for _, r := range append([]rune{e.ns.pchar}, e.ns.text...) {
			l.put(r, stPlain)
		}
		l.cursorRow, l.cursorCol = l.row, l.col
		l.setStyle(stPlain)
		return l
	}
	st := e.hl.styles(e.buf)
	for i, r := range e.buf {
		if i == e.pos {
			l.cursorRow, l.cursorCol = l.row, l.col
		}
		l.put(r, st[i])
	}
	if e.pos == len(e.buf) {
		l.cursorRow, l.cursorCol = l.row, l.col
	}
	if ghost != "" {
		if i := strings.IndexByte(ghost, '\n'); i >= 0 {
			ghost = ghost[:i] + " …"
		}
		for _, r := range ghost {
			l.put(r, stGhost)
		}
	}
	l.setStyle(stPlain)
	return l
}

// render redraws everything from the prompt row down and places the cursor.
func (e *Editor) render() {
	var out strings.Builder
	out.WriteString("\x1b[?25l")
	out.WriteString(e.toPrompt())

	l := e.content(e.ghost)
	out.WriteString(l.out.String())
	out.WriteString("\x1b[K")
	var below []string
	belowCursor, belowCol := -1, 0
	maxRows := max(e.rows-l.rows()-1, 3)
	switch {
	case e.search != nil:
		below, belowCol = e.search.lines(e.cols, maxRows, &e.theme)
		belowCursor = 0
	case e.menu != nil:
		below = e.menu.lines(e.cols, maxRows, &e.theme)
	}
	last := l.row
	fresh := l.col == 0 && l.row > 0 // after an exact wrap: at the start of an empty row
	firstBelow := last + 1
	if fresh {
		firstBelow = last
	}
	for i, line := range below {
		if !fresh || i > 0 {
			out.WriteString("\r\n")
			last++
		}
		out.WriteString(line)
		out.WriteString("\x1b[0m\x1b[K")
	}
	out.WriteString("\x1b[J")

	// back to the cursor
	row, col := l.cursorRow, l.cursorCol
	if belowCursor >= 0 && len(below) > 0 {
		row, col = firstBelow+belowCursor, belowCol
	}
	out.WriteString(up(last - row))
	out.WriteString("\r")
	if col > 0 {
		out.WriteString("\x1b[" + strconv.Itoa(col) + "C")
	}
	if e.sh.Vi {
		if e.vi.normal {
			out.WriteString(cursorBlock)
		} else {
			out.WriteString(cursorBar)
		}
	}
	out.WriteString("\x1b[?25h")
	e.cursorRow = row
	e.write(out.String())
}

// finish clears everything from the prompt row down and leaves the cursor at
// its column 0, where readline redraws the prompt and the final line.
func (e *Editor) finish() {
	reset := ""
	if e.sh.Vi {
		reset = cursorReset
	}
	e.write(e.toPrompt() + "\x1b[J" + reset)
	e.cursorRow = 0
}

// cancelled leaves the line on screen followed by ^C, like readline, and
// moves to the next row.
func (e *Editor) cancelled() {
	l := e.content("")
	e.write(e.toPrompt() + l.out.String() + "^C\x1b[K\r\n\x1b[J")
	e.cursorRow = 0
}

// overlay is printed through PS0 after readline has redrawn the accepted
// line plain and moved to the next row: it moves up over those rows and
// repaints them highlighted.
func (e *Editor) overlay() string {
	if strings.Contains(string(e.buf), "\n") {
		return "" // PS0 expands once per command in a multi-line buffer
	}
	l := e.content("")
	n := l.rows()
	if n >= e.rows {
		return ""
	}
	s := up(n) + "\r" + l.out.String() + "\x1b[K"
	if l.col != 0 || l.row == 0 {
		s += "\r\n"
	}
	return s
}

// toPrompt moves the cursor to the start of the prompt row.
func (e *Editor) toPrompt() string { return up(e.cursorRow) + "\r" }

// clear clears the screen with seq; the prompt row is the top one.
func (e *Editor) clear(seq string) {
	e.write(seq)
	e.cursorRow = 0
}

func (e *Editor) write(s string) {
	if e.tty != nil {
		e.tty.Write([]byte(s))
	}
}

func up(n int) string {
	if n <= 0 {
		return ""
	}
	return "\x1b[" + strconv.Itoa(n) + "A"
}
