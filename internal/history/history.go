// SPDX-License-Identifier: GPL-3.0-only

// Package history reads bash's history file for autosuggestions and history
// search. bash writes the file; promptus adds the exit status and directory
// of its commands to their timestamp lines (file.go).
package history

import (
	"os"
	"sort"
	"strings"

	"github.com/jim-ww/promptus/internal/paths"
)

type Entry struct {
	Cmd    string
	Cwd    string
	Time   int64
	Status int
	Prev   string // the command run before (not stored: the previous entry)
	worked bool   // some run of it succeeded (not stored: from the earlier entries)
	info   int64  // offset of the info line in the file, plus one; 0 without a status there
}

// failed reports an error exit. Commands ended by a signal (128+n), such as
// a server stopped with Ctrl-C, did not fail; an unknown status is no failure.
func (e *Entry) failed() bool {
	return e.Status > 0 && (e.Status <= 128 || e.Status > 128+64)
}

type History struct {
	Lock string // lock file shared by the sessions

	file
	entries []Entry
	index   map[string]int   // cmd → position in entries
	sorted  []string         // distinct commands, sorted, for prefix lookups
	byCwd   map[string][]int // positions in entries by directory, oldest first
	byPrev  map[string][]int // positions in entries by previous command, oldest first; built by Prepare

	lastAdded   string // for Prev of entries read from files
	sessionLast string // the session's last command (Add)

	suggestFailed string     // see SetSuggestFailed
	cache         suggestion // last Suggest result
}

// SetSuggestFailed sets which commands whose last run failed are suggested:
// "1" all, "0" none, else those that succeeded before. These can fail for
// reasons outside of them; the others are mostly typos.
func (h *History) SetSuggestFailed(mode string) {
	if mode != h.suggestFailed {
		h.suggestFailed, h.cache.valid = mode, false
	}
}

// hidden reports a command not suggested because it failed.
func (h *History) hidden(e *Entry) bool {
	switch h.suggestFailed {
	case "0":
		return e.failed()
	case "1":
		return false
	}
	return e.failed() && !e.worked
}

type suggestion struct {
	prefix, cwd, prev, result string
	valid                     bool
}

// New is the history in bash's history file at path; "" for none.
func New(path string) *History {
	h := &History{file: file{path: path}}
	h.reset()
	return h
}

func (h *History) reset() {
	h.entries, h.sorted, h.byPrev, h.lastAdded = nil, nil, nil, ""
	h.index, h.byCwd = map[string]int{}, map[string][]int{}
	h.cache.valid = false
}

// Add records an entry of this session in memory only. It follows the
// session's previous command.
func (h *History) Add(e Entry) {
	e.Prev = h.sessionLast
	h.sessionLast = e.Cmd
	h.add(e)
}

// add keeps only the newest occurrence of a command.
func (h *History) add(e Entry) {
	h.cache.valid = false
	e.Cmd = strings.TrimRight(e.Cmd, "\n") // bash ends here-documents with one
	if e.Cmd == "" {
		return
	}
	if e.Prev == "" {
		e.Prev = h.lastAdded
	}
	h.lastAdded = e.Cmd
	e.worked = e.Status == 0
	if i, ok := h.index[e.Cmd]; ok {
		e.worked = e.worked || h.entries[i].worked
		h.entries[i].Cmd = "" // tombstone
	} else if h.sorted != nil {
		j := sort.SearchStrings(h.sorted, e.Cmd)
		h.sorted = append(h.sorted, "")
		copy(h.sorted[j+1:], h.sorted[j:])
		h.sorted[j] = e.Cmd
	}
	h.push(e)
	if len(h.entries) > 2*len(h.index)+1024 {
		h.compact()
	}
}

// push appends an entry and indexes it.
func (h *History) push(e Entry) {
	i := len(h.entries)
	h.index[e.Cmd] = i
	if e.Cwd != "" {
		h.byCwd[e.Cwd] = append(h.byCwd[e.Cwd], i)
	}
	if e.Prev != "" && h.byPrev != nil {
		h.byPrev[e.Prev] = append(h.byPrev[e.Prev], i)
	}
	h.entries = append(h.entries, e)
}

// compact drops the tombstones.
func (h *History) compact() {
	old := h.entries
	h.entries = old[:0]
	clear(h.byCwd)
	clear(h.byPrev)
	for _, e := range old {
		if e.Cmd != "" {
			h.push(e)
		}
	}
}

// Prepare builds the prefix and previous command indexes; done by the
// first Suggest otherwise.
func (h *History) Prepare() {
	if h.sorted != nil {
		return
	}
	h.byPrev = make(map[string][]int, len(h.index))
	for i, e := range h.entries {
		if e.Cmd != "" && e.Prev != "" {
			h.byPrev[e.Prev] = append(h.byPrev[e.Prev], i)
		}
	}
	h.sorted = make([]string, 0, len(h.index))
	for c := range h.index {
		h.sorted = append(h.sorted, c)
	}
	sort.Strings(h.sorted)
}

// Suggest returns the best history entry starting with prefix, newest
// first within each rank: run in cwd after the session's previous command,
// run in cwd, run after the previous command, any. Commands that
// failed (SetSuggestFailed) or that refer to paths that no longer exist are
// skipped.
func (h *History) Suggest(prefix, cwd string) (string, bool) {
	if prefix == "" {
		return "", false
	}
	// a longer prefix that the previous result still matches has the same
	// result: it is the best among fewer candidates
	c := &h.cache
	if c.valid && c.cwd == cwd && c.prev == h.sessionLast && strings.HasPrefix(prefix, c.prefix) &&
		(c.result == "" || strings.HasPrefix(c.result, prefix) && len(c.result) > len(prefix)) {
		return c.result, c.result != ""
	}
	r := h.suggest(prefix, cwd)
	*c = suggestion{prefix, cwd, h.sessionLast, r, true}
	return r, r != ""
}

func (h *History) suggest(prefix, cwd string) string {
	h.Prepare()
	prev := h.sessionLast
	after := func(e *Entry) bool { return prev != "" && e.Prev == prev }
	// cheap checks first; paths are checked for entries that would win
	matches := func(e *Entry) bool {
		return e.Cmd != "" && len(e.Cmd) > len(prefix) && strings.HasPrefix(e.Cmd, prefix) && !h.hidden(e)
	}
	lo := sort.SearchStrings(h.sorted, prefix)
	if lo < len(h.sorted) && h.sorted[lo] == prefix {
		lo++
	}
	hi := lo + sort.Search(len(h.sorted)-lo, func(i int) bool { return !strings.HasPrefix(h.sorted[lo+i], prefix) })
	if hi-lo <= 512 {
		// few candidates: rank them all, newest first
		pos := make([]int, 0, hi-lo)
		for _, cmd := range h.sorted[lo:hi] {
			pos = append(pos, h.index[cmd])
		}
		sort.Sort(sort.Reverse(sort.IntSlice(pos)))
		best, bestRank := "", -1
		for _, i := range pos {
			e := &h.entries[i]
			r := 0
			if e.Cwd == cwd {
				r += 2
			}
			if after(e) {
				r++
			}
			if r <= bestRank || h.hidden(e) || !pathsExist(e.Cmd, cwd) {
				continue
			}
			if best, bestRank = e.Cmd, r; r == 3 {
				break
			}
		}
		return best
	}
	// many: the newest of each rank, from the indexes
	usable := func(e *Entry) bool { return matches(e) && pathsExist(e.Cmd, cwd) }
	var afterAny string
	if prev != "" {
		in := h.byPrev[prev]
		for j := len(in) - 1; j >= 0; j-- {
			if e := &h.entries[in[j]]; (e.Cwd == cwd || afterAny == "") && usable(e) {
				if e.Cwd == cwd {
					return e.Cmd
				}
				afterAny = e.Cmd
			}
		}
	}
	in := h.byCwd[cwd]
	for j := len(in) - 1; j >= 0; j-- {
		if e := &h.entries[in[j]]; usable(e) {
			return e.Cmd
		}
	}
	if afterAny != "" {
		return afterAny
	}
	for i := len(h.entries) - 1; i >= 0; i-- {
		if e := &h.entries[i]; usable(e) {
			return e.Cmd
		}
	}
	return ""
}

// Older returns the newest entry containing query (and not equal to it) that
// is older than position from, and its position; from -1 starts at the
// newest. ok is false when there is none.
func (h *History) Older(query string, from int) (cmd string, pos int, ok bool) {
	return h.Find(containing(query), from, true)
}

// Newer is Older towards the newest entries: the oldest entry containing
// query that is newer than position from.
func (h *History) Newer(query string, from int) (cmd string, pos int, ok bool) {
	return h.Find(containing(query), from, false)
}

func containing(query string) func(string) bool {
	return func(cmd string) bool { return cmd != query && strings.Contains(cmd, query) }
}

// Find returns the entry nearest to position from (-1: after the newest)
// that match accepts, towards the older entries or the newer ones, and its
// position.
func (h *History) Find(match func(string) bool, from int, older bool) (cmd string, pos int, ok bool) {
	if from < 0 || from > len(h.entries) {
		if !older {
			return "", 0, false
		}
		from = len(h.entries)
	}
	step := 1
	if older {
		step = -1
	}
	for i := from + step; i >= 0 && i < len(h.entries); i += step {
		if e := &h.entries[i]; e.Cmd != "" && match(e.Cmd) {
			return e.Cmd, i, true
		}
	}
	return "", 0, false
}

// At returns the entry at a position from Older or Newer.
func (h *History) At(pos int) (string, bool) {
	if pos < 0 || pos >= len(h.entries) || h.entries[pos].Cmd == "" {
		return "", false
	}
	return h.entries[pos].Cmd, true
}

// Entries returns all entries, newest first.
func (h *History) Entries() []Entry {
	out := make([]Entry, 0, len(h.index))
	for i := len(h.entries) - 1; i >= 0; i-- {
		if h.entries[i].Cmd != "" {
			out = append(out, h.entries[i])
		}
	}
	return out
}

// pathsExist checks the arguments that are paths of files. Others with a
// slash are not checked: URLs, branches (origin/main), patterns (./...),
// and relative names whose first directory does not exist either.
func pathsExist(cmd, cwd string) bool {
	if strings.ContainsAny(cmd, "\n'\"$`\\") {
		return true // not worth guessing at quoting and expansions
	}
	f := strings.FieldsFunc(cmd, func(r rune) bool { return strings.ContainsRune(" \t;&|<>()", r) })
	for _, w := range f[min(1, len(f)):] {
		first, rest, slash := strings.Cut(w, "/")
		if !slash || strings.HasPrefix(w, "-") || strings.ContainsAny(w, "*?[{:") || strings.Contains(w, "...") {
			continue
		}
		if first != "" && first != "~" && rest != "" {
			if _, err := os.Lstat(paths.Abs(first, cwd)); err != nil {
				continue
			}
		}
		if _, err := os.Lstat(paths.Abs(w, cwd)); err != nil {
			return false
		}
	}
	return true
}
