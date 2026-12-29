// SPDX-License-Identifier: GPL-3.0-only

// Package editor implements the interactive line editor.
package editor

import (
	"bytes"
	"os"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/jim-ww/promptus/internal/complete"
	"github.com/jim-ww/promptus/internal/history"
	"github.com/jim-ww/promptus/internal/tty"
)

// Shell is the editor's view of bash state.
type Shell struct {
	Cwd       string
	Continued bool   // a line of a command bash is still reading (PS2)
	Start     int64  // when bash started the edit, µs since the epoch; a SIGINT since cancels it; -1: there was one
	CDPath    string // $CDPATH
	IsCommand func(name string) bool
	Commands  func() []string
	Vars      func() []string
	AutoCD    bool
	Compgen   func(action, word string) []string // bash's compgen

	Theme       Theme
	Autosuggest bool
	Vi          bool              // bash's editing mode is vi
	ViBindings  map[string]string // bash's vi-command keymap: key → readline function
	Bindings    map[string]string // inputrc: key → readline function or "\x00"+macro
	IgnoreCase  bool              // inputrc completion-ignore-case

	// user `bind -x` widgets: key → index for RunWidget, which runs the
	// widget in bash with READLINE_LINE/READLINE_POINT and returns them
	Widgets   map[string]int
	RunWidget func(i int, line string, point int) (string, int)

	// EditCommand edits text in bash's $VISUAL/$EDITOR (vi or emacs by
	// default); false if the editor failed
	EditCommand func(text string, vi bool) (string, bool)
	// HistExpand performs bash's history expansion on a line (history -p)
	HistExpand func(line string) (string, bool)
	Version    string // $BASH_VERSION ($MACHTYPE)
	// ReReadInit reads the inputrc again into Bindings (re-read-init-file)
	ReReadInit func(vi bool)

	// programmable completion (bash `complete` specs), run in bash
	WordBreaks   string
	Programmable func(complete.Request) complete.Result
}

type Editor struct {
	tty   *tty.TTY
	hist  *history.History
	sh    Shell
	hl    *highlighter
	theme Theme

	lineState // reset by every Edit

	ghost      string
	cols, rows int

	yank       []rune // last killed or yanked text
	selfInsert bool   // the current key inserted itself
	macroDepth int
	replayed   int // keys replayed for the typed key

	// readline state
	killRing   [][]rune // newest first
	yanked     []rune   // text of the last yank, for yank-pop
	thisKill   bool     // the current command killed text
	lastKill   bool     // the previous one did: kills accumulate
	thisFn     string   // readline function of the current command
	lastFn     string
	argWasSet  bool // the current command got a numeric argument
	count      int  // the current command's numeric argument, 1 without
	lastArg    struct{ from, start, end, n int }
	overwrite  bool
	recording  bool // keyboard macro
	recorded   []Key
	kbdMacro   []Key
	keyseqDone []string // keys of the binding that ran last

	// history search (Up/Down)
	histQuery   []rune
	histMatches []string
	prevHistIdx int // histIdx before the current key
	histScan    int // position in history of the last match; 0: no older ones, -1: none yet

	nsString string // the last non-incremental search string, kept between lines
}

// lineState is the editor's state for one line.
type lineState struct {
	prompt      string // last line of the prompt, without \001/\002 markers
	promptWidth int
	buf         []rune
	pos         int
	menu        *menu
	search      *search
	keyseq      []string        // keys of a multi-key sequence read so far
	prefixes    map[string]bool // proper prefixes of bound key sequences
	cursorRow   int             // cursor row relative to the prompt row

	vi       viState
	undo     []snapshot
	inserted bool // last key inserted text (consecutive inserts are one undo step)

	Next     string // operate-and-get-next: the line the next edit starts with
	origLine []rune // the line when editing started (revert-line)
	origPos  int
	mark     int
	pending  func(Key) result // a function reading the next key (quoted-insert, ...)
	arg      numArg

	histIdx  int                      // position in histMatches; -1: the line being edited
	dirCache map[string][]os.DirEntry // directory listings for path suggestions

	// non-incremental search (nsearch.go)
	ns    *nsearch
	nsPos int // history position of the last match; -1: the line being edited
}

// numArg is a numeric argument being typed.
type numArg struct {
	n                int
	set, neg, digits bool
}

type snapshot struct {
	buf []rune
	pos int
}

func New(t *tty.TTY, h *history.History) *Editor {
	if b := t.Erase(); b != 0 {
		eraseByte = b
	}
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
// point readline's buffer, key an optional first key ("up", "down", "tab",
// "paste-start") that started the editor. It returns the final line, the outcome, and an
// escape sequence that repaints the accepted line highlighted once readline
// has redrawn it plain (for PS0).
func (e *Editor) Edit(sh Shell, prompt, line string, point int, key string) (string, Outcome, string, error) {
	if i := strings.LastIndexByte(prompt, '\n'); i >= 0 {
		prompt = prompt[i+1:]
	}
	e.sh = sh
	e.theme = sh.Theme
	e.hl = &highlighter{isCommand: sh.IsCommand, cwd: sh.Cwd, paths: map[string]bool{}, continued: sh.Continued, cdpath: sh.CDPath, vars: sh.Vars}
	buf := []rune(line)
	point = min(max(point, 0), len(buf))
	e.lineState = lineState{
		buf:      buf,
		pos:      point,
		origLine: slices.Clone(buf),
		origPos:  point,
		undo:     e.undo[:0],
		mark:     -1,
		histIdx:  -1,
		nsPos:    -1,
		dirCache: map[string][]os.DirEntry{},
		prefixes: map[string]bool{},
	}
	e.prompt, e.promptWidth = visible(prompt)
	for _, m := range []map[string]string{defaultKeymap, sh.Bindings} {
		for seq := range m {
			e.addPrefixes(seq)
		}
	}
	for seq := range sh.Widgets {
		e.addPrefixes(seq)
	}
	e.cols, e.rows = e.tty.Size()

	if err := e.tty.Raw(); err != nil {
		return line, Accept, "", err
	}
	if b := e.tty.Erase(); b != 0 {
		eraseByte = b
	}
	defer e.tty.Restore()
	if key == "" {
		e.dropTerminalReply()
	}

	if sh.Start < 0 || sh.Start > 0 && e.tty.InterruptedSince(sh.Start) {
		e.render()
		return e.done(resCancel)
	}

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
		defer e.write(cursorReset)
	}
	switch r {
	case resCancel:
		e.cancelled()
		return "", Cancel, "", nil
	case resEOF:
		// leave the empty prompt; bash prints "exit" after it
		e.write(e.toPrompt() + e.content("").out.String() + "\x1b[J")
		return "", EOF, "", nil
	}
	ps0 := e.overlay()
	e.finish()
	return string(e.buf), Accept, ps0, nil
}

// handle processes a key, recording an undo step when it changes the buffer.
func (e *Editor) handle(k Key) result {
	before := snapshot{append([]rune{}, e.buf...), e.pos}
	e.selfInsert, e.thisKill, e.thisFn = false, false, ""
	r := e.dispatch(k)
	e.lastKill, e.lastFn = e.thisKill, e.thisFn
	// a vi change is complete when back in command mode with nothing pending
	if v := &e.vi; v.rec != nil && v.normal && v.op == 0 && v.waitChar == 0 && e.macroDepth == 0 {
		v.lastChange, v.rec = v.rec, nil
	}
	isInsert := e.selfInsert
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
	if k.Name == "paste-start" {
		return actions["bracketed-paste-begin"](e)
	}
	if e.recording && e.macroDepth == 0 {
		e.recorded = append(e.recorded, k)
	}
	if f := e.pending; f != nil {
		e.pending = nil
		return f(k)
	}
	// digits (and a leading -) after a numeric argument extend it
	if e.arg.set && (k.Rune >= '0' && k.Rune <= '9' || k.Rune == '-' && !e.arg.digits) {
		return e.argument("digit-argument", k)
	}
	if e.search == nil && e.menu == nil && !e.vi.normal {
		seq := strings.Join(append(e.keyseq, k.String()), " ")
		if e.prefixes[seq] {
			e.keyseq = append(e.keyseq, k.String())
			return resNone
		}
		if len(e.keyseq) > 0 {
			prev := strings.Join(e.keyseq, " ")
			e.keyseq = nil
			switch {
			case e.bound(seq):
				e.keyseqDone = strings.Fields(seq)
				return e.runSeq(seq)
			case e.bound(prev): // the shorter binding, then the key on its own
				if r := e.runSeq(prev); r != resNone {
					return r
				}
				return e.dispatch(k)
			}
			return resNone // unbound sequence: dropped, as readline does
		}
	}
	if i, ok := e.sh.Widgets[k.String()]; ok && e.sh.RunWidget != nil {
		e.runWidget(i)
		return resNone
	}
	if e.search != nil {
		e.searchKey(k)
		return resNone
	}
	e.prevHistIdx = e.histIdx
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
		if e.vi.rec != nil { // insert mode of a change, for redo
			e.vi.rec = append(e.vi.rec, k)
		}
		if e.vi.replace && k.Name == "backspace" { // R: restore what was replaced
			if e.pos > 0 {
				e.pos--
				if e.pos < len(e.vi.replOrig) {
					e.buf[e.pos] = e.vi.replOrig[e.pos]
				} else {
					e.buf = append(e.buf[:e.pos], e.buf[e.pos+1:]...)
				}
			}
			return resNone
		}
		if k.Name == "esc" {
			e.viEnterNormal()
			return resNone
		}
		// Esc typed quickly before a key arrives as Alt+key; readline's
		// vi-insert keymap leaves those unbound, so it is Esc, then the key
		if rest, ok := strings.CutPrefix(k.Name, "M-"); ok {
			if _, bound := e.sh.Bindings[k.String()]; !bound {
				e.viEnterNormal()
				if v := &e.vi; v.rec != nil && e.macroDepth == 0 { // the change ends at Esc
					v.rec[len(v.rec)-1] = Key{Name: "esc"}
					v.lastChange, v.rec = v.rec, nil
				}
				return e.viKey(unmeta(rest))
			}
		}
	}
	return e.handleEmacs(k)
}

// handleEmacs handles keys outside vi command mode (readline's emacs keymap;
// vi insert mode shares it), with the user's inputrc bindings applied.
func (e *Editor) handleEmacs(k Key) result {
	switch {
	case k.Name == "C-c": // a signal in readline, not a binding
		return resCancel
	case k.Name == "C-d" && len(e.buf) == 0:
		return resEOF
	}
	name, _ := e.binding(k.String())
	e.keyseqDone = []string{k.String()}
	return e.run(name, k)
}

// run performs what key k (or a key sequence, then k is zero) is bound to:
// a readline function, or a macro, whose text is read as keys as readline
// does. Unbound printable keys insert themselves.
func (e *Editor) run(name string, k Key) result {
	switch name {
	case "digit-argument", "universal-argument":
		return e.argument(name, k)
	case "do-lowercase-version":
		if l := lowerKey(k); l != k {
			return e.handleEmacs(l)
		}
		return resNone
	}
	e.argWasSet = e.arg.set
	n := e.takeCount()
	if n < 0 {
		if o, ok := opposite[name]; ok {
			name, n = o, -n
		}
	}
	e.count, e.thisFn = n, name
	if countAware[name] || n <= 1 {
		return e.run1(name, k)
	}
	for range min(n, 4096) {
		if r := e.run1(name, k); r != resNone {
			return r
		}
	}
	return resNone
}

func (e *Editor) run1(name string, k Key) result {
	switch {
	case strings.HasPrefix(name, "\x00"):
		return e.runMacro(name[1:])
	case name == "self-insert" || name == "":
		if r := keyRune(k); r != 0 && (name != "" || k.Rune != 0) {
			if e.overwrite && e.pos < len(e.buf) {
				e.buf[e.pos] = r
				e.pos++
			} else {
				e.insert(r)
			}
			e.selfInsert = true
		}
	case actions[name] != nil:
		return actions[name](e)
	}
	return resNone
}

// runMacro reads a macro's text as keys.
func (e *Editor) runMacro(text string) result {
	var keys []Key
	src := &bytesSource{b: []byte(text)}
	for len(src.b) > 0 {
		k, err := decodeKey(src)
		if err != nil {
			break
		}
		keys = append(keys, k)
	}
	return e.replay(keys)
}

// replay dispatches keys of a macro, a keyboard macro or a vi redo.
func (e *Editor) replay(keys []Key) result {
	if e.macroDepth > 8 { // a macro that runs itself
		return resNone
	}
	if e.macroDepth == 0 {
		e.replayed = 0
	}
	e.macroDepth++
	defer func() { e.macroDepth-- }()
	for i, k := range append([]Key{}, keys...) {
		if e.replayed++; e.replayed > 100000 { // one that runs itself more than once
			return resNone
		}
		if i > 0 {
			e.lastKill, e.lastFn = e.thisKill, e.thisFn
			e.thisKill, e.thisFn = false, ""
		}
		if r := e.dispatch(k); r != resNone {
			return r
		}
	}
	return resNone
}

// keyRune is the character a key inserts: printable ones, and control
// characters (readline's vi-insert keymap inserts some).
func keyRune(k Key) rune {
	if k.Rune != 0 {
		return k.Rune
	}
	if c, ok := strings.CutPrefix(k.Name, "C-"); ok && len(c) == 1 && c[0] >= 'a' && c[0] <= 'z' {
		return rune(c[0] - 'a' + 1)
	}
	return 0
}

// unmeta is the key named rest ("b", "C-m", "backspace") as decoded alone.
func unmeta(rest string) Key {
	if r := []rune(rest); len(r) == 1 {
		return Key{Rune: r[0]}
	}
	switch rest {
	case "C-m", "C-j":
		return Key{Name: "enter"}
	case "C-i":
		return Key{Name: "tab"}
	}
	return Key{Name: rest}
}

func (e *Editor) addPrefixes(seq string) {
	for i := 0; i < len(seq); i++ {
		if seq[i] == ' ' {
			e.prefixes[seq[:i]] = true
		}
	}
}

func (e *Editor) bound(seq string) bool {
	if _, ok := e.sh.Widgets[seq]; ok {
		return true
	}
	_, ok := e.binding(seq)
	return ok
}

// runSeq runs what a key sequence is bound to.
func (e *Editor) runSeq(seq string) result {
	if i, ok := e.sh.Widgets[seq]; ok && e.sh.RunWidget != nil {
		e.runWidget(i)
		return resNone
	}
	name, _ := e.binding(seq)
	return e.run(name, Key{})
}

// editAndExecute edits the line in the user's editor and runs the result,
// as readline's edit-and-execute-command (bash: fc -e "${VISUAL:-${EDITOR:-emacs}}")
// does. If the editor fails, an empty line is accepted.
func (e *Editor) editAndExecute() result {
	if e.sh.EditCommand == nil {
		return resNone
	}
	var text string
	var ok bool
	e.suspend(func() { text, ok = e.sh.EditCommand(string(e.buf), e.sh.Vi) })
	if !ok {
		text = ""
	}
	e.buf = []rune(strings.TrimRight(text, "\n"))
	e.pos = len(e.buf)
	e.ghost = ""
	e.render()
	return resAccept
}

// binding is the readline function (or "\x00"+macro) bound to a key or key
// sequence name: the user's inputrc first, then readline's defaults.
func (e *Editor) binding(seq string) (string, bool) {
	if name, ok := e.sh.Bindings[seq]; ok {
		return name, true
	}
	name, ok := defaultKeymap[seq]
	return name, ok
}

// replyTail matches the rest of a terminal reply (window size, cursor
// position, device attributes, OSC color) after readline consumed its first
// bytes: ESC [ or ESC ] and possibly some digits.
var replyTail = regexp.MustCompile(`^(?:[0-9;:?<>=]*;[0-9;:?<>=]*[@-~]|[0-9]+;[^\x07\x1b]*(?:\x07|\x1b\\))`)

// dropTerminalReply discards a terminal reply that started the editor. A
// program that queries the terminal and exits before the reply arrives
// leaves it in the input; readline swallows its escape prefix and the next
// digit starts the editor. No one types the rest of it within 5 ms (pastes
// are bracketed).
func (e *Editor) dropTerminalReply() {
	if len(e.buf) == 0 || len(e.buf) > 4 {
		return
	}
	for _, r := range e.buf {
		if !(r >= '0' && r <= '9' || r == ';' || r == '?') {
			return
		}
	}
	more := e.tty.ReadAvailable(5)
	s := string(e.buf) + string(more)
	if m := replyTail.FindStringIndex(s); m != nil && m[1] > len(string(e.buf)) {
		e.buf, e.pos = nil, 0
		e.tty.Unread([]byte(s[m[1]:]))
		return
	}
	e.tty.Unread(more)
}

// runWidget hands the terminal and the buffer to a user `bind -x` widget,
// as readline does: the line is cleared, the widget runs with readline's
// terminal mode, then the line is redrawn with what it left in
// READLINE_LINE and READLINE_POINT.
func (e *Editor) runWidget(i int) {
	var line string
	var point int
	e.suspend(func() { line, point = e.sh.RunWidget(i, string(e.buf), e.pos) })
	e.buf = []rune(line)
	e.pos = min(max(point, 0), len(e.buf))
}

// suspend leaves the line and gives bash the terminal in its own mode
// while f runs.
func (e *Editor) suspend(f func()) {
	e.menu, e.search = nil, nil
	e.finish()
	e.tty.Restore()
	f()
	e.tty.Raw()
	e.cols, e.rows = e.tty.Size()
}

// kill removes buf[i:j] into the kill ring.
func (e *Editor) kill(i, j int) {
	if i >= j {
		return
	}
	e.copyKill(i, j)
	e.buf = append(e.buf[:i], e.buf[j:]...)
	e.pos = i
}

// copyKill puts buf[i:j] into the kill ring; right after another kill it
// joins that one, before it when killing backward, as readline does.
func (e *Editor) copyKill(i, j int) {
	if i >= j {
		return
	}
	text := append([]rune{}, e.buf[i:j]...)
	switch {
	case e.lastKill && len(e.killRing) > 0 && i < e.pos:
		e.killRing[0] = append(text, e.killRing[0]...)
	case e.lastKill && len(e.killRing) > 0:
		e.killRing[0] = append(e.killRing[0], text...)
	default:
		e.killRing = append([][]rune{text}, e.killRing[:min(len(e.killRing), 9)]...)
	}
	e.yank = e.killRing[0]
	e.thisKill = true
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
	if !e.sh.Autosuggest || e.menu != nil || e.search != nil || e.ns != nil || e.pos != len(e.buf) || len(e.buf) == 0 {
		return
	}
	if s, ok := e.hist.Suggest(string(e.buf), e.sh.Cwd); ok {
		e.ghost = s[len(string(e.buf)):]
	} else if e.dirCache != nil {
		e.ghost = complete.Suggest(e.buf, e.sh.Cwd, e.dirCache)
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
		e.histMatches, e.histScan = e.histMatches[:0], -1
	}
	i := e.histIdx + dir
	if i >= len(e.histMatches) && e.histScan != 0 { // find the next older match
		if cmd, pos, ok := e.hist.Older(string(e.histQuery), e.histScan); ok {
			e.histMatches = append(e.histMatches, cmd)
			e.histScan = pos
		} else {
			e.histScan = 0
		}
	}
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

// complete inserts the candidates Tab offers.
func (e *Editor) complete() { e.applyCompletions(e.completions()) }

func (e *Editor) programmable() (int, []complete.Candidate, bool) {
	if e.sh.Programmable == nil {
		return 0, nil, false
	}
	req, ok := complete.Prepare(e.buf, e.pos, e.sh.WordBreaks)
	if !ok {
		return 0, nil, false
	}
	res := e.sh.Programmable(req)
	if res.Fallback() {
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
