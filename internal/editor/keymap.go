// SPDX-License-Identifier: GPL-3.0-only

package editor

import "unicode"

// action is a readline function the editor implements.
type action func(e *Editor) result

// actions by readline function name, plus promptus' own.
var actions map[string]action

// do adapts a function that never ends the edit.
func do(f func(*Editor)) action { return func(e *Editor) result { f(e); return resNone } }

func init() {
	defer addReadlineActions()
	actions = map[string]action{
		"accept-line":       func(e *Editor) result { return resAccept },
		"abort":             func(e *Editor) result { return resCancel },
		"beginning-of-line": do(func(e *Editor) { e.pos = 0 }),
		"backward-char":     do(func(e *Editor) { e.pos = max(e.pos-1, 0) }),
		"backward-word":     do(func(e *Editor) { e.pos = wordLeft(e.buf, e.pos) }),
		"delete-char":       do((*Editor).deleteChar),
		"backward-delete-char": do(func(e *Editor) {
			if e.pos > 0 {
				e.buf = append(e.buf[:e.pos-1], e.buf[e.pos:]...)
				e.pos--
			}
		}),
		"kill-line":          do(func(e *Editor) { e.kill(e.pos, len(e.buf)) }),
		"backward-kill-line": do(func(e *Editor) { e.kill(0, e.pos) }),
		"unix-line-discard":  do(func(e *Editor) { e.kill(0, e.pos) }),
		"kill-whole-line":    do(func(e *Editor) { e.kill(0, len(e.buf)) }),
		"unix-word-rubout": do(func(e *Editor) {
			i := e.pos
			for i > 0 && unicode.IsSpace(e.buf[i-1]) {
				i--
			}
			for i > 0 && !unicode.IsSpace(e.buf[i-1]) {
				i--
			}
			e.kill(i, e.pos)
		}),
		"backward-kill-word": do(func(e *Editor) { e.kill(wordLeft(e.buf, e.pos), e.pos) }),
		"kill-word":          do(func(e *Editor) { e.kill(e.pos, wordRight(e.buf, e.pos)) }),
		"yank": do(func(e *Editor) {
			e.insert(e.yank...)
			e.yanked = append([]rune{}, e.yank...)
		}),
		"undo": do((*Editor).undoLast),
		"transpose-chars": do(func(e *Editor) {
			if e.pos > 0 && len(e.buf) > 1 {
				i := min(e.pos, len(e.buf)-1)
				e.buf[i-1], e.buf[i] = e.buf[i], e.buf[i-1]
				e.pos = i + 1
			}
		}),
		"upcase-word":                       do(func(e *Editor) { e.caseWord(unicode.ToUpper, unicode.ToUpper) }),
		"downcase-word":                     do(func(e *Editor) { e.caseWord(unicode.ToLower, unicode.ToLower) }),
		"capitalize-word":                   do(func(e *Editor) { e.caseWord(unicode.ToUpper, unicode.ToLower) }),
		"clear-screen":                      do(func(e *Editor) { e.clear("\x1b[H\x1b[2J") }),
		"complete":                          do((*Editor).complete),
		"menu-complete":                     do((*Editor).complete),
		"previous-history":                  do(func(e *Editor) { e.historyMove(1) }),
		"next-history":                      do(func(e *Editor) { e.historyMove(-1) }),
		"history-search-backward":           do(func(e *Editor) { e.historyMove(1) }),
		"history-search-forward":            do(func(e *Editor) { e.historyMove(-1) }),
		"history-substring-search-backward": do(func(e *Editor) { e.historyMove(1) }),
		"history-substring-search-forward":  do(func(e *Editor) { e.historyMove(-1) }),
		"reverse-search-history":            do((*Editor).startSearch),
		"forward-search-history":            do((*Editor).startSearch),
		"bracketed-paste-begin":             do((*Editor).paste),

		// at the end of the line these accept the suggestion, like fish
		"forward-char": do(func(e *Editor) {
			if !e.acceptGhost(false) {
				e.pos = min(e.pos+1, len(e.buf))
			}
		}),
		"end-of-line": do(func(e *Editor) {
			if !e.acceptGhost(false) {
				e.pos = len(e.buf)
			}
		}),
		"forward-word": do(func(e *Editor) {
			if !e.acceptGhost(true) {
				e.pos = wordRight(e.buf, e.pos)
			}
		}),
		"edit-and-execute-command": (*Editor).editAndExecute,
		// vi-insert names of the same functions
		"vi-unix-word-rubout":    func(e *Editor) result { return actions["unix-word-rubout"](e) },
		"vi-eof-maybe":           do((*Editor).deleteChar),
		"accept-suggestion":      do(func(e *Editor) { e.acceptGhost(false) }),
		"accept-suggestion-word": do(func(e *Editor) { e.acceptGhost(true) }),
	}
}

// defaultKeymap is readline's emacs keymap for the functions above, plus
// the common terminal keys.
var defaultKeymap = map[string]string{
	"enter": "accept-line", "C-j": "accept-line", "C-g": "abort",
	"C-a": "beginning-of-line", "home": "beginning-of-line",
	"C-e": "end-of-line", "end": "end-of-line",
	"C-f": "forward-char", "right": "forward-char",
	"C-b": "backward-char", "left": "backward-char",
	"M-f": "forward-word", "C-right": "forward-word", "M-right": "forward-word",
	"M-b": "backward-word", "C-left": "backward-word", "M-left": "backward-word",
	"C-d": "delete-char", "delete": "delete-char",
	"backspace": "backward-delete-char", "C-h": "backward-delete-char",
	"C-k": "kill-line", "C-u": "unix-line-discard", "C-w": "unix-word-rubout",
	"M-backspace": "backward-kill-word", "C-backspace": "backward-kill-word",
	"M-d": "kill-word", "C-delete": "kill-word",
	"C-y": "yank", "C-_": "undo", "C-t": "transpose-chars",
	"M-u": "upcase-word", "M-l": "downcase-word", "M-c": "capitalize-word",
	"C-l": "clear-screen", "tab": "complete",
	"up": "previous-history", "C-p": "previous-history",
	"down": "next-history", "C-n": "next-history",
	"C-r": "reverse-search-history", "C-s": "forward-search-history",
	"paste-start": "bracketed-paste-begin",
	"C-x C-u":     "undo", "C-x C-g": "abort", "C-x backspace": "backward-kill-line",
	"C-x C-e": "edit-and-execute-command",
}

func (e *Editor) deleteChar() {
	if e.pos < len(e.buf) {
		e.buf = append(e.buf[:e.pos], e.buf[e.pos+1:]...)
	}
}

// caseWord changes the case of the word after the cursor: first letter with
// first, the rest with rest.
func (e *Editor) caseWord(first, rest func(rune) rune) {
	i := e.pos
	for i < len(e.buf) && !isWord(e.buf[i]) {
		i++
	}
	for j := i; j < len(e.buf) && isWord(e.buf[j]); j++ {
		if j == i {
			e.buf[j] = first(e.buf[j])
		} else {
			e.buf[j] = rest(e.buf[j])
		}
		e.pos = j + 1
	}
}
