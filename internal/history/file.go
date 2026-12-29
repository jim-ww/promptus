// SPDX-License-Identifier: GPL-3.0-only

package history

import (
	"bytes"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// The history file is bash's. bash takes a line "#<digits>..." for the
// timestamp of the entry after it and ignores the rest of the line, where
// promptus keeps what it knows about the command:
//
//	#1700000000 st=000 lines=2 cwd=/home/user
//
// st is the exit status, in three digits so it can be updated in place;
// lines is there when the command has several, which bash reads back as one
// entry only with HISTTIMEFORMAT set; cwd is escaped (\\, \t, \n). When bash
// rewrites the file without HISTTIMEFORMAT these lines are gone.
type file struct {
	path      string
	multiline bool // bare entries can have several lines
	stamps    bool // HISTTIMEFORMAT set: bash writes timestamps

	st     os.FileInfo // the file when last read
	offset int64       // bytes already read
	tail   string      // the last line read, to notice a rewritten file

	lock  *os.File
	start int64 // size of the file at Begin
}

// SetFile changes the history file. Without one the entries stay.
func (h *History) SetFile(path string, timestamps bool) {
	h.stamps = timestamps
	if path != h.path && path != "" {
		h.reset()
		h.st, h.offset, h.tail = nil, 0, ""
	}
	h.path = path
}

// Refresh reads the entries added to the file since the last call, by this
// session or others; the whole file if it was rewritten.
func (h *History) Refresh() {
	if h.path == "" {
		return
	}
	defer h.acquire(unix.LOCK_SH)()
	h.refresh()
}

func (h *History) refresh() {
	f, err := os.Open(h.path)
	if err != nil {
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return
	}
	if h.st != nil && (!os.SameFile(st, h.st) || st.Size() < h.offset || !h.sameTail(f)) {
		h.reset()
		h.offset, h.tail = 0, ""
	}
	h.st = st
	if st.Size() == h.offset {
		return
	}
	b, err := io.ReadAll(io.NewSectionReader(f, h.offset, st.Size()-h.offset))
	if err != nil {
		return
	}
	data := string(b[:bytes.LastIndexByte(b, '\n')+1]) // a partial last line is read again next time
	nlines := strings.Count(data, "\n")
	if h.offset == 0 {
		first, _, _ := strings.Cut(data, "\n")
		h.multiline = isStamp(first) && h.stamps
		h.index = make(map[string]int, nlines/2)
		h.entries = make([]Entry, 0, nlines/2+1)
	}
	entries, n := parse(data, h.offset, h.multiline, nlines/2+1)
	for _, e := range entries {
		h.add(e)
	}
	h.read(data[:n])
}

// read moves the offset past data.
func (h *History) read(data string) {
	if data == "" {
		return
	}
	h.offset += int64(len(data))
	h.tail = data[strings.LastIndexByte(data[:len(data)-1], '\n')+1:]
	h.tail = h.tail[max(0, len(h.tail)-64):]
}

func (h *History) sameTail(f *os.File) bool {
	b := make([]byte, len(h.tail))
	_, err := f.ReadAt(b, h.offset-int64(len(b)))
	return err == nil && string(b) == h.tail || len(b) == 0
}

// acquire locks the lock file and returns the function that unlocks it. A
// lock held for long (a stopped shell) is not waited for.
func (h *History) acquire(how int) func() {
	if h.Lock == "" {
		return func() {}
	}
	f, err := os.OpenFile(h.Lock, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return func() {}
	}
	for range 200 {
		if err := unix.Flock(int(f.Fd()), how|unix.LOCK_NB); err != unix.EWOULDBLOCK && err != unix.EINTR {
			break
		}
		time.Sleep(time.Millisecond)
	}
	return func() { f.Close() }
}

// Begin locks the file; bash then appends its new entries, and Commit adds
// what is known about them.
func (h *History) Begin() (unlock func()) {
	unlock = h.acquire(unix.LOCK_EX)
	h.refresh()
	h.start = 0
	f, err := os.OpenFile(h.path, os.O_RDWR, 0)
	if err != nil {
		h.st, h.start = nil, 0 // not there: Commit makes it
		return unlock
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return unlock
	}
	h.start = st.Size()
	last := []byte{'\n'}
	if h.start > 0 {
		f.ReadAt(last, h.start-1)
	}
	if last[0] != '\n' { // bash would continue the line
		if n, _ := f.WriteAt([]byte{'\n'}, h.start); n == 1 {
			h.start++
			h.refresh()
		}
	}
	return unlock
}

// Commit adds the directory and, to the last one, the exit status of e to
// the entries bash appended since Begin, with a timestamp each. When it
// appended none, either its settings (HISTCONTROL, HISTIGNORE, set +o
// history) ignore the command, or it is the same as the last one: then the
// known entry is updated.
func (h *History) Commit(e Entry) error {
	f, err := os.OpenFile(h.path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if h.st != nil && !os.SameFile(st, h.st) || st.Size() < h.start {
		h.refresh()
		return nil
	}
	b := make([]byte, st.Size()-h.start)
	if _, err := f.ReadAt(b, h.start); err != nil && err != io.EOF {
		return err
	}
	entries, n := parse(string(b), h.start, true, len(b)/2+1)
	if len(entries) == 0 || n != len(b) {
		if i, ok := h.index[e.Cmd]; ok {
			e.info = h.entries[i].info
			h.Add(e)
			return setStatus(f, e)
		}
		return nil
	}
	var out strings.Builder
	for i := range entries {
		n := &entries[i]
		n.Cwd = e.Cwd
		if n.Status = -1; i == len(entries)-1 {
			n.Status = e.Status
		}
		n.info = 0
		if n.Status >= 0 {
			n.info = h.start + int64(out.Len()) + 1
		}
		out.WriteString(format(*n))
	}
	if _, err := f.WriteAt([]byte(out.String()), h.start); err != nil {
		return err
	}
	for _, n := range entries {
		if len(entries) == 1 && e.Cmd != "" && flatten(e.Cmd) == flatten(n.Cmd) {
			n.Cmd = e.Cmd // as typed, over several lines
		}
		h.Add(n)
	}
	if h.st == nil || h.offset == 0 {
		h.multiline = h.stamps
	}
	h.st, h.offset = st, h.start
	h.read(out.String())
	return nil
}

// Remember is Commit without a history file: cmd is the entry bash added to
// its list, "" for none.
func (h *History) Remember(cmd string, e Entry) {
	if cmd != "" {
		if e.Cmd == "" || flatten(e.Cmd) != flatten(cmd) {
			e.Cmd = cmd
		}
	} else if _, ok := h.index[e.Cmd]; !ok {
		return
	}
	h.Add(e)
}

// flatten compares commands as bash's history may keep them: entered over
// several lines, written as one with a space between the lines.
func flatten(s string) string { return strings.Join(strings.Fields(s), " ") }

// setStatus updates the status in the info line of e.
func setStatus(f *os.File, e Entry) error {
	if e.info == 0 || e.Status < 0 {
		return nil
	}
	b := make([]byte, 32)
	n, _ := f.ReadAt(b, e.info-1)
	line := string(b[:n])
	i := strings.Index(line, " st=")
	if !isStamp(line) || i < 0 || i+7 > n || strings.Trim(line[1:i], "0123456789") != "" {
		return nil // not the line it was
	}
	_, err := f.WriteAt([]byte(status(e.Status)), e.info-1+int64(i)+4)
	return err
}

func status(n int) string {
	s := strconv.Itoa(min(max(n, 0), 999))
	return "000"[len(s):] + s
}

func isStamp(l string) bool { return len(l) > 1 && l[0] == '#' && l[1] >= '0' && l[1] <= '9' }

// parse reads history file entries from data, which starts at offset base,
// and returns the bytes read: a timestamp without its command at the end is
// left. As readline (histfile.c read_history), with multiline a line without
// a timestamp continues the entry before it, else it is an entry; so it is
// after an entry of promptus, which has its number of lines.
func parse(data string, base int64, multiline bool, capHint int) (out []Entry, read int) {
	out = make([]Entry, 0, capHint)
	var cur Entry
	var lines int       // of the command, 0 when not known
	var ours bool       // the last timestamp is from promptus
	stamp, end := -1, 0 // start of the pending timestamp line, or -1
	next := func(at int) (string, int) {
		if j := strings.IndexByte(data[at:], '\n'); j >= 0 {
			return data[at : at+j], at + j + 1
		}
		return data[at:], len(data)
	}
	for pos := 0; pos < len(data); pos = end {
		var line string
		line, end = next(pos)
		if lines == 0 && isStamp(line) {
			e, n, info := parseStamp(line)
			if stamp < 0 || info { // else bash's timestamp after ours
				cur, lines, stamp, ours = e, n, pos, info
				if info && e.Status >= 0 {
					cur.info = base + int64(pos) + 1
				}
			}
			continue
		}
		switch {
		case lines > 0:
			for n := 1; n < lines && end < len(data); n++ {
				l, after := next(end)
				if _, _, info := parseStamp(l); isStamp(l) && info {
					break // lines were deleted
				}
				end = after
			}
			line = strings.TrimSuffix(data[pos:end], "\n")
		case stamp < 0 && multiline && !ours && len(out) > 0:
			out[len(out)-1].Cmd += "\n" + line
			continue
		}
		if stamp < 0 {
			cur, ours = Entry{Status: -1}, false
		}
		if cur.Cmd = line; line != "" {
			out = append(out, cur)
		}
		lines, stamp = 0, -1
	}
	if stamp >= 0 {
		return out, stamp
	}
	return out, len(data)
}

// parseStamp reads a timestamp line; info reports whether it has more than
// the time.
func parseStamp(line string) (e Entry, lines int, info bool) {
	e.Status = -1
	if line == "" {
		return e, 0, false
	}
	t, rest, _ := strings.Cut(line[1:], " ")
	e.Time, _ = strconv.ParseInt(t, 10, 64)
	for rest != "" {
		if cwd, ok := strings.CutPrefix(rest, "cwd="); ok {
			e.Cwd = unescape(cwd)
			return e, lines, true
		}
		var field string
		field, rest, _ = strings.Cut(rest, " ")
		k, v, _ := strings.Cut(field, "=")
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			continue
		}
		switch k {
		case "st":
			e.Status, info = n, true
		case "lines":
			lines, info = n, true
		}
	}
	return e, lines, info
}

// format is an entry as in the file.
func format(e Entry) string {
	s := "#" + strconv.FormatInt(max(e.Time, 0), 10)
	if e.Status >= 0 {
		s += " st=" + status(e.Status)
	}
	if n := strings.Count(e.Cmd, "\n") + 1; n > 1 || isStamp(e.Cmd) {
		s += " lines=" + strconv.Itoa(n)
	}
	return s + " cwd=" + escape(e.Cwd) + "\n" + e.Cmd + "\n"
}

var escaper = strings.NewReplacer(`\`, `\\`, "\t", `\t`, "\n", `\n`, "\r", `\r`)

func escape(s string) string { return escaper.Replace(s) }

func unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			switch s[i] {
			case 't':
				b.WriteByte('\t')
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			default:
				b.WriteByte(s[i])
			}
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
