// SPDX-License-Identifier: GPL-3.0-only

// Package history keeps the command history used for autosuggestions and
// history search: bash's HISTFILE (read once) plus promptus' own store with
// cwd, time and exit status per entry, shared between sessions.
//
// Store format: one entry per line, tab-separated fields
// time, status, cwd, command; cwd and command escaped (\\, \t, \n).
// Status -1 means unknown. The file is append-only; each entry is one write.
package history

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

type Entry struct {
	Cmd    string
	Cwd    string
	Time   int64
	Status int
	Prev   string // the command run before (not stored: the previous entry)
}

type History struct {
	path    string
	offset  int64 // bytes of path already read
	entries []Entry
	index   map[string]int    // cmd → position in entries
	sorted  []string          // distinct commands, sorted, for prefix lookups
	cwds    map[string]string // interned directories
	byCwd   map[string][]int  // positions in entries by directory, oldest first
	byPrev  map[string][]int  // positions in entries by previous command, oldest first; built by Prepare

	storeLines int // entries in the store file

	lastAdded   string // for Prev of entries read from files
	sessionLast string // the session's last command (Add)

	cache suggestion // last Suggest result
}

type suggestion struct {
	prefix, cwd, prev, result string
	valid                     bool
}

func New(path string) *History {
	return &History{path: path, index: map[string]int{}, cwds: map[string]string{}, byCwd: map[string][]int{}}
}

// LoadBash imports bash's history file; its entries are older than the
// store's. Follows readline's read_history (histfile.c): "#<digits>" lines are
// timestamps; when the file starts with one and bash writes timestamps
// (HISTTIMEFORMAT set), a line not preceded by a timestamp continues the
// previous entry. Otherwise every line is an entry and blank lines are skipped.
func (h *History) LoadBash(path string, writeTimestamps bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	isTS := func(l string) bool { return len(l) > 1 && l[0] == '#' && l[1] >= '0' && l[1] <= '9' }
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	multiline := len(lines) > 0 && isTS(lines[0]) && writeTimestamps
	var out []Entry
	var ts int64
	haveTS := false
	for _, line := range lines {
		line = strings.TrimSuffix(line, "\r")
		if isTS(line) {
			ts, _ = strconv.ParseInt(strings.Fields(line[1:])[0], 10, 64)
			haveTS = true
			continue
		}
		if line == "" && !multiline {
			continue
		}
		if !haveTS && multiline && len(out) > 0 {
			out[len(out)-1].Cmd += "\n" + line
			continue
		}
		e := Entry{Cmd: line, Status: -1}
		if haveTS {
			e.Time = ts
		}
		out = append(out, e)
		haveTS = false
	}
	for _, e := range out {
		h.add(e)
	}
}

// Refresh reads entries appended to the store since the last call, including
// those of other sessions.
func (h *History) Refresh() {
	f, err := os.Open(h.path)
	if err != nil {
		return
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil && st.Size() < h.offset {
		h.offset = 0 // compacted by another session; duplicates are merged by add
	}
	if _, err := f.Seek(h.offset, io.SeekStart); err != nil {
		return
	}
	b, err := io.ReadAll(f)
	if err != nil {
		return
	}
	// entries are substrings of one string: no allocation per line
	data := string(b[:bytes.LastIndexByte(b, '\n')+1]) // a partial last line is read again next time
	h.offset += int64(len(data))
	if h.index == nil || len(h.index) == 0 {
		n := strings.Count(data, "\n")
		h.index = make(map[string]int, n)
		h.entries = make([]Entry, 0, n)
	}
	for len(data) > 0 {
		i := strings.IndexByte(data, '\n')
		line := data[:i]
		data = data[i+1:]
		h.storeLines++
		if e, ok := parse(line); ok {
			if c, ok := h.cwds[e.Cwd]; ok {
				e.Cwd = c
			} else {
				h.cwds[e.Cwd] = e.Cwd
			}
			h.add(e)
		}
	}
}

// NeedsCompact reports whether the store has accumulated many duplicates.
func (h *History) NeedsCompact() bool {
	return h.storeLines > 2*len(h.index)+1000
}

// Compact rewrites the store keeping only the newest occurrence of each
// command. Entries appended by other sessions meanwhile are kept: the file is
// read again just before the rename.
func (h *History) Compact() error {
	data, err := os.ReadFile(h.path)
	if err != nil {
		return err
	}
	for {
		st, err := os.Stat(h.path)
		if err != nil {
			return err
		}
		if st.Size() > int64(len(data)) {
			f, err := os.Open(h.path)
			if err != nil {
				return err
			}
			more := make([]byte, st.Size()-int64(len(data)))
			_, err = f.ReadAt(more, int64(len(data)))
			f.Close()
			if err != nil {
				return err
			}
			data = append(data, more...)
		}
		out := compactLines(data)
		tmp := h.path + ".tmp"
		if err := os.WriteFile(tmp, out, 0o600); err != nil {
			return err
		}
		// retry if another session appended while we wrote
		if st2, err := os.Stat(h.path); err == nil && st2.Size() != st.Size() {
			continue
		}
		if err := os.Rename(tmp, h.path); err != nil {
			return err
		}
		h.offset = int64(len(out))
		h.storeLines = bytes.Count(out, []byte{'\n'})
		return nil
	}
}

// compactLines keeps the last occurrence of each command, in file order.
func compactLines(data []byte) []byte {
	lines := strings.SplitAfter(string(data), "\n")
	last := map[string]int{}
	for i, l := range lines {
		if e, ok := parse(strings.TrimSuffix(l, "\n")); ok && strings.HasSuffix(l, "\n") {
			last[e.Cmd] = i
		}
	}
	var b strings.Builder
	for i, l := range lines {
		if e, ok := parse(strings.TrimSuffix(l, "\n")); ok && last[e.Cmd] == i {
			b.WriteString(l)
		}
	}
	return []byte(b.String())
}

// Append records an entry in memory and in the store.
func (h *History) Append(e Entry) error {
	if strings.TrimSpace(e.Cmd) == "" {
		return nil
	}
	if e.Time == 0 {
		e.Time = time.Now().Unix()
	}
	h.Refresh()
	if i, ok := h.index[e.Cmd]; ok && e.Prev == "" {
		e.Prev = h.entries[i].Prev // from Add
	}
	h.add(e)
	if err := os.MkdirAll(filepath.Dir(h.path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(h.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	line := format(e)
	if _, err := f.WriteString(line); err != nil {
		return err
	}
	h.offset += int64(len(line))
	h.storeLines++
	return nil
}

// Add records an entry of this session in memory only. It follows the
// session's previous command.
func (h *History) Add(e Entry) {
	e.Prev = h.sessionLast
	h.sessionLast = e.Cmd
	h.add(e)
}

// Remove forgets a command in memory.
func (h *History) Remove(cmd string) {
	if i, ok := h.index[cmd]; ok {
		if cmd == h.sessionLast {
			h.sessionLast = h.entries[i].Prev
		}
		h.entries[i].Cmd = ""
		delete(h.index, cmd)
		if h.sorted != nil {
			j := sort.SearchStrings(h.sorted, cmd)
			h.sorted = append(h.sorted[:j], h.sorted[j+1:]...)
		}
		h.cache.valid = false
	}
}

// add keeps only the newest occurrence of a command.
func (h *History) add(e Entry) {
	h.cache.valid = false
	if e.Prev == "" {
		e.Prev = h.lastAdded
	}
	h.lastAdded = e.Cmd
	if i, ok := h.index[e.Cmd]; ok {
		h.entries[i].Cmd = "" // tombstone
	} else if h.sorted != nil {
		j := sort.SearchStrings(h.sorted, e.Cmd)
		h.sorted = append(h.sorted, "")
		copy(h.sorted[j+1:], h.sorted[j:])
		h.sorted[j] = e.Cmd
	}
	h.index[e.Cmd] = len(h.entries)
	if e.Cwd != "" {
		h.byCwd[e.Cwd] = append(h.byCwd[e.Cwd], len(h.entries))
	}
	if e.Prev != "" && h.byPrev != nil {
		h.byPrev[e.Prev] = append(h.byPrev[e.Prev], len(h.entries))
	}
	h.entries = append(h.entries, e)
	if len(h.entries) > 2*len(h.index)+1024 {
		h.compact()
	}
}

func (h *History) compact() {
	out := h.entries[:0]
	clear(h.byCwd)
	if h.byPrev != nil {
		clear(h.byPrev)
	}
	for _, e := range h.entries {
		if e.Cmd != "" {
			h.index[e.Cmd] = len(out)
			if e.Cwd != "" {
				h.byCwd[e.Cwd] = append(h.byCwd[e.Cwd], len(out))
			}
			if e.Prev != "" && h.byPrev != nil {
				h.byPrev[e.Prev] = append(h.byPrev[e.Prev], len(out))
			}
			out = append(out, e)
		}
	}
	h.entries = out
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
// run in cwd, run after the previous command, any. Entries that failed with
// "command not found" or refer to paths that no longer exist are skipped.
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
		return e.Cmd != "" && len(e.Cmd) > len(prefix) && strings.HasPrefix(e.Cmd, prefix) && e.Status != 127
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
			if r <= bestRank || e.Status == 127 || !pathsExist(e.Cmd, cwd) {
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
	if from < 0 || from > len(h.entries) {
		from = len(h.entries)
	}
	for i := from - 1; i >= 0; i-- {
		if e := &h.entries[i]; e.Cmd != "" && e.Cmd != query && strings.Contains(e.Cmd, query) {
			return e.Cmd, i, true
		}
	}
	return "", 0, false
}

// Newer is Older towards the newest entries: the oldest entry containing
// query that is newer than position from.
func (h *History) Newer(query string, from int) (cmd string, pos int, ok bool) {
	for i := max(from+1, 0); i < len(h.entries); i++ {
		if e := &h.entries[i]; e.Cmd != "" && e.Cmd != query && strings.Contains(e.Cmd, query) {
			return e.Cmd, i, true
		}
	}
	return "", 0, false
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

// Search returns history entries containing query, newest first.
func (h *History) Search(query string) []string {
	var out []string
	for i := len(h.entries) - 1; i >= 0; i-- {
		e := &h.entries[i]
		if e.Cmd != "" && e.Cmd != query && strings.Contains(e.Cmd, query) {
			out = append(out, e.Cmd)
		}
	}
	return out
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

// pathsExist checks the arguments that look like paths.
func pathsExist(cmd, cwd string) bool {
	if strings.ContainsAny(cmd, "\n'\"$`") {
		return true // not worth guessing at quoting and expansions
	}
	f := strings.Fields(cmd)
	for _, w := range f[min(1, len(f)):] {
		if strings.HasPrefix(w, "-") || !strings.ContainsAny(w, "/") {
			continue
		}
		p := w
		if strings.HasPrefix(p, "~/") {
			home, _ := os.UserHomeDir()
			p = filepath.Join(home, p[2:])
		} else if !filepath.IsAbs(p) {
			p = filepath.Join(cwd, p)
		}
		if _, err := os.Lstat(p); err != nil {
			return false
		}
	}
	return true
}

func format(e Entry) string {
	return strconv.FormatInt(e.Time, 10) + "\t" + strconv.Itoa(e.Status) + "\t" +
		escape(e.Cwd) + "\t" + escape(e.Cmd) + "\n"
}

func parse(line string) (Entry, bool) {
	var f [3]string
	for i := range f {
		j := strings.IndexByte(line, '\t')
		if j < 0 {
			return Entry{}, false
		}
		f[i], line = line[:j], line[j+1:]
	}
	t, err1 := strconv.ParseInt(f[0], 10, 64)
	st, err2 := strconv.Atoi(f[1])
	if err1 != nil || err2 != nil {
		return Entry{}, false
	}
	return Entry{Time: t, Status: st, Cwd: unescape(f[2]), Cmd: unescape(line)}, true
}

var escaper = strings.NewReplacer(`\`, `\\`, "\t", `\t`, "\n", `\n`)

func escape(s string) string { return escaper.Replace(s) }

func unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b bytes.Buffer
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			switch s[i] {
			case 't':
				b.WriteByte('\t')
			case 'n':
				b.WriteByte('\n')
			default:
				b.WriteByte(s[i])
			}
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
