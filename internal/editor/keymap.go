// SPDX-License-Identifier: GPL-3.0-only

package editor

import "unicode"

// action is a readline function the editor implements.
type action func(e *Editor) result

// actions by readline function name, plus promptus' own.
var actions map[string]action

func init() {
	defer addReadlineActions()
	actions = map[string]action{
		"accept-line":       func(e *Editor) result { return resAccept },
		"abort":             func(e *Editor) result { return resCancel },
		"beginning-of-line": func(e *Editor) result { e.pos = 0; return resNone },
		"backward-char":     func(e *Editor) result { e.pos = max(e.pos-1, 0); return resNone },
		"backward-word":     func(e *Editor) result { e.pos = wordLeft(e.buf, e.pos); return resNone },
		"delete-char":       (*Editor).deleteChar,
		"backward-delete-char": func(e *Editor) result {
			if e.pos > 0 {
				e.buf = append(e.buf[:e.pos-1], e.buf[e.pos:]...)
				e.pos--
			}
			return resNone
		},
		"kill-line":          func(e *Editor) result { e.kill(e.pos, len(e.buf)); return resNone },
		"backward-kill-line": func(e *Editor) result { e.kill(0, e.pos); return resNone },
		"unix-line-discard":  func(e *Editor) result { e.kill(0, e.pos); return resNone },
		"kill-whole-line":    func(e *Editor) result { e.kill(0, len(e.buf)); return resNone },
		"unix-word-rubout": func(e *Editor) result {
			i := e.pos
			for i > 0 && unicode.IsSpace(e.buf[i-1]) {
				i--
			}
			for i > 0 && !unicode.IsSpace(e.buf[i-1]) {
				i--
			}
			e.kill(i, e.pos)
			return resNone
		},
		"backward-kill-word": func(e *Editor) result { e.kill(wordLeft(e.buf, e.pos), e.pos); return resNone },
		"kill-word":          func(e *Editor) result { e.kill(e.pos, wordRight(e.buf, e.pos)); return resNone },
		"yank": func(e *Editor) result {
			e.insert(e.yank...)
			e.yanked = append([]rune{}, e.yank...)
			return resNone
		},
		"undo": func(e *Editor) result { e.undoLast(); return resNone },
		"transpose-chars": func(e *Editor) result {
			if e.pos > 0 && len(e.buf) > 1 {
				i := min(e.pos, len(e.buf)-1)
				e.buf[i-1], e.buf[i] = e.buf[i], e.buf[i-1]
				e.pos = i + 1
			}
			return resNone
		},
		"upcase-word":                       func(e *Editor) result { e.caseWord(unicode.ToUpper, unicode.ToUpper); return resNone },
		"downcase-word":                     func(e *Editor) result { e.caseWord(unicode.ToLower, unicode.ToLower); return resNone },
		"capitalize-word":                   func(e *Editor) result { e.caseWord(unicode.ToUpper, unicode.ToLower); return resNone },
		"clear-screen":                      func(e *Editor) result { e.clear("\x1b[H\x1b[2J"); return resNone },
		"complete":                          func(e *Editor) result { e.complete(); return resNone },
		"menu-complete":                     func(e *Editor) result { e.complete(); return resNone },
		"previous-history":                  func(e *Editor) result { e.historyMove(1); return resNone },
		"next-history":                      func(e *Editor) result { e.historyMove(-1); return resNone },
		"history-search-backward":           func(e *Editor) result { e.historyMove(1); return resNone },
		"history-search-forward":            func(e *Editor) result { e.historyMove(-1); return resNone },
		"history-substring-search-backward": func(e *Editor) result { e.historyMove(1); return resNone },
		"history-substring-search-forward":  func(e *Editor) result { e.historyMove(-1); return resNone },
		"reverse-search-history":            func(e *Editor) result { e.startSearch(); return resNone },
		"forward-search-history":            func(e *Editor) result { e.startSearch(); return resNone },
		"bracketed-paste-begin":             func(e *Editor) result { e.paste(); return resNone },

		// at the end of the line these accept the suggestion, like fish
		"forward-char": func(e *Editor) result {
			if !e.acceptGhost(false) {
				e.pos = min(e.pos+1, len(e.buf))
			}
			return resNone
		},
		"end-of-line": func(e *Editor) result {
			if !e.acceptGhost(false) {
				e.pos = len(e.buf)
			}
			return resNone
		},
		"forward-word": func(e *Editor) result {
			if !e.acceptGhost(true) {
				e.pos = wordRight(e.buf, e.pos)
			}
			return resNone
		},
		"edit-and-execute-command": (*Editor).editAndExecute,
		// vi-insert names of the same functions
		"vi-unix-word-rubout":    func(e *Editor) result { return actions["unix-word-rubout"](e) },
		"vi-eof-maybe":           func(e *Editor) result { return e.deleteChar() },
		"accept-suggestion":      func(e *Editor) result { e.acceptGhost(false); return resNone },
		"accept-suggestion-word": func(e *Editor) result { e.acceptGhost(true); return resNone },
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

func (e *Editor) deleteChar() result {
	if e.pos < len(e.buf) {
		e.buf = append(e.buf[:e.pos], e.buf[e.pos+1:]...)
	}
	return resNone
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
