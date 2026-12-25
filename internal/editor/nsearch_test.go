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
		{"[[:alpha:]]", "x", true},
		{"[[:alpha:]]", "1", false},
		{"[[:alnum:]]", "1", true},
		{"[[:upper:]]", "A", true},
		{"[[:upper:]]", "a", false},
		{"[[:lower:]]", "a", true},
		{"[[:space:]]", "\n", true},
		{"[[:blank:]]", "\t", true},
		{"[[:blank:]]", "\n", false},
		{"[[:punct:]]", "-", true},
		{"[[:punct:]]", "a", false},
		{"[[:xdigit:]]", "F", true},
		{"[[:xdigit:]]", "g", false},
		{"[[:cntrl:]]", "\x7f", true},
		{"[[:print:]]", " ", true},
		{"[[:graph:]]", " ", false},
		{"[[:nope:]]", "a", false},
		{`[a\]]`, "]", true},  // escaped ]
		{`[a-\z]`, "m", true}, // escaped range end
		{"[a-]", "-", true},   // - at the end is literal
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
		{false, "<M-p>^ls<enter>", "ls -la", 0},               // emacs: ^ anchors
		{false, "<M-p>^s<enter>", "cur", 3},                   // anchored: no match
		{false, "<M-p>x<C-u>two<enter>", "echo two", 0},       // C-u clears
		{false, "<M-p><C-v>ab<enter>", "cur", 3},              // C-v inserts the next key as is
		{false, "<M-p><tab><esc><enter>", "cur", 3},           // tab and esc are literal
		{false, "<M-p><enter>", "cur", 3},                     // no previous search
		{false, "<M-p>echo<enter><M-n>", "echo one", 0},       // again, older
		{false, "<M-p>echo<enter><M-n><M-N>", "echo two", 0},  // again, newer
		{false, "<M-p>  <C-w>status<enter>", "git status", 0}, // C-w over blanks
	}
	for _, tt := range tests {
		sh := Shell{Vi: tt.vi}
		if !tt.vi {
			sh.Bindings = map[string]string{"M-p": "non-incremental-reverse-search-history",
				"M-n": "non-incremental-reverse-search-history-again", "M-N": "non-incremental-forward-search-history-again"}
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
