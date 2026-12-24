// Package fuzzy scores how well a query matches a text, fzf style: the
// query's characters must appear in order; matches at word starts and in
// consecutive runs score higher, gaps lower.
package fuzzy

import (
	"sort"
	"strings"
	"unicode"
)

const (
	scoreMatch       = 16
	bonusBoundary    = 8 // at the start or after a separator
	bonusCamel       = 7
	bonusConsecutive = 4
	penaltyGapStart  = 3
	penaltyGapExtend = 1
)

// Match scores text against query. Space-separated terms must all match.
// Matching is case-insensitive unless the query has uppercase letters.
// pos are the matched rune indices in text, ascending.
func Match(query, text string) (score int, pos []int, ok bool) {
	terms := strings.Fields(query)
	if len(terms) == 0 {
		return 0, nil, true
	}
	fold := strings.ToLower(query) == query
	t := []rune(text)
	for _, term := range terms {
		s, p, ok := matchTerm([]rune(term), t, fold)
		if !ok {
			return 0, nil, false
		}
		score += s
		pos = append(pos, p...)
	}
	if len(terms) > 1 {
		sort.Ints(pos)
	}
	return score, pos, true
}

func matchTerm(q, t []rune, fold bool) (int, []int, bool) {
	eq := func(a, b rune) bool {
		if fold {
			return unicode.ToLower(a) == b
		}
		return a == b
	}
	// forward: first window containing the term as a subsequence
	qi, end := 0, -1
	for i := 0; i < len(t) && qi < len(q); i++ {
		if eq(t[i], q[qi]) {
			qi++
			if qi == len(q) {
				end = i
			}
		}
	}
	if end < 0 {
		return 0, nil, false
	}
	// backward from its end: the shortest window
	qi = len(q) - 1
	start := end
	for i := end; i >= 0; i-- {
		if eq(t[i], q[qi]) {
			qi--
			if qi < 0 {
				start = i
				break
			}
		}
	}
	// score the window, preferring word starts
	pos := make([]int, 0, len(q))
	score, qi, prev, chunk := 0, 0, -2, 0
	for i := start; i <= end && qi < len(q); i++ {
		if !eq(t[i], q[qi]) {
			continue
		}
		b := bonus(t, i)
		s := scoreMatch
		if prev == i-1 {
			// a consecutive run keeps the bonus of its first character
			s += max(b, chunk) + bonusConsecutive
		} else {
			chunk = b
			s += b
			if prev >= 0 {
				s -= penaltyGapStart + penaltyGapExtend*(i-prev-2)
			}
		}
		score += s
		pos = append(pos, i)
		prev = i
		qi++
	}
	return score, pos, true
}

func bonus(t []rune, i int) int {
	if i == 0 {
		return bonusBoundary
	}
	p, c := t[i-1], t[i]
	switch {
	case strings.ContainsRune(" /-_.:=,;|&()'\"", p):
		return bonusBoundary
	case unicode.IsLower(p) && unicode.IsUpper(c):
		return bonusCamel
	}
	return 0
}

// Result is a matched text with its score and matched positions.
type Result struct {
	Text  string
	Pos   []int
	Score int
	Index int // position in the texts given to the index
}

// Filter matches texts (given newest first) against query and returns them
// best first; equal scores keep the input order.
func Filter(query string, texts []string) []Result {
	return NewIndex(texts).Filter(query)
}

// Index holds texts prepared for repeated filtering while a query is typed.
type Index struct {
	texts     []string
	runes     [][]rune
	lastQuery string
	last      []int // indices matching lastQuery
}

func NewIndex(texts []string) *Index {
	ix := &Index{texts: texts, runes: make([][]rune, len(texts))}
	for i, t := range texts {
		ix.runes[i] = []rune(t)
	}
	return ix
}

// Filter returns the texts matching query, best first. When query extends
// the previous one, only the previous matches are searched.
func (ix *Index) Filter(query string) []Result {
	terms := strings.Fields(query)
	fold := strings.ToLower(query) == query
	qs := make([][]rune, len(terms))
	for i, t := range terms {
		qs[i] = []rune(t)
	}

	candidates := ix.last
	narrowing := ix.last != nil && strings.HasPrefix(query, ix.lastQuery) &&
		strings.Count(query, " ") == strings.Count(ix.lastQuery, " ") &&
		(strings.ToLower(ix.lastQuery) == ix.lastQuery) == fold
	var out []Result
	match := func(i int) {
		score, pos := 0, []int(nil)
		for _, q := range qs {
			s, p, ok := matchTerm(q, ix.runes[i], fold)
			if !ok {
				return
			}
			score += s
			pos = append(pos, p...)
		}
		if len(qs) > 1 {
			sort.Ints(pos)
		}
		out = append(out, Result{Text: ix.texts[i], Pos: pos, Score: score, Index: i})
	}
	if narrowing {
		for _, i := range candidates {
			match(i)
		}
	} else {
		for i := range ix.texts {
			match(i)
		}
	}
	ix.lastQuery = query
	ix.last = ix.last[:0:0]
	for _, r := range out {
		ix.last = append(ix.last, r.Index)
	}
	sort.SliceStable(out, func(a, b int) bool {
		if out[a].Score != out[b].Score {
			return out[a].Score > out[b].Score
		}
		return out[a].Index < out[b].Index
	})
	return out
}
