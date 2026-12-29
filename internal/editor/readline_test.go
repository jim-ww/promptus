// SPDX-License-Identifier: GPL-3.0-only

package editor

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/jim-ww/promptus/internal/history"
)

// rlEditor is an editor in emacs mode with readline's default bindings for
// the keys used here, and a history (oldest first).
func rlEditor(t *testing.T, line string, hist ...string) *Editor {
	h := history.New(filepath.Join(t.TempDir(), "history"))
	for _, c := range hist {
		h.Add(history.Entry{Cmd: c})
	}
	e := &Editor{hist: h, buf: []rune(line), pos: len([]rune(line)), mark: -1, histIdx: -1}
	e.origLine, e.origPos = []rune(line), len([]rune(line))
	e.sh.Bindings = map[string]string{
		"M-.": "yank-last-arg", "M-_": "yank-last-arg", "M-C-y": "yank-nth-arg", "M-t": "transpose-words",
		"M-y": "yank-pop", "C-y": "yank", "C-w": "unix-word-rubout", "C-k": "kill-line", "C-a": "beginning-of-line",
		"C-]": "character-search", "M-C-]": "character-search-backward", "M-\\": "delete-horizontal-space",
		"M-#": "insert-comment", "C-v": "quoted-insert", "M-r": "revert-line", "C-@": "set-mark",
		"C-x C-x": "exchange-point-and-mark", "C-x (": "start-kbd-macro", "C-x )": "end-kbd-macro",
		"C-x e": "call-last-kbd-macro", "M-<": "beginning-of-history", "M->": "end-of-history",
		"C-f": "forward-char", "C-b": "backward-char", "M-b": "backward-word", "C-d": "delete-char",
		"M-C-f": "shell-forward-word", "M-C-b": "shell-backward-word", "C-o": "operate-and-get-next",
		"up": "previous-history", "M-B": "do-lowercase-version", "A": "do-lowercase-version",
		"M-X": "do-lowercase-version",
		"M-u": "upcase-word", "M-l": "downcase-word", "M-c": "capitalize-word",
		"C-x C-k": "kill-region", "C-x C-c": "copy-region-as-kill",
	}
	for _, d := range "0123456789-" {
		e.sh.Bindings["M-"+string(d)] = "digit-argument"
	}
	e.prefixes = map[string]bool{}
	for seq := range e.sh.Bindings {
		e.addPrefixes(seq)
	}
	return e
}

func TestYankLastArgInMacro(t *testing.T) {
	e := rlEditor(t, "x ", "cat first", "cat second")
	for _, k := range keys("<C-x>(<M-.><C-a><M-.><C-x>)<C-x>e") {
		e.handle(k)
	}
	if got := string(e.buf); got != "secondsecondsecondx second" {
		t.Errorf("got %q", got)
	}
}

func TestReadlineFunctions(t *testing.T) {
	tests := []struct {
		name, line string
		hist       []string
		keys       string
		want       string
		pos        int // -1: don't check
	}{
		{"yank-last-arg", "echo ", []string{"ls -la /tmp", "cat a b"}, "<M-.>", "echo b", 6},
		{"yank-last-arg cycles", "echo ", []string{"ls -la /tmp", "cat a b"}, "<M-.><M-.>", "echo /tmp", 9},
		{"yank-last-arg nth", "echo ", []string{"cat a b"}, "<M-1><M-.>", "echo a", -1},
		{"yank-last-arg operators", "x ", []string{"ls >out"}, "<M-.>", "x out", -1},
		{"yank-nth-arg", "echo ", []string{"cat first second"}, "<M-C-y>", "echo first", -1},
		{"yank-nth-arg quoted", "echo ", []string{`grep "a b" f`}, "<M-C-y>", `echo "a b"`, -1},
		{"transpose-words", "one two", nil, "<M-b><M-t>", "two one", 7},
		{"transpose-words at end", "a one two", nil, "<M-t>", "a two one", -1},
		{"kills accumulate", "aa bb cc", nil, "<C-w><C-w><C-y>", "aa bb cc", -1},
		{"yank-pop", "one two", nil, "<C-w><C-a><C-k>x<C-y><M-y>", "xtwo", -1},
		{"digit-argument", "abcdef", nil, "<M-3><C-b>", "abcdef", 3},
		{"digit-argument digits", "", nil, "<M-1>2x", "xxxxxxxxxxxx", -1},
		{"negative argument", "abcdef", nil, "<C-a><M--><C-b>", "abcdef", 1},
		{"character-search", "a.b.c", nil, "<C-a><C-]>.", "a.b.c", 1},
		{"character-search count", "a.b.c", nil, "<C-a><M-2><C-]>.", "a.b.c", 3},
		{"character-search-backward", "a.b.c", nil, "<M-C-]>.", "a.b.c", 3},
		{"delete-horizontal-space", "a    b", nil, "<C-b><C-b><M-\\>", "ab", 1},
		{"quoted-insert", "", nil, "<C-v><tab>", "\t", -1},
		{"quoted-insert enter", "", nil, "<C-v><enter>", "\r", -1},
		{"quoted-insert esc", "", nil, "<C-v><esc>", "\x1b", -1},
		{"quoted-insert control", "", nil, "<C-v><C-a>", "\x01", -1},
		{"do-lowercase-version", "one two", nil, "<M-B>", "one two", 4},
		{"do-lowercase-version rune", "", nil, "A", "a", -1},
		{"do-lowercase-version unbound", "x", nil, "<M-X>", "x", -1},
		{"revert-line", "orig", nil, "<C-w>new<M-r>", "orig", -1},
		{"mark", "abc", nil, "<C-a><C-@><C-f><C-f><C-x><C-x>", "abc", 0},
		{"kbd macro", "", nil, "<C-x>(ab<C-x>)<C-x>e", "abab", -1},
		{"beginning and end of history", "now", []string{"first", "second"}, "<M-<>", "first", -1},
		{"shell words", `a "b c" d`, nil, "<M-C-b><M-C-b>", `a "b c" d`, 2},
		{"yank-last-arg newer", "", []string{"a 1", "b 2", "c 3"}, "<M-.><M-.><M-.><M--><M-.>", "2", -1},
		{"delete-char", "abc", nil, "<C-a><C-d>", "bc", 0},
		{"upcase-word", "one two", nil, "<C-a><M-u>", "ONE two", 3},
		{"downcase-word", "ONE TWO", nil, "<C-a><M-f><M-l>", "ONE two", 7},
		{"capitalize-word", "one tWO", nil, "<C-a><M-c><M-c>", "One Two", 7},
		{"kill-region", "abcd", nil, "<C-a><C-f><C-@><C-f><C-f><C-x><C-k>", "ad", 1},
		{"copy-region-as-kill", "ab", nil, "<C-a><C-@><C-f><C-x><C-c><C-e><C-y>", "aba", -1},
	}
	for _, tt := range tests {
		e := rlEditor(t, tt.line, tt.hist...)
		for _, k := range keys(tt.keys) {
			e.handle(k)
		}
		if string(e.buf) != tt.want || tt.pos >= 0 && e.pos != tt.pos {
			t.Errorf("%s: %q + %s: got %q pos %d, want %q pos %d", tt.name, tt.line, tt.keys, string(e.buf), e.pos, tt.want, tt.pos)
		}
	}
}

func TestEndOfHistory(t *testing.T) {
	e := rlEditor(t, "now", "first", "second")
	e.sh.Bindings["M->"] = "end-of-history"
	e.handle(Key{Name: "M-<"})
	e.handle(Key{Name: "M->"})
	if string(e.buf) != "now" {
		t.Errorf("got %q", string(e.buf))
	}
}

func TestInsertCommentAccepts(t *testing.T) {
	e := rlEditor(t, "rm -rf x")
	if r := e.handle(Key{Name: "M-#"}); r != resAccept || string(e.buf) != "#rm -rf x" {
		t.Errorf("got %v %q", r, string(e.buf))
	}
}

func TestOperateAndGetNext(t *testing.T) {
	e := rlEditor(t, "", "one", "two", "three")
	e.handle(Key{Name: "up"})
	e.handle(Key{Name: "up"}) // two
	if r := e.handle(Key{Name: "C-o"}); r != resAccept || string(e.buf) != "two" || e.Next != "three" {
		t.Errorf("got %v %q next %q", r, string(e.buf), e.Next)
	}
}

func TestHistWords(t *testing.T) {
	got := histWords(`ls -la "a b" | grep x>out 2>&1; echo $(a b)`)
	want := []string{"ls", "-la", `"a b"`, "|", "grep", "x", ">", "out", "2", ">&", "1", ";", "echo", "$", "(", "a", "b", ")"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

// TestBoundFunctions binds fn to C-x x, runs it with the cursor at pos (-1:
// the end of the line), then types keys.
func TestBoundFunctions(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"fa", "fb", "ga1", "ga2"} {
		if err := os.WriteFile(filepath.Join(dir, f), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	os.Mkdir(filepath.Join(dir, "fdir"), 0o700)
	t.Setenv("HOME", "/home/u")
	tests := []struct {
		fn, line string
		pos      int
		keys     string
		want     string
		wpos     int  // -1: don't check
		menu     bool // the menu is open
	}{
		{"insert-completions", "cat fa", -1, "", "cat fa ", -1, false},
		{"insert-completions", "cat f", -1, "", "cat fa fb fdir ", -1, false},
		{"glob-expand-word", "cat f*", -1, "", "cat fa fb fdir ", -1, false},
		{"complete-into-braces", "cat fa", -1, "", "cat fa ", -1, false},
		{"complete-into-braces", "cat fd", -1, "", "cat fdir/", -1, false},
		{"complete-into-braces", "cat g", -1, "", "cat ga{1,2}", -1, false},
		{"complete-into-braces", "cat x", -1, "", "cat x", -1, false},
		{"glob-expand-word", "cat f[ab]", -1, "", "cat fa fb ", -1, false},
		{"glob-complete-word", "cat fd", -1, "", "cat fdir/", -1, false},
		{"glob-list-expansions", "cat f*", -1, "", "cat f*", -1, true},
		{"dynamic-complete-history", "x hel", -1, "", "x hello ", -1, false},
		{"possible-completions", "cat f", -1, "", "cat f", -1, true},
		{"possible-completions", "cat x", -1, "", "cat x", -1, false},
		{"menu-complete", "cat f", -1, "", "cat f", -1, true}, // as Tab
		{"menu-complete-backward", "cat f", -1, "", "cat fdir/", -1, true},
		{"complete-filename", "ls f", -1, "", "ls f", -1, true},
		{"possible-filename-completions", "ls fa", -1, "", "ls fa", -1, true},
		{"complete-command", "x cm", -1, "", "x cmd", -1, true},
		{"complete-variable", "echo $V", -1, "", "echo $VAR", -1, true},
		{"complete-username", "~r", -1, "", "~root/", -1, false},
		{"complete-hostname", "ssh a@lo", -1, "", "ssh a@localhost ", -1, false},
		{"copy-backward-word", "one two", -1, "<C-y>", "one twotwo", -1, false},
		{"copy-forward-word", "one two", 0, "<C-e><C-y>", "one twoone", -1, false},
		{"tab-insert", "a", -1, "", "a\t", -1, false},
		{"shell-transpose-words", `a "b c"`, -1, "", `"b c" a`, -1, false},
		{"shell-forward-word", `"a b" c`, 0, "", `"a b" c`, 5, false},
		{"shell-kill-word", `"a b" c`, 0, "", " c", 0, false},
		{"shell-backward-kill-word", `a "b c"`, -1, "", "a ", 2, false},
		{"overwrite-mode", "abc", 0, "x", "xbc", 1, false},
		{"tilde-expand", "ls ~/x", -1, "", "ls /home/u/x", -1, false},
		{"tilde-expand", "ls x", -1, "", "ls x", -1, false},
		{"backward-kill-line", "abc", 1, "", "bc", 0, false},
		{"kill-word", "one two", 0, "", " two", 0, false},
		{"transpose-chars", "ab", -1, "", "ba", 2, false},
		{"transpose-chars", "abc", 1, "", "bac", 2, false},
		{"history-search-backward", "he", -1, "", "hello", -1, false},
		{"history-substring-search-backward", "ll", -1, "", "hello", -1, false},
		{"universal-argument", "", -1, "x", "xxxx", -1, false},
		{"universal-argument", "", -1, "<C-x>xx", "xxxxxxxxxxxxxxxx", -1, false},
		{"non-incremental-forward-search-history", "", -1, "x<enter>", "", -1, false},
		{"non-incremental-reverse-search-history-again", "", -1, "", "", -1, false},
	}
	for _, tt := range tests {
		e := rlEditor(t, tt.line, "hello")
		if tt.pos >= 0 {
			e.pos = tt.pos
		}
		e.nsPos = -1
		e.sh.Cwd = dir
		e.sh.Commands = func() []string { return []string{"cmd", "cmd2"} }
		e.sh.Vars = func() []string { return []string{"VAR", "VAR2"} }
		e.sh.Compgen = func(action, word string) []string {
			switch action {
			case "-G":
				m, _ := filepath.Glob(filepath.Join(dir, word))
				for i := range m {
					m[i] = filepath.Base(m[i])
				}
				return m
			case "-u":
				return []string{"root"}
			case "-A hostname":
				return []string{"localhost"}
			}
			return nil
		}
		e.sh.Bindings["C-x x"] = tt.fn
		e.sh.Bindings["C-e"] = "end-of-line"
		e.addPrefixes("C-x x")
		for _, k := range keys("<C-x>x" + tt.keys) {
			e.handle(k)
		}
		if got := string(e.buf); got != tt.want || tt.wpos >= 0 && e.pos != tt.wpos || (e.menu != nil) != tt.menu {
			t.Errorf("%s: %q + %s: got %q pos %d menu %v, want %q pos %d menu %v", tt.fn, tt.line, tt.keys, got, e.pos, e.menu != nil, tt.want, tt.wpos, tt.menu)
		}
	}
}
