// SPDX-License-Identifier: GPL-3.0-only

// Package fuzzy scores how well a query matches a text, fzf style: the
// query's characters must appear in order; matches at word starts and in
// consecutive runs score higher, gaps lower.
package fuzzy

import (
	"slices"
	"sort"
	"strings"
	"unicode"
	"unsafe"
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
	qs, fold := parseQuery(query)
	return matchText(qs, text, nil, fold, true)
}

func parseQuery(query string) ([][]rune, bool) {
	terms := strings.Fields(query)
	qs := make([][]rune, len(terms))
	for i, t := range terms {
		qs[i] = []rune(t)
	}
	return qs, strings.ToLower(query) == query
}

// matchText matches all terms; runes is text as runes when it is not ASCII.
func matchText(qs [][]rune, text string, runes []rune, fold, wantPos bool) (score int, pos []int, ok bool) {
	for _, q := range qs {
		var s int
		var p []int
		if runes == nil && isASCII(text) {
			// a read-only view of the string's bytes: no copy
			s, p, ok = matchTerm(q, unsafe.Slice(unsafe.StringData(text), len(text)), fold, wantPos)
		} else {
			if runes == nil {
				runes = []rune(text)
			}
			s, p, ok = matchTerm(q, runes, fold, wantPos)
		}
		if !ok {
			return 0, nil, false
		}
		score += s
		pos = append(pos, p...)
	}
	if len(qs) > 1 {
		sort.Ints(pos)
	}
	return score, pos, true
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

func matchTerm[T byte | rune](q []rune, t []T, fold, wantPos bool) (int, []int, bool) {
	eq := func(a T, b rune) bool { return fold && lower(rune(a)) == b || rune(a) == b }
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
	var pos []int
	if wantPos {
		pos = make([]int, 0, len(q))
	}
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
		if wantPos {
			pos = append(pos, i)
		}
		prev = i
		qi++
	}
	return score, pos, true
}

func lower(c rune) rune {
	switch {
	case c >= 'A' && c <= 'Z':
		return c + 'a' - 'A'
	case c < 0x80:
		return c
	}
	return unicode.ToLower(c)
}

func bonus[T byte | rune](t []T, i int) int {
	if i == 0 {
		return bonusBoundary
	}
	p, c := rune(t[i-1]), rune(t[i])
	switch {
	case strings.ContainsRune(" /-_.:=,;|&()'\"", p):
		return bonusBoundary
	case unicode.IsLower(p) && unicode.IsUpper(c):
		return bonusCamel
	}
	return 0
}

// Result is a matched text with its score.
type Result struct {
	Text  string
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
	runes     map[int][]rune // texts that are not ASCII
	lastQuery string
	last      []int // indices matching lastQuery
}

func NewIndex(texts []string) *Index {
	ix := &Index{texts: texts, runes: map[int][]rune{}}
	for i, t := range texts {
		if !isASCII(t) {
			ix.runes[i] = []rune(t)
		}
	}
	return ix
}

// Positions returns the rune indices in result r's text matched by query.
func (ix *Index) Positions(query string, r Result) []int {
	qs, fold := parseQuery(query)
	_, pos, _ := matchText(qs, r.Text, ix.runes[r.Index], fold, true)
	return pos
}

// Filter returns the texts matching query, best first. When query extends
// the previous one, only the previous matches are searched.
func (ix *Index) Filter(query string) []Result {
	qs, fold := parseQuery(query)
	if len(qs) == 0 {
		ix.last = nil
		out := make([]Result, len(ix.texts))
		for i, t := range ix.texts {
			out[i] = Result{Text: t, Index: i}
		}
		return out
	}
	narrowing := ix.last != nil && strings.HasPrefix(query, ix.lastQuery) &&
		strings.Count(query, " ") == strings.Count(ix.lastQuery, " ") &&
		(strings.ToLower(ix.lastQuery) == ix.lastQuery) == fold
	var out []Result
	match := func(i int) {
		if score, _, ok := matchText(qs, ix.texts[i], ix.runes[i], fold, false); ok {
			out = append(out, Result{Text: ix.texts[i], Score: score, Index: i})
		}
	}
	if narrowing {
		for _, i := range ix.last {
			match(i)
		}
	} else {
		for i := range ix.texts {
			match(i)
		}
	}
	ix.lastQuery = query
	ix.last = make([]int, len(out))
	for i, r := range out {
		ix.last[i] = r.Index
	}
	// indices are distinct: a total order, no stable sort needed
	slices.SortFunc(out, func(a, b Result) int {
		if a.Score != b.Score {
			return b.Score - a.Score
		}
		return a.Index - b.Index
	})
	return out
}
