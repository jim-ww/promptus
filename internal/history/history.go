// Package history keeps the command history used for autosuggestions and
// history search: bash's HISTFILE (read once) plus promptus' own store with
// cwd, time and exit status per entry, shared between sessions.
//
// Store format: one entry per line, tab-separated fields
// time, status, cwd, command; cwd and command escaped (\\, \t, \n).
// Status -1 means unknown. The file is append-only; each entry is one write.
package history

import (
	"bufio"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type Entry struct {
	Cmd    string
	Cwd    string
	Time   int64
	Status int
}

type History struct {
	path    string
	offset  int64 // bytes of path already read
	entries []Entry
	index   map[string]int // cmd → position in entries

	storeLines int             // entries read from the store
	storeCmds  map[string]bool // distinct commands in the store
}

func New(path string) *History {
	return &History{path: path, index: map[string]int{}, storeCmds: map[string]bool{}}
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
	r := bufio.NewReader(f)
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			break // partial last line is read again next time
		}
		h.offset += int64(len(line))
		if e, ok := parse(strings.TrimSuffix(line, "\n")); ok {
			h.add(e)
			h.storeLines++
			h.storeCmds[e.Cmd] = true
		}
	}
}

// NeedsCompact reports whether the store has accumulated many duplicates.
func (h *History) NeedsCompact() bool {
	return h.storeLines > 2*len(h.storeCmds)+1000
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
		h.storeLines = len(h.storeCmds)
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
	h.storeCmds[e.Cmd] = true
	return nil
}

// Add records an entry in memory only.
func (h *History) Add(e Entry) { h.add(e) }

// Remove forgets a command in memory.
func (h *History) Remove(cmd string) {
	if i, ok := h.index[cmd]; ok {
		h.entries[i].Cmd = ""
		delete(h.index, cmd)
	}
}

// add keeps only the newest occurrence of a command.
func (h *History) add(e Entry) {
	if i, ok := h.index[e.Cmd]; ok {
		h.entries[i].Cmd = "" // tombstone
	}
	h.index[e.Cmd] = len(h.entries)
	h.entries = append(h.entries, e)
	if len(h.entries) > 2*len(h.index)+1024 {
		h.compact()
	}
}

func (h *History) compact() {
	out := h.entries[:0]
	for _, e := range h.entries {
		if e.Cmd != "" {
			h.index[e.Cmd] = len(out)
			out = append(out, e)
		}
	}
	h.entries = out
}

// Suggest returns the best history entry starting with prefix: the newest one
// run in cwd, else the newest anywhere. Entries that failed with "command not
// found" or refer to paths that no longer exist are skipped.
func (h *History) Suggest(prefix, cwd string) (string, bool) {
	if prefix == "" {
		return "", false
	}
	var any string
	for i := len(h.entries) - 1; i >= 0; i-- {
		e := &h.entries[i]
		if e.Cmd == "" || len(e.Cmd) <= len(prefix) || !strings.HasPrefix(e.Cmd, prefix) || e.Status == 127 {
			continue
		}
		if !pathsExist(e.Cmd, cwd) {
			continue
		}
		if e.Cwd == cwd {
			return e.Cmd, true
		}
		if any == "" {
			any = e.Cmd
		}
	}
	return any, any != ""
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
	f := strings.SplitN(line, "\t", 4)
	if len(f) != 4 {
		return Entry{}, false
	}
	t, err1 := strconv.ParseInt(f[0], 10, 64)
	st, err2 := strconv.Atoi(f[1])
	if err1 != nil || err2 != nil {
		return Entry{}, false
	}
	return Entry{Time: t, Status: st, Cwd: unescape(f[2]), Cmd: unescape(f[3])}, true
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
