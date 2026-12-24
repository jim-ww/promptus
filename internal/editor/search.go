package editor

import (
	"strconv"
	"strings"
	"time"

	"promptus/internal/fuzzy"
	"promptus/internal/history"
)

// search is the fuzzy history search (Ctrl-R): a query line and the matching
// entries below the buffer, which previews the selected entry.
type search struct {
	query   []rune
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
	s.results = s.index.Filter(string(s.query))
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

// searchKey handles a key in search mode.
func (e *Editor) searchKey(k Key) {
	s := e.search
	if k.Rune != 0 {
		s.query = append(s.query, k.Rune)
		s.update(e)
		return
	}
	switch k.Name {
	case "backspace", "C-h":
		if len(s.query) > 0 {
			s.query = s.query[:len(s.query)-1]
			s.update(e)
		}
	case "C-w":
		q := strings.TrimRight(string(s.query), " ")
		if i := strings.LastIndexByte(q, ' '); i >= 0 {
			s.query = []rune(q[:i+1])
		} else {
			s.query = nil
		}
		s.update(e)
	case "C-u":
		s.query = nil
		s.update(e)
	case "down", "C-n", "C-r", "tab":
		if s.sel+1 < len(s.results) {
			s.sel++
			s.preview(e)
		}
	case "up", "C-p", "C-s", "shift-tab":
		if s.sel > 0 {
			s.sel--
			s.preview(e)
		}
	case "enter", "right", "end", "C-e", "C-f":
		e.search = nil // keep the previewed entry in the buffer
	case "esc", "C-g", "C-c":
		e.buf, e.pos = s.orig, s.origPos
		e.search = nil
	case "paste-start":
		e.paste()
		s.query = append(s.query, e.buf...)
		s.update(e)
	}
}

// lines renders the query line and up to maxRows-1 results; it returns the
// cursor column on the query line.
func (s *search) lines(cols, maxRows int, th *Theme) ([]string, int) {
	q := string(s.query)
	count := strconv.Itoa(len(s.results)) + "/" + strconv.Itoa(len(s.entries))
	out := []string{"  " + th[stDim] + "history " + th[stAccent] + "❯ " + th[stPlain] + q +
		"  " + th[stDim] + count + th[stPlain]}
	cursor := 2 + stringWidth(searchLabel) + stringWidth(q)

	visible := max(min(len(s.results), maxRows-1, 10), 0)
	if s.sel < s.scroll {
		s.scroll = s.sel
	} else if s.sel >= s.scroll+visible {
		s.scroll = s.sel - visible + 1
	}
	now := time.Now().Unix()
	for i := s.scroll; i < s.scroll+visible && i < len(s.results); i++ {
		r := s.results[i]
		out = append(out, resultLine(r, age(now, s.entries[r.Index].Time), cols, i == s.sel, th))
	}
	return out, cursor
}

// resultLine shows an entry on one row: a marker on the selected one, matched
// characters emphasized, newlines as ↵, its age at the right.
func resultLine(r fuzzy.Result, age string, cols int, selected bool, th *Theme) string {
	matched := map[int]bool{}
	for _, p := range r.Pos {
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
