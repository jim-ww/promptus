// SPDX-License-Identifier: GPL-3.0-only

package history

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// Search returns history entries containing query, newest first.
func (h *History) Search(query string) []string {
	var out []string
	for pos := -1; ; {
		cmd, p, ok := h.Older(query, pos)
		if !ok {
			return out
		}
		out, pos = append(out, cmd), p
	}
}

func TestEscapeRoundTrip(t *testing.T) {
	for _, s := range []string{"", "plain", "a\tb", "multi\nline", `back\slash`, "\\n literal"} {
		if got := unescape(escape(s)); got != s {
			t.Errorf("round trip %q: got %q", s, got)
		}
	}
}

func TestStoreSharedBetweenSessions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history")
	a, b := New(path), New(path)
	if err := a.Append(Entry{Cmd: "echo one", Cwd: "/x", Status: 0}); err != nil {
		t.Fatal(err)
	}
	if err := a.Append(Entry{Cmd: "for i in 1 2; do\n\techo $i\ndone", Cwd: "/x", Status: 0}); err != nil {
		t.Fatal(err)
	}
	b.Refresh()
	if got := b.Search("echo"); len(got) != 2 || got[0] != "for i in 1 2; do\n\techo $i\ndone" || got[1] != "echo one" {
		t.Errorf("other session sees %q", got)
	}
}

func TestDuplicatesKeepNewest(t *testing.T) {
	h := New(filepath.Join(t.TempDir(), "history"))
	for _, c := range []string{"ls -l", "pwd", "ls -l"} {
		h.Append(Entry{Cmd: c, Status: 0})
	}
	if got := h.Search(""); len(got) != 2 || got[0] != "ls -l" || got[1] != "pwd" {
		t.Errorf("got %q", got)
	}
}

func TestSuggest(t *testing.T) {
	dir := t.TempDir()
	os.Mkdir(filepath.Join(dir, "sub"), 0o755)
	h := New(filepath.Join(t.TempDir(), "history"))
	for _, e := range []Entry{
		{Cmd: "ls -la", Cwd: dir, Status: 0},
		{Cmd: "ls -l", Cwd: "/elsewhere", Status: 0},
		{Cmd: "lss", Cwd: dir, Status: 127},
		{Cmd: "cat sub/gone.txt", Cwd: dir, Status: 0},
		{Cmd: "cd sub/", Cwd: dir, Status: 0},
	} {
		h.Append(e)
	}
	tests := []struct{ prefix, want string }{
		{"ls", "ls -la"}, // same cwd wins over newer elsewhere
		{"ls -l", "ls -la"},
		{"cat", ""}, // path no longer exists
		{"cd ", "cd sub/"},
		{"ls -la", ""}, // exact match is not a suggestion
		{"", ""},
	}
	for _, tt := range tests {
		got, _ := h.Suggest(tt.prefix, dir)
		if got != tt.want {
			t.Errorf("Suggest(%q) = %q, want %q", tt.prefix, got, tt.want)
		}
	}
}

func TestPathsExist(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "src"), 0o700)
	os.WriteFile(filepath.Join(dir, "src", "a.c"), nil, 0o600)
	for cmd, want := range map[string]bool{
		"cat src/a.c":                   true,
		"cat src/gone.c":                false,
		"cat ./gone":                    false,
		"cat ../gone":                   false,
		"ls /nonexistent/x":             false,
		"ls ~/nonexistent-dir/x":        false,
		"cd gone/":                      false,
		"cat src/a.c; ls":               true,
		"(cat src/a.c)":                 true,
		"cat src/gone.c; ls":            false,
		"make 2>/dev/null":              true,
		"go test ./...":                 true,
		"go test ./src/...":             true,
		"ls src/*.go":                   true,
		"curl https://example.org/a":    true,
		"git log origin/main":           true,
		"docker run -v /gone:/b user/i": true,
		"sed s/a/b/ f":                  true,
	} {
		if got := pathsExist(cmd, dir); got != want {
			t.Errorf("%q: got %v", cmd, got)
		}
	}
}

func TestSuggestFailed(t *testing.T) {
	for _, filler := range []int{0, 1000} { // ranked candidates, then the scan
		h := New(filepath.Join(t.TempDir(), "history"))
		for i := range filler {
			h.Append(Entry{Cmd: fmt.Sprintf("cmd %d", i), Cwd: "/r", Status: 1})
		}
		for _, tt := range []struct {
			status int
			want   string
		}{
			{0, "cmd x"},
			{-1, "cmd x"}, // unknown
			{1, ""},
			{2, ""},
			{127, ""},
			{128, ""},      // git's fatal errors
			{130, "cmd x"}, // Ctrl-C
			{143, "cmd x"},
			{255, ""},
			{0, "cmd x"}, // succeeded since
		} {
			h.Append(Entry{Cmd: "cmd x", Cwd: "/r", Status: tt.status})
			if got, _ := h.Suggest("cmd", "/r"); got != tt.want {
				t.Errorf("filler %d, status %d: got %q, want %q", filler, tt.status, got, tt.want)
			}
		}
	}
}

func TestLoadBash(t *testing.T) {
	tests := []struct {
		file       string
		timestamps bool // HISTTIMEFORMAT set
		want       []string
	}{
		// starts with a timestamp, bash writes timestamps: multi-line entries
		{"#1700000000\nfor i in 1; do\necho $i\ndone\n#1700000100 extra=meta\nls\n", true,
			[]string{"ls", "for i in 1; do\necho $i\ndone"}},
		// same file without HISTTIMEFORMAT: one entry per line
		{"#1700000000\nfor i in 1; do\necho $i\ndone\n#1700000100\nls\n", false,
			[]string{"ls", "done", "echo $i", "for i in 1; do"}},
		// timestamps only later in the file: one entry per line
		{"old plain\n#1700000000\nfor x\ndone\n", true,
			[]string{"done", "for x", "old plain"}},
		// blank lines skipped
		{"a\n\nb\n", false, []string{"b", "a"}},
	}
	for _, tt := range tests {
		path := filepath.Join(t.TempDir(), "bash_history")
		os.WriteFile(path, []byte(tt.file), 0o600)
		h := New(filepath.Join(t.TempDir(), "history"))
		h.LoadBash(path, tt.timestamps)
		if got := h.Search(""); fmt.Sprint(got) != fmt.Sprint(tt.want) {
			t.Errorf("%q (timestamps %v):\n got  %q\n want %q", tt.file, tt.timestamps, got, tt.want)
		}
	}
}

func TestCompact(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history")
	a := New(path)
	for i := range 2500 {
		cmd := []string{"ls", "pwd", "make"}[i%3]
		if err := a.Append(Entry{Cmd: cmd, Status: 0, Time: int64(i)}); err != nil {
			t.Fatal(err)
		}
	}
	b := New(path)
	b.Refresh()
	if !b.NeedsCompact() {
		t.Fatal("no compaction needed")
	}
	if err := b.Compact(); err != nil {
		t.Fatal(err)
	}
	c := New(path)
	c.Refresh()
	if c.storeLines != 3 {
		t.Errorf("%d lines after compaction", c.storeLines)
	}
	// newest occurrence kept, in order: 2497 pwd, 2498 make, 2499 ls
	if got := c.Search(""); len(got) != 3 || got[0] != "ls" || got[2] != "pwd" {
		t.Errorf("got %q", got)
	}
	// appends after compaction are still read, also by a session that read
	// the file before it was compacted
	a.Append(Entry{Cmd: "newer", Status: 0})
	b.Refresh()
	if got := b.Search("new"); len(got) != 1 {
		t.Errorf("append after compaction not seen: %q", got)
	}
	c.Append(Entry{Cmd: "newest", Status: 0})
	a.Refresh()
	if got := a.Search("newest"[:4]); len(got) != 2 {
		t.Errorf("append after compaction not seen: %q", got)
	}
}

func TestSuggestAfterPrevious(t *testing.T) {
	for _, filler := range []int{0, 1000} { // ranked candidates, then the scan
		h := New(filepath.Join(t.TempDir(), "history"))
		add := func(cmd, cwd string) { h.Append(Entry{Cmd: cmd, Cwd: cwd, Status: 0}) }
		add("git add .", "/p")
		add("git commit -m wip", "/p")
		add("git add .", "/q")  // newest git add: followed by commit before
		add("git status", "/q") // newer than commit, but after another command
		add("git commit --amend", "/q")
		for i := range filler {
			add(fmt.Sprintf("git c%d", i), "/r")
		}
		// a new session: no previous command, newest in cwd
		if got, _ := h.Suggest("g", "/p"); got != "git commit -m wip" {
			t.Errorf("filler %d: no previous: %q", filler, got)
		}
		h.Add(Entry{Cmd: "git add .", Cwd: "/q"})
		for _, tt := range []struct{ prefix, cwd, want string }{
			{"git ", "/q", "git status"},          // in cwd after "git add .", then newest in cwd
			{"git c", "/q", "git commit --amend"}, // newest in cwd
			{"git c", "/s", "git commit -m wip"},  // after "git add ." beats newer
		} {
			if got, _ := h.Suggest(tt.prefix, tt.cwd); got != tt.want {
				t.Errorf("filler %d: Suggest(%q, %s) = %q, want %q", filler, tt.prefix, tt.cwd, got, tt.want)
			}
		}
	}
}

// TestSuggestMany covers the ranking with more candidates than are ranked
// one by one.
func TestSuggestMany(t *testing.T) {
	dir := t.TempDir()
	h := New(filepath.Join(t.TempDir(), "history"))
	h.Append(Entry{Cmd: "cmd here", Cwd: dir})
	h.Append(Entry{Cmd: "make", Cwd: "/else"})
	h.Append(Entry{Cmd: "cmd after make", Cwd: "/else"})
	for i := range 600 {
		h.Append(Entry{Cmd: fmt.Sprintf("cmd %d", i), Cwd: "/else"})
	}
	if got, _ := h.Suggest("cmd", dir); got != "cmd here" {
		t.Errorf("in cwd: got %q", got)
	}
	if got, _ := h.Suggest("cmd", "/nowhere"); got != "cmd 599" {
		t.Errorf("newest: got %q", got)
	}
	h.Add(Entry{Cmd: "make", Cwd: "/else"}) // this session's previous command
	if got, _ := h.Suggest("cmd", "/nowhere"); got != "cmd after make" {
		t.Errorf("after the previous command: got %q", got)
	}
	h.Append(Entry{Cmd: "cmd after make", Cwd: dir})
	h.Add(Entry{Cmd: "make", Cwd: dir})
	if got, _ := h.Suggest("cmd", dir); got != "cmd after make" {
		t.Errorf("after the previous command, in cwd: got %q", got)
	}
}

func TestCompactMissingFile(t *testing.T) {
	h := New(filepath.Join(t.TempDir(), "history"))
	if err := h.Compact(); err == nil {
		t.Error("no error")
	}
}

func TestAt(t *testing.T) {
	h := New(filepath.Join(t.TempDir(), "history"))
	h.Add(Entry{Cmd: "a"})
	if cmd, ok := h.At(0); cmd != "a" || !ok {
		t.Errorf("got %q %v", cmd, ok)
	}
	for _, p := range []int{-1, 1} {
		if _, ok := h.At(p); ok {
			t.Errorf("At(%d) found an entry", p)
		}
	}
}
