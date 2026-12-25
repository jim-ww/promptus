// SPDX-License-Identifier: GPL-3.0-only

package editor

import (
	"path/filepath"
	"testing"

	"github.com/jim-ww/promptus/internal/history"
)

func TestFnmatch(t *testing.T) {
	for _, tt := range []struct {
		pat, s string
		want   bool
	}{
		{"*echo*", "x echo y", true},
		{"*e*o t*", "echo two", true},
		{"a?c", "abc", true},
		{"a?c", "ac", false},
		{"*[0-9]", "v12", true},
		{"[!a]*", "abc", false},
		{"[^a]*", "bcd", true},
		{"*[[:digit:]]x", "a1x", true},
		{"*/b", "a/b", true}, // no FNM_PATHNAME
		{`\*`, "*", true},
		{`\*`, "a", false},
		{"[]]", "]", true},
		{"[a", "[a", true}, // unclosed: literal
		{"*", "", true},
		{"a*b*c", "aXbYbZc", true},
		{"a*b*c", "aXbYbZ", false},
	} {
		if got := fnmatch(tt.pat, tt.s); got != tt.want {
			t.Errorf("fnmatch(%q, %q) = %v", tt.pat, tt.s, got)
		}
	}
}

func TestNonIncrementalSearch(t *testing.T) {
	h := history.New(filepath.Join(t.TempDir(), "h"))
	for _, c := range []string{"echo one", "ls -la", "echo two", "git status"} {
		h.Add(history.Entry{Cmd: c})
	}
	tests := []struct {
		vi    bool
		input string
		want  string
		wpos  int
	}{
		{true, "<esc>/echo<enter>", "echo two", 0},
		{true, "<esc>/echo<enter>n", "echo one", 0},
		{true, "<esc>/echo<enter>nN", "echo two", 0},
		{true, "<esc>/echo<enter>/<enter>", "echo one", 0}, // empty: the last string again
		{true, "<esc>/e*o t<enter>", "echo two", 0},        // a glob pattern
		{true, "<esc>/^ls<enter>", "ls -la", 0},
		{true, "<esc>/^s<enter>", "cur", 2},                                       // anchored: no match
		{true, "<esc>/nomatch<enter>", "cur", 2},                                  // the line is kept
		{true, "<esc>/ech<backspace><backspace><backspace><backspace>", "cur", 2}, // aborted
		{true, "<esc>/x<C-g>", "cur", 2},
		{true, "<esc>?echo<enter>", "cur", 2}, // nothing newer
		{true, "<esc>/echo<enter>/^l<enter>?echo<enter>", "echo two", 0},
		{true, "<esc>/zzz<C-w>two<enter>", "echo two", 0},
		{false, "<M-p>e*o<enter>", "cur", 3}, // emacs: a substring, not a pattern
		{false, "<M-p>status<enter>", "git status", 0},
	}
	for _, tt := range tests {
		sh := Shell{Vi: tt.vi}
		if !tt.vi {
			sh.Bindings = map[string]string{"M-p": "non-incremental-reverse-search-history"}
		}
		e := &Editor{sh: sh, hist: h, buf: []rune("cur"), pos: 3, nsPos: -1}
		for _, k := range keys(tt.input) {
			e.handle(k)
		}
		if string(e.buf) != tt.want || e.pos != tt.wpos {
			t.Errorf("%q: got %q pos %d, want %q pos %d", tt.input, string(e.buf), e.pos, tt.want, tt.wpos)
		}
	}
}
