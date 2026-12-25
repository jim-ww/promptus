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
		"up":  "previous-history",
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

func TestCompletionFunctions(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"fa", "fb"} {
		if err := os.WriteFile(filepath.Join(dir, f), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	tests := []struct {
		fn, line string
		want     string
	}{
		{"insert-completions", "cat f", "cat fa fb "},
		{"complete-into-braces", "cat f", "cat f{a,b}"},
		{"glob-expand-word", "cat f*", "cat fa fb "},
		{"dynamic-complete-history", "x hel", "x hello "},
	}
	for _, tt := range tests {
		e := rlEditor(t, tt.line, "echo hello")
		e.sh.Cwd = dir
		e.sh.Compgen = func(action, word string) []string {
			if action != "-G" {
				return nil
			}
			m, _ := filepath.Glob(filepath.Join(dir, word))
			for i := range m {
				m[i] = filepath.Base(m[i])
			}
			return m
		}
		e.sh.Bindings["C-x x"] = tt.fn
		e.addPrefixes("C-x x")
		for _, k := range keys("<C-x>x") {
			e.handle(k)
		}
		if got := string(e.buf); got != tt.want {
			t.Errorf("%s: %q: got %q, want %q", tt.fn, tt.line, got, tt.want)
		}
	}
}
