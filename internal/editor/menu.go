package editor

import (
	"strconv"
	"strings"

	"promptus/internal/complete"
)

// menu is the completion pager shown below the line.
type menu struct {
	cands      []complete.Candidate
	start, end int    // buffer range the selected candidate occupies
	orig       []rune // text of that range before the menu took over
	sel        int    // selected candidate, -1 for none
	nrows      int    // rows of the full grid, set by lines
	scroll     int    // first visible grid row
}

const (
	sgrDir      = "\x1b[34m"
	sgrSelected = "\x1b[7m"
	sgrDim      = "\x1b[90m"
)

// lines lays the candidates out in columns (column-major, like ls), at most
// maxRows rows, keeping the selection visible.
func (m *menu) lines(cols, maxRows int) []string {
	widths := m.layout(cols)
	ncols := len(widths)

	visible := min(m.nrows, maxRows)
	more := m.nrows > visible
	if more {
		visible-- // footer
	}
	if m.sel >= 0 {
		r := m.sel % m.nrows
		if r < m.scroll {
			m.scroll = r
		} else if r >= m.scroll+visible {
			m.scroll = r - visible + 1
		}
	}

	var out []string
	for r := m.scroll; r < m.scroll+visible; r++ {
		var b strings.Builder
		for c := range ncols {
			i := c*m.nrows + r
			if i >= len(m.cands) {
				break
			}
			cand := m.cands[i]
			text := truncate(cand.Display, min(widths[c]-gap, cols-1))
			if i == m.sel {
				b.WriteString(sgrSelected)
			} else if cand.Dir {
				b.WriteString(sgrDir)
			}
			b.WriteString(text)
			b.WriteString("\x1b[0m")
			if c < ncols-1 {
				b.WriteString(strings.Repeat(" ", widths[c]-stringWidth(text)))
			}
		}
		out = append(out, b.String())
	}
	if more {
		out = append(out, sgrDim+"rows "+strconv.Itoa(m.scroll+1)+"–"+strconv.Itoa(m.scroll+visible)+
			" of "+strconv.Itoa(m.nrows)+" ("+strconv.Itoa(len(m.cands))+" items)")
	}
	return out
}

const gap = 2 // spaces between columns

// layout picks the most columns that fit, each as wide as its widest
// candidate (like ls -C), sets nrows and returns the column widths.
func (m *menu) layout(cols int) []int {
	n := len(m.cands)
	w := make([]int, n)
	for i, c := range m.cands {
		w[i] = stringWidth(c.Display) + gap
	}
	for ncols := min(n, cols/(1+gap)); ncols > 1; ncols-- {
		nrows := (n + ncols - 1) / ncols
		ncols := (n + nrows - 1) / nrows // drop empty trailing columns
		widths := make([]int, ncols)
		total := 0
		for c := range ncols {
			for r := range nrows {
				if i := c*nrows + r; i < n {
					widths[c] = max(widths[c], w[i])
				}
			}
			total += widths[c]
		}
		if total-gap <= cols {
			m.nrows = nrows
			return widths
		}
	}
	m.nrows = n
	return []int{cols}
}

// move changes the selection by d candidates, wrapping around.
func (m *menu) move(d int) {
	n := len(m.cands)
	if m.sel < 0 {
		if d > 0 {
			m.sel = 0
		} else {
			m.sel = n - 1
		}
		return
	}
	m.sel = ((m.sel+d)%n + n) % n
}

func truncate(s string, w int) string {
	if stringWidth(s) <= w {
		return s
	}
	var b strings.Builder
	n := 0
	for _, r := range s {
		rw := runeWidth(r)
		if n+rw > w-1 {
			break
		}
		b.WriteRune(r)
		n += rw
	}
	return b.String() + "…"
}
