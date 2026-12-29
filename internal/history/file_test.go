// SPDX-License-Identifier: GPL-3.0-only

package history

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func write(t testing.TB, path, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

// bashAppends is history -a with HISTTIMEFORMAT set.
func bashAppends(path string, cmds ...string) {
	f, _ := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	defer f.Close()
	for _, c := range cmds {
		fmt.Fprintf(f, "#1700000000\n%s\n", c)
	}
}

func save(t *testing.T, h *History, e Entry, written ...string) {
	t.Helper()
	unlock := h.Begin()
	defer unlock()
	bashAppends(h.path, written...)
	if err := h.Commit(e); err != nil {
		t.Fatal(err)
	}
}

func expect(t *testing.T, path, want string) {
	t.Helper()
	if b, _ := os.ReadFile(path); string(b) != want {
		t.Errorf("file:\n%s\nwant:\n%s", b, want)
	}
}

func TestEscapeRoundTrip(t *testing.T) {
	for _, s := range []string{"", "plain", "a\tb", "multi\nline", `back\slash`, "\\n literal"} {
		if got := unescape(escape(s)); got != s {
			t.Errorf("round trip %q: got %q", s, got)
		}
	}
}

func TestReadFile(t *testing.T) {
	tests := []struct {
		file   string
		stamps bool // HISTTIMEFORMAT set
		want   []string
	}{
		// starts with a timestamp, bash writes timestamps: multi-line entries
		{"#1700000000\nfor i in 1; do\necho $i\ndone\n#1700000100 extra=meta\nls\n", true,
			[]string{"ls", "for i in 1; do\necho $i\ndone"}},
		// same file without HISTTIMEFORMAT: one entry per line
		{"#1700000000\nfor i in 1; do\necho $i\ndone\n#1700000100\nls\n", false,
			[]string{"ls", "done", "echo $i", "for i in 1; do"}},
		// timestamps only later in the file: one entry per line
		{"old plain\n#1700000000\nfor x\ndone\n", true, []string{"done", "for x", "old plain"}},
		{"a\n\nb\n", false, []string{"b", "a"}},
		// the number of lines is known
		{"old\n#1 st=000 lines=2 cwd=/\na\nb\nexit\n", false, []string{"exit", "a\nb", "old"}},
		{"#1 st=000 lines=2 cwd=/\na\nb\nexit\n", true, []string{"exit", "a\nb"}},
		{"#1 st=000 cwd=/\na\nexit\n", true, []string{"exit", "a"}},
		{"#1 st=000 lines=1 cwd=/\n#1 comment\n", false, []string{"#1 comment"}},
		// some of its lines are gone
		{"#1 st=000 lines=3 cwd=/\na\n#2 st=000 cwd=/\nb\n", false, []string{"b", "a"}},
		{"#1 st=000 lines=3 cwd=/\na\n", false, []string{"a"}},
		// info without its command
		{"#1 st=000 cwd=/\n#2 st=000 cwd=/\nb\n", false, []string{"b"}},
		// a here-document
		{"#1 st=000 lines=4 cwd=/\ncat <<X\nh\nX\n\nls\n", false, []string{"ls", "cat <<X\nh\nX"}},
	}
	for _, tt := range tests {
		path := filepath.Join(t.TempDir(), "history")
		write(t, path, tt.file)
		h := New(path)
		h.stamps = tt.stamps
		h.Refresh()
		if got := h.Search(""); fmt.Sprint(got) != fmt.Sprint(tt.want) {
			t.Errorf("%q (stamps %v):\n got  %q\n want %q", tt.file, tt.stamps, got, tt.want)
		}
	}
}

func TestCommit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history")
	write(t, path, "old") // no newline at the end
	h := New(path)
	save(t, h, Entry{Cmd: "make", Cwd: "/a\tb", Status: 2}, "make")
	expect(t, path, "old\n#1700000000 st=002 cwd=/a\\tb\nmake\n")
	if got, ok := h.Suggest("m", "/"); ok {
		t.Errorf("suggested %q, which failed", got)
	}
	// not written again (ignoredups): the status changes
	save(t, h, Entry{Cmd: "make", Cwd: "/a", Status: 0})
	expect(t, path, "old\n#1700000000 st=000 cwd=/a\\tb\nmake\n")
	if got, _ := h.Suggest("m", "/"); got != "make" {
		t.Errorf("not suggested after it succeeded: %q", got)
	}
	// ignored
	save(t, h, Entry{Cmd: " secret", Status: 0})
	if got := h.Search("secret"); got != nil {
		t.Errorf("ignored command kept: %q", got)
	}
	// several: the status is of the last
	save(t, h, Entry{Cwd: "/", Status: 1}, "a\nb", "c")
	expect(t, path, "old\n#1700000000 st=000 cwd=/a\\tb\nmake\n#1700000000 lines=2 cwd=/\na\nb\n#1700000000 st=001 cwd=/\nc\n")
	// a here-document keeps the empty line bash wrote: the number of lines does not change
	save(t, h, Entry{Cwd: "/", Status: 0}, "cat <<X\nh\nX\n")
	expect(t, path, "old\n#1700000000 st=000 cwd=/a\\tb\nmake\n#1700000000 lines=2 cwd=/\na\nb\n#1700000000 st=001 cwd=/\nc\n#1700000000 st=000 lines=4 cwd=/\ncat <<X\nh\nX\n\n")
	if got, _ := h.Suggest("cat ", "/"); got != "cat <<X\nh\nX" {
		t.Errorf("here-document: %q", got)
	}

	other := New(path)
	other.Refresh()
	if got, want := other.Search(""), []string{"cat <<X\nh\nX", "c", "a\nb", "make", "old"}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("other session: got %q", got)
	}
	n := len(h.entries)
	if h.Refresh(); len(h.entries) != n {
		t.Error("read its own entries again")
	}
}

func TestMissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history")
	h := New(path)
	h.Refresh()
	save(t, h, Entry{Cwd: "/"}, "ls")
	expect(t, path, "#1700000000 st=000 cwd=/\nls\n")
	os.Remove(path)
	h.Refresh()
	save(t, h, Entry{Cwd: "/"}, "pwd")
	expect(t, path, "#1700000000 st=000 cwd=/\npwd\n")
}

func TestRewrittenFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history")
	write(t, path, "one\ntwo\nthree\n")
	h := New(path)
	h.Refresh()
	for _, tt := range []struct{ file, want string }{
		{"two\nthree\n", "[three two]"},                               // truncated (HISTFILESIZE)
		{"a much longer\nother file\n", "[other file a much longer]"}, // history -w
		{"", "[]"},
		{"x\n", "[x]"},
	} {
		write(t, path, tt.file)
		h.Refresh()
		if got := fmt.Sprint(h.Search("")); got != tt.want {
			t.Errorf("%q: got %s", tt.file, got)
		}
	}
	// replaced by a new file
	write(t, path+".new", "x\ny\n")
	os.Rename(path+".new", path)
	h.Refresh()
	if got := fmt.Sprint(h.Search("")); got != "[y x]" {
		t.Errorf("replaced: %s", got)
	}
}

func TestRemember(t *testing.T) {
	h := New("")
	h.Remember("ls", Entry{Cwd: "/", Status: 0})
	h.Remember("", Entry{Cmd: " secret"}) // ignored
	h.Remember("", Entry{Cmd: "ls", Status: 1})
	if got := h.Search(""); fmt.Sprint(got) != "[ls]" || !h.entries[h.index["ls"]].failed() {
		t.Errorf("got %q", got)
	}
}

// TestConcurrent has sessions save at the same time: each command keeps its
// own info.
func TestConcurrent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "history")
	var wg sync.WaitGroup
	for s := range 8 {
		wg.Go(func() {
			h := New(path)
			h.Lock = filepath.Join(dir, "lock")
			for i := range 50 {
				cmd := fmt.Sprintf("cmd %d\n%d", s, i)
				save(t, h, Entry{Cmd: cmd, Cwd: fmt.Sprintf("/%d", s), Status: s}, cmd)
			}
		})
	}
	wg.Wait()
	h := New(path)
	h.Refresh()
	if n := len(h.Entries()); n != 400 {
		t.Errorf("%d entries", n)
	}
	for _, e := range h.Entries() {
		if s := fmt.Sprint(e.Status); e.Cwd != "/"+s || !strings.HasPrefix(e.Cmd, "cmd "+s+"\n") {
			t.Errorf("mixed up: %+v", e)
		}
	}
}
