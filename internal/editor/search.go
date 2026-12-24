package editor

import (
	"strconv"
	"strings"

	"promptus/internal/fuzzy"
)

// search is the fuzzy history search (Ctrl-R): a query line and the matching
// entries below the buffer, which previews the selected entry.
type search struct {
	query   []rune
	orig    []rune // buffer before the search
	origPos int
	index   *fuzzy.Index
	results []fuzzy.Result
	sel     int
	scroll  int
}

const searchLabel = "history: "

func (e *Editor) startSearch() {
	s := &search{
		query:   append([]rune{}, e.buf...),
		orig:    append([]rune{}, e.buf...),
		origPos: e.pos,
		index:   fuzzy.NewIndex(e.hist.Search("")),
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
	count := strconv.Itoa(len(s.results))
	out := []string{th[stDim] + searchLabel + th[stPlain] + q + "  " + th[stDim] + count + th[stPlain]}
	cursor := stringWidth(searchLabel) + stringWidth(q)

	visible := max(min(len(s.results), maxRows-1, 10), 0)
	if s.sel < s.scroll {
		s.scroll = s.sel
	} else if s.sel >= s.scroll+visible {
		s.scroll = s.sel - visible + 1
	}
	for i := s.scroll; i < s.scroll+visible && i < len(s.results); i++ {
		out = append(out, resultLine(s.results[i], cols, i == s.sel, th))
	}
	return out, cursor
}

// resultLine shows an entry on one row, matched characters emphasized and
// newlines as ↵.
func resultLine(r fuzzy.Result, cols int, selected bool, th *Theme) string {
	matched := map[int]bool{}
	for _, p := range r.Pos {
		matched[p] = true
	}
	var b strings.Builder
	base := th[stPlain]
	if selected {
		base = th[stSelected]
		b.WriteString(base + "> ")
	} else {
		b.WriteString("  ")
	}
	w := 2
	for i, c := range []rune(r.Text) {
		if c == '\n' {
			c = '↵'
		} else if c < 0x20 {
			c = ' '
		}
		cw := runeWidth(c)
		if w+cw > cols-1 {
			b.WriteString("…")
			break
		}
		if matched[i] {
			b.WriteString(th[stMatch] + string(c) + base)
		} else {
			b.WriteRune(c)
		}
		w += cw
	}
	b.WriteString("\x1b[0m")
	return b.String()
}
