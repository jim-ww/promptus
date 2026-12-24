// Package editor implements the interactive line editor.
package editor

import (
	"bytes"
	"strings"
	"unicode"

	"promptus/internal/complete"
	"promptus/internal/history"
	"promptus/internal/tty"
)

// Shell is the editor's view of bash state.
type Shell struct {
	Cwd       string
	IsCommand func(name string) bool
	Commands  func() []string
	Vars      func() []string
	AutoCD    bool

	Theme       Theme
	Autosuggest bool
	Vi          bool // bash's editing mode is vi

	// user `bind -x` widgets: key → index for RunWidget, which runs the
	// widget in bash with READLINE_LINE/READLINE_POINT and returns them
	Widgets   map[string]int
	RunWidget func(i int, line string, point int) (string, int, error)

	// programmable completion (bash `complete` specs), run in bash
	WordBreaks   string
	Programmable func(complete.Request) (complete.Result, error)
}

type Editor struct {
	tty   *tty.TTY
	hist  *history.History
	sh    Shell
	hl    *highlighter
	theme Theme

	prompt      string // last line of the prompt, without \001/\002 markers
	promptWidth int
	buf         []rune
	pos         int
	ghost       string
	menu        *menu
	search      *search
	cols, rows  int
	cursorRow   int // cursor row relative to the prompt row

	vi       viState
	yank     []rune // last killed or yanked text
	undo     []snapshot
	inserted bool // last key inserted text (consecutive inserts are one undo step)

	// history search (Up/Down)
	histQuery   []rune
	histMatches []string
	histIdx     int
}

type snapshot struct {
	buf []rune
	pos int
}

func New(t *tty.TTY, h *history.History) *Editor {
	return &Editor{tty: t, hist: h}
}

// Outcome of an edit.
type Outcome int

const (
	Accept Outcome = iota
	Cancel
	EOF // C-d on an empty line
)

type result int

const (
	resNone result = iota
	resAccept
	resCancel
	resEOF
)

// Edit takes over the terminal. bash has cleared the prompt's last line and
// left the cursor at its column 0; prompt is the expanded prompt, line and
// point readline's buffer, key an optional first key ("up", "down", "tab")
// that started the editor. It returns the final line, the outcome, and an
// escape sequence that repaints the accepted line highlighted once readline
// has redrawn it plain (for PS0).
func (e *Editor) Edit(sh Shell, prompt, line string, point int, key string) (string, Outcome, string, error) {
	if i := strings.LastIndexByte(prompt, '\n'); i >= 0 {
		prompt = prompt[i+1:]
	}
	e.sh = sh
	e.theme = sh.Theme
	e.hl = &highlighter{isCommand: sh.IsCommand, cwd: sh.Cwd, paths: map[string]bool{}}
	e.prompt, e.promptWidth = visible(prompt)
	e.buf = []rune(line)
	e.pos = min(max(point, 0), len(e.buf))
	e.menu = nil
	e.search = nil
	e.histIdx = -1
	e.vi = viState{}
	e.undo = e.undo[:0]
	e.inserted = false
	e.cursorRow = 0
	e.cols, e.rows = e.tty.Size()

	if err := e.tty.Raw(); err != nil {
		return line, Accept, "", err
	}
	defer e.tty.Restore()

	if key != "" {
		if r := e.handle(Key{Name: key}); r != resNone {
			return e.done(r)
		}
	}
	e.suggest()
	e.render()

	for {
		k, err := readKey(e.tty)
		if err != nil {
			e.finish()
			return string(e.buf), Accept, "", err
		}
		if r := e.handle(k); r != resNone {
			return e.done(r)
		}
		e.suggest()
		e.render()
	}
}

func (e *Editor) done(r result) (string, Outcome, string, error) {
	if e.sh.Vi && r != resAccept {
		defer e.tty.Write([]byte(cursorReset))
	}
	switch r {
	case resCancel:
		e.cancelled()
		return "", Cancel, "", nil
	case resEOF:
		// leave the empty prompt; bash prints "exit" after it
		e.tty.Write([]byte(up(e.cursorRow) + "\r" + e.content("").out.String() + "\x1b[J"))
		return "", EOF, "", nil
	}
	ps0 := e.overlay()
	e.finish()
	return string(e.buf), Accept, ps0, nil
}

// handle processes a key, recording an undo step when it changes the buffer.
func (e *Editor) handle(k Key) result {
	before := snapshot{append([]rune{}, e.buf...), e.pos}
	r := e.dispatch(k)
	isInsert := k.Rune != 0 && e.search == nil && !e.vi.normal
	if k.Name != "C-_" && !(e.vi.normal && k.Rune == 'u') && string(before.buf) != string(e.buf) {
		if !isInsert || !e.inserted {
			e.undo = append(e.undo, before)
		}
	}
	e.inserted = isInsert
	return r
}

func (e *Editor) undoLast() {
	if n := len(e.undo); n > 0 {
		s := e.undo[n-1]
		e.undo = e.undo[:n-1]
		e.buf, e.pos = s.buf, min(s.pos, len(s.buf))
	}
}

func (e *Editor) dispatch(k Key) result {
	if k.Name == "resize" {
		e.cols, e.rows = e.tty.Size()
		return resNone
	}
	if i, ok := e.sh.Widgets[k.String()]; ok && e.sh.RunWidget != nil {
		e.runWidget(i)
		return resNone
	}
	if e.search != nil {
		e.searchKey(k)
		return resNone
	}
	if k.Name != "up" && k.Name != "down" {
		e.histIdx = -1
	}
	if e.menu != nil {
		if e.menuKey(k) {
			return resNone
		}
		e.menu = nil
	}
	if e.sh.Vi {
		if e.vi.normal {
			return e.viKey(k)
		}
		if k.Name == "esc" {
			e.viEnterNormal()
			return resNone
		}
	}
	return e.handleEmacs(k)
}

// handleEmacs handles keys outside vi command mode (readline's emacs keymap;
// vi insert mode shares most of it).
func (e *Editor) handleEmacs(k Key) result {
	if k.Rune != 0 {
		e.insert(k.Rune)
		return resNone
	}
	switch k.Name {
	case "enter":
		return resAccept
	case "C-c":
		return resCancel
	case "tab":
		e.complete()
	case "C-r":
		e.startSearch()
	case "up", "C-p":
		e.historyMove(1)
	case "down", "C-n":
		e.historyMove(-1)
	case "right", "C-f":
		if !e.acceptGhost(false) {
			e.pos = min(e.pos+1, len(e.buf))
		}
	case "end", "C-e":
		if !e.acceptGhost(false) {
			e.pos = len(e.buf)
		}
	case "M-f", "C-right", "M-right":
		if !e.acceptGhost(true) {
			e.pos = wordRight(e.buf, e.pos)
		}
	case "left", "C-b":
		e.pos = max(e.pos-1, 0)
	case "home", "C-a":
		e.pos = 0
	case "M-b", "C-left", "M-left":
		e.pos = wordLeft(e.buf, e.pos)
	case "backspace", "C-h":
		if e.pos > 0 {
			e.buf = append(e.buf[:e.pos-1], e.buf[e.pos:]...)
			e.pos--
		}
	case "C-d":
		if len(e.buf) == 0 {
			return resEOF
		}
		if e.pos < len(e.buf) {
			e.buf = append(e.buf[:e.pos], e.buf[e.pos+1:]...)
		}
	case "delete":
		if e.pos < len(e.buf) {
			e.buf = append(e.buf[:e.pos], e.buf[e.pos+1:]...)
		}
	case "C-u":
		e.kill(0, e.pos)
	case "C-k":
		e.kill(e.pos, len(e.buf))
	case "C-w":
		i := e.pos
		for i > 0 && unicode.IsSpace(e.buf[i-1]) {
			i--
		}
		for i > 0 && !unicode.IsSpace(e.buf[i-1]) {
			i--
		}
		e.kill(i, e.pos)
	case "M-backspace":
		e.kill(wordLeft(e.buf, e.pos), e.pos)
	case "M-d":
		e.kill(e.pos, wordRight(e.buf, e.pos))
	case "C-y":
		e.insert(e.yank...)
	case "C-_":
		e.undoLast()
	case "C-t":
		if e.pos > 0 && len(e.buf) > 1 {
			i := min(e.pos, len(e.buf)-1)
			e.buf[i-1], e.buf[i] = e.buf[i], e.buf[i-1]
			e.pos = i + 1
		}
	case "C-l":
		e.tty.Write([]byte("\x1b[H\x1b[2J"))
		e.cursorRow = 0
	case "paste-start":
		e.paste()
	}
	return resNone
}

// runWidget hands the terminal and the buffer to a user `bind -x` widget,
// as readline does: the line is cleared, the widget runs with readline's
// terminal mode, then the line is redrawn with what it left in
// READLINE_LINE and READLINE_POINT.
func (e *Editor) runWidget(i int) {
	e.menu, e.search = nil, nil
	e.finish()
	e.tty.Restore()
	line, point, err := e.sh.RunWidget(i, string(e.buf), e.pos)
	e.tty.Raw()
	e.cols, e.rows = e.tty.Size()
	if err != nil {
		return
	}
	e.buf = []rune(line)
	e.pos = min(max(point, 0), len(e.buf))
}

// kill removes buf[i:j] into the yank buffer.
func (e *Editor) kill(i, j int) {
	if i >= j {
		return
	}
	e.yank = append([]rune{}, e.buf[i:j]...)
	e.buf = append(e.buf[:i], e.buf[j:]...)
	e.pos = i
}

func (e *Editor) insert(r ...rune) {
	e.buf = append(e.buf[:e.pos], append(r, e.buf[e.pos:]...)...)
	e.pos += len(r)
}

func (e *Editor) replace(start, end int, s []rune) {
	e.buf = append(e.buf[:start], append(append([]rune{}, s...), e.buf[end:]...)...)
	e.pos = start + len(s)
}

// suggest updates the ghost text: shown only with the cursor at the end.
func (e *Editor) suggest() {
	e.ghost = ""
	if !e.sh.Autosuggest || e.menu != nil || e.search != nil || e.pos != len(e.buf) || len(e.buf) == 0 {
		return
	}
	if s, ok := e.hist.Suggest(string(e.buf), e.sh.Cwd); ok {
		e.ghost = s[len(string(e.buf)):]
	}
}

// acceptGhost inserts the suggestion, or its next word.
func (e *Editor) acceptGhost(word bool) bool {
	if e.ghost == "" || e.pos != len(e.buf) {
		return false
	}
	g := []rune(e.ghost)
	if word {
		g = g[:wordRight(g, 0)]
	}
	e.insert(g...)
	return true
}

// historyMove walks the history entries containing the text typed before
// the first Up, newest first (dir 1: older, -1: newer).
func (e *Editor) historyMove(dir int) {
	if e.histIdx == -1 {
		if dir < 0 {
			return
		}
		e.histQuery = append([]rune{}, e.buf...)
		e.histMatches = e.hist.Search(string(e.buf))
	}
	i := e.histIdx + dir
	switch {
	case i >= len(e.histMatches):
		return
	case i < 0:
		e.histIdx = -1
		e.buf = append([]rune{}, e.histQuery...)
	default:
		e.histIdx = i
		e.buf = []rune(e.histMatches[i])
	}
	e.pos = len(e.buf)
}

// complete runs the command's programmable completion if it has one (as
// bash does), else the built-in completers.
func (e *Editor) complete() {
	start, cands, ok := e.programmable()
	if !ok {
		start, cands = complete.Complete(e.buf, e.pos, complete.Source{
			Cwd:      e.sh.Cwd,
			Commands: e.sh.Commands,
			Vars:     e.sh.Vars,
			AutoCD:   e.sh.AutoCD,
		})
	}
	switch len(cands) {
	case 0:
		return
	case 1:
		e.replace(start, e.pos, []rune(cands[0].Insert))
		return
	}
	if p := []rune(complete.CommonPrefix(cands)); len(p) > e.pos-start {
		e.replace(start, e.pos, p)
	}
	e.menu = &menu{cands: cands, start: start, end: e.pos, orig: append([]rune{}, e.buf[start:e.pos]...), sel: -1}
}

func (e *Editor) programmable() (int, []complete.Candidate, bool) {
	if e.sh.Programmable == nil {
		return 0, nil, false
	}
	breaks := e.sh.WordBreaks
	if breaks == "" {
		breaks = complete.DefaultWordBreaks
	}
	req, ok := complete.Prepare(e.buf, e.pos, breaks)
	if !ok {
		return 0, nil, false
	}
	res, err := e.sh.Programmable(req)
	if err != nil || res.Fallback() {
		return 0, nil, false
	}
	return req.TextStart, res.Candidates(req, e.sh.Cwd), true
}

// menuKey handles a key while the completion menu is open; false closes the
// menu and lets the key act normally.
func (e *Editor) menuKey(k Key) bool {
	m := e.menu
	switch k.Name {
	case "tab", "down", "C-n":
		m.move(1)
	case "shift-tab", "up", "C-p":
		m.move(-1)
	case "right":
		m.move(max(m.nrows, 1))
	case "left":
		m.move(-max(m.nrows, 1))
	case "enter":
		if m.sel < 0 {
			return false
		}
		e.menu = nil
		return true
	case "esc", "C-g":
		e.replace(m.start, m.end, m.orig)
		e.menu = nil
		return true
	default:
		return false
	}
	ins := []rune(m.cands[m.sel].Insert)
	e.replace(m.start, m.end, ins)
	m.end = m.start + len(ins)
	return true
}

func (e *Editor) paste() {
	var b []byte
	for {
		c, _, err := e.tty.ReadByteTimeout(-1)
		if err != nil {
			break
		}
		b = append(b, c)
		if bytes.HasSuffix(b, []byte("\x1b[201~")) {
			b = b[:len(b)-6]
			break
		}
	}
	s := strings.ReplaceAll(string(b), "\r\n", "\n")
	e.insert([]rune(strings.ReplaceAll(s, "\r", "\n"))...)
}

func wordLeft(b []rune, i int) int {
	for i > 0 && !isWord(b[i-1]) {
		i--
	}
	for i > 0 && isWord(b[i-1]) {
		i--
	}
	return i
}

func wordRight(b []rune, i int) int {
	for i < len(b) && !isWord(b[i]) {
		i++
	}
	for i < len(b) && isWord(b[i]) {
		i++
	}
	return i
}

func isWord(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// visible strips readline's \001/\002 markers from a prompt line and returns
// it with its display width. Text between the markers takes no space.
func visible(p string) (string, int) {
	var b strings.Builder
	w, hidden := 0, false
	for _, r := range p {
		switch {
		case r == 1:
			hidden = true
		case r == 2:
			hidden = false
		default:
			b.WriteRune(r)
			if !hidden && r != 0x1b {
				w += runeWidth(r)
			}
		}
	}
	return b.String(), w
}
