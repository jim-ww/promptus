// SPDX-License-Identifier: GPL-3.0-only

package editor

import (
	"strconv"
	"strings"
	"time"

	"github.com/jim-ww/promptus/internal/fuzzy"
	"github.com/jim-ww/promptus/internal/history"
)

// search is the fuzzy history search (Ctrl-R): a query line and the matching
// entries below the buffer, which previews the selected entry.
type search struct {
	query   []rune
	qpos    int    // cursor in the query
	last    string // query of the current results
	orig    []rune // buffer before the search
	origPos int
	index   *fuzzy.Index
	entries []history.Entry // newest first, as indexed
	results []fuzzy.Result
	sel     int
	scroll  int
}

const searchLabel = "history ❯ "

func (e *Editor) startSearch() {
	entries := e.hist.Entries()
	texts := make([]string, len(entries))
	for i, en := range entries {
		texts[i] = en.Cmd
	}
	s := &search{
		query:   append([]rune{}, e.buf...),
		qpos:    len(e.buf),
		orig:    append([]rune{}, e.buf...),
		origPos: e.pos,
		index:   fuzzy.NewIndex(texts),
		entries: entries,
	}
	e.search = s
	e.menu = nil
	s.update(e)
}

func (s *search) update(e *Editor) {
	s.last = string(s.query)
	s.results = s.index.Filter(s.last)
	s.sel, s.scroll = 0, 0
	s.preview(e)
}

func (s *search) preview(e *Editor) {
	if len(s.results) > 0 {
		e.buf = []rune(s.results[s.sel].Text)
	} else {
		e.buf = append([]rune{}, s.orig...)
	}
	e.pos = len(e.buf)
}

// queryEdits are the readline functions that edit the search query.
var queryEdits = map[string]bool{
	"beginning-of-line": true, "end-of-line": true, "forward-char": true, "backward-char": true,
	"forward-word": true, "backward-word": true, "delete-char": true, "backward-delete-char": true,
	"kill-line": true, "backward-kill-line": true, "unix-line-discard": true, "kill-whole-line": true,
	"unix-word-rubout": true, "backward-kill-word": true, "kill-word": true, "yank": true,
	"transpose-chars": true, "upcase-word": true, "downcase-word": true, "capitalize-word": true,
	"clear-screen": true, "bracketed-paste-begin": true,
}

// searchKey handles a key in search mode. The query is edited with the same
// bindings as the line; moving right past its end accepts the selection.
func (e *Editor) searchKey(k Key) {
	s := e.search
	name, bound := e.binding(k.String())
	if !bound {
		name = ""
	}
	atEnd := s.qpos == len(s.query)
	switch {
	case k.Name == "esc" || k.Name == "C-c" || name == "abort":
		e.buf, e.pos = s.orig, s.origPos
		e.search = nil
	case name == "accept-line",
		atEnd && (name == "forward-char" || name == "end-of-line" || name == "forward-word"):
		e.search = nil // keep the previewed entry in the buffer
	case k.Name == "shift-tab" || name == "previous-history" || name == "forward-search-history" ||
		strings.HasPrefix(name, "history-") && strings.HasSuffix(name, "-backward"):
		if s.sel > 0 {
			s.sel--
			s.preview(e)
		}
	case name == "next-history" || name == "reverse-search-history" || name == "complete" ||
		name == "menu-complete" || strings.HasPrefix(name, "history-") && strings.HasSuffix(name, "-forward"):
		if s.sel+1 < len(s.results) {
			s.sel++
			s.preview(e)
		}
	case queryEdits[name] || strings.HasPrefix(name, "\x00") || (name == "" || name == "self-insert") && k.Rune != 0:
		e.buf, s.query = s.query, e.buf
		e.pos, s.qpos = s.qpos, e.pos
		e.ghost = ""
		switch {
		case name == "" || name == "self-insert":
			e.insert(k.Rune)
		case strings.HasPrefix(name, "\x00"):
			e.insert([]rune(name[1:])...)
		default:
			actions[name](e)
		}
		e.buf, s.query = s.query, e.buf
		e.pos, s.qpos = s.qpos, e.pos
		if string(s.query) != s.last {
			s.update(e)
		}
	}
}

// lines renders the query line and up to maxRows-1 results; it returns the
// cursor column on the query line.
func (s *search) lines(cols, maxRows int, th *Theme) ([]string, int) {
	q := string(s.query)
	count := strconv.Itoa(len(s.results)) + "/" + strconv.Itoa(len(s.entries))
	out := []string{"  " + th[stDim] + "history " + th[stAccent] + "❯ " + th[stPlain] + q +
		"  " + th[stDim] + count + th[stPlain]}
	cursor := 2 + stringWidth(searchLabel) + stringWidth(string(s.query[:s.qpos]))

	visible := max(min(len(s.results), maxRows-1, 10), 0)
	if s.sel < s.scroll {
		s.scroll = s.sel
	} else if s.sel >= s.scroll+visible {
		s.scroll = s.sel - visible + 1
	}
	now := time.Now().Unix()
	for i := s.scroll; i < s.scroll+visible && i < len(s.results); i++ {
		r := s.results[i]
		pos := s.index.Positions(s.last, r)
		out = append(out, resultLine(r, pos, age(now, s.entries[r.Index].Time), cols, i == s.sel, th))
	}
	return out, cursor
}

// resultLine shows an entry on one row: a marker on the selected one, matched
// characters emphasized, newlines as ↵, its age at the right.
func resultLine(r fuzzy.Result, pos []int, age string, cols int, selected bool, th *Theme) string {
	matched := map[int]bool{}
	for _, p := range pos {
		matched[p] = true
	}
	var b strings.Builder
	base := th[stPlain]
	if selected {
		base = th[stBold]
		b.WriteString(th[stAccent] + "▌ " + base)
	} else {
		b.WriteString("  ")
	}
	room := cols - 2 - 1
	if age != "" {
		room -= len(age) + 2
	}
	w := 0
	text := []rune(strings.TrimRight(r.Text, " \t\n"))
	for i, c := range text {
		shown := string(c)
		style := base
		switch {
		case c == '\n':
			shown, style = "↵", th[stDim]
		case c < 0x20:
			shown = " "
		case matched[i]:
			style = th[stMatch]
		}
		cw := stringWidth(shown)
		if w+cw > room-1 && i < len(text)-1 {
			b.WriteString(th[stDim] + "…" + base)
			w++
			break
		}
		if style != base {
			b.WriteString(style + shown + base)
		} else {
			b.WriteString(shown)
		}
		w += cw
	}
	if age != "" {
		b.WriteString(strings.Repeat(" ", max(room-w, 0)+2) + th[stDim] + age)
	}
	b.WriteString(th[stPlain])
	return b.String()
}

// age is a short relative time: 42s, 5m, 3h, 2d, 6w, 1y; empty if unknown.
func age(now, t int64) string {
	if t <= 0 {
		return ""
	}
	d := now - t
	switch {
	case d < 60:
		return strconv.FormatInt(max(d, 0), 10) + "s"
	case d < 3600:
		return strconv.FormatInt(d/60, 10) + "m"
	case d < 86400:
		return strconv.FormatInt(d/3600, 10) + "h"
	case d < 14*86400:
		return strconv.FormatInt(d/86400, 10) + "d"
	case d < 365*86400:
		return strconv.FormatInt(d/(7*86400), 10) + "w"
	}
	return strconv.FormatInt(d/(365*86400), 10) + "y"
}
