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

func TestDuplicatesKeepNewest(t *testing.T) {
	h := New("")
	for _, c := range []string{"ls -l", "pwd", "ls -l"} {
		h.add(Entry{Cmd: c, Status: 0})
	}
	if got := h.Search(""); len(got) != 2 || got[0] != "ls -l" || got[1] != "pwd" {
		t.Errorf("got %q", got)
	}
}

func TestSuggest(t *testing.T) {
	dir := t.TempDir()
	os.Mkdir(filepath.Join(dir, "sub"), 0o755)
	h := New("")
	for _, e := range []Entry{
		{Cmd: "ls -la", Cwd: dir, Status: 0},
		{Cmd: "ls -l", Cwd: "/elsewhere", Status: 0},
		{Cmd: "lss", Cwd: dir, Status: 127},
		{Cmd: "cat sub/gone.txt", Cwd: dir, Status: 0},
		{Cmd: "cd sub/", Cwd: dir, Status: 0},
	} {
		h.add(e)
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
		h := New("")
		for i := range filler {
			h.add(Entry{Cmd: fmt.Sprintf("cmd %d", i), Cwd: "/r", Status: 1})
		}
		for _, tt := range []struct {
			status int
			want   string
		}{
			{-1, "cmd x"}, // unknown
			{1, ""},
			{2, ""},
			{127, ""},
			{128, ""},      // git's fatal errors
			{130, "cmd x"}, // Ctrl-C
			{143, "cmd x"},
			{255, ""},
			{0, "cmd x"}, // succeeded since
			{1, "cmd x"}, // failed, but worked before
			{1, "cmd x"},
		} {
			h.add(Entry{Cmd: "cmd x", Cwd: "/r", Status: tt.status})
			if got, _ := h.Suggest("cmd", "/r"); got != tt.want {
				t.Errorf("filler %d, status %d: got %q, want %q", filler, tt.status, got, tt.want)
			}
		}
	}
}

func TestSuggestFailedModes(t *testing.T) {
	for _, filler := range []int{0, 1000} { // ranked candidates, then the scan
		h := New("")
		for i := range filler {
			h.add(Entry{Cmd: fmt.Sprintf("typo %d", i), Cwd: "/r", Status: 1})
			h.add(Entry{Cmd: fmt.Sprintf("push %d", i), Cwd: "/r", Status: 1})
		}
		h.add(Entry{Cmd: "typo x", Cwd: "/r", Status: 127})
		h.add(Entry{Cmd: "push x", Cwd: "/r", Status: 0})
		h.add(Entry{Cmd: "push x", Cwd: "/r", Status: 1})
		for _, tt := range []struct{ mode, typo, push string }{
			{"", "", "push x"},
			{"0", "", ""},
			{"1", "typo x", "push x"},
			{"worked", "", "push x"},
		} {
			h.SetSuggestFailed(tt.mode)
			// push last: its cached result must not outlive the mode
			typo, _ := h.Suggest("typo", "/r")
			push, _ := h.Suggest("push", "/r")
			if typo != tt.typo || push != tt.push {
				t.Errorf("filler %d, mode %q: got %q, %q", filler, tt.mode, typo, push)
			}
		}
	}
}

func TestSuggestAfterPrevious(t *testing.T) {
	for _, filler := range []int{0, 1000} { // ranked candidates, then the scan
		h := New("")
		add := func(cmd, cwd string) { h.add(Entry{Cmd: cmd, Cwd: cwd, Status: 0}) }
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
	h := New("")
	h.add(Entry{Cmd: "cmd here", Cwd: dir})
	h.add(Entry{Cmd: "make", Cwd: "/else"})
	h.add(Entry{Cmd: "cmd after make", Cwd: "/else"})
	for i := range 600 {
		h.add(Entry{Cmd: fmt.Sprintf("cmd %d", i), Cwd: "/else"})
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
	h.add(Entry{Cmd: "cmd after make", Cwd: dir})
	h.Add(Entry{Cmd: "make", Cwd: dir})
	if got, _ := h.Suggest("cmd", dir); got != "cmd after make" {
		t.Errorf("after the previous command, in cwd: got %q", got)
	}
}

func TestAt(t *testing.T) {
	h := New("")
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
