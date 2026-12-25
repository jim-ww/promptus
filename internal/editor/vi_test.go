// SPDX-License-Identifier: GPL-3.0-only

package editor

import "testing"

// keys parses a test key string: printable runes, <esc>, <enter>, ...
func keys(s string) []Key {
	var ks []Key
	for i := 0; i < len(s); i++ {
		if s[i] == '<' {
			j := i + 1
			for s[j] != '>' {
				j++
			}
			ks = append(ks, Key{Name: s[i+1 : j]})
			i = j
			continue
		}
		ks = append(ks, Key{Rune: rune(s[i])})
	}
	return ks
}

func TestVi(t *testing.T) {
	tests := []struct {
		start string
		pos   int
		input string
		want  string
		wpos  int
	}{
		{"", 0, "echo hi<esc>", "echo hi", 6},
		{"echo hello world", 16, "<esc>0", "echo hello world", 0},
		{"echo hello world", 16, "<esc>0w", "echo hello world", 5},
		{"echo hello world", 16, "<esc>0dw", "hello world", 0},
		{"echo hello world", 16, "<esc>0cwprint<esc>", "print hello world", 4},
		{"echo hello world", 16, "<esc>0wD", "echo ", 4},
		{"echo hello world", 16, "<esc>0w2dw", "echo ", 4},
		{"echo hello world", 16, "<esc>0d2w", "world", 0},
		{"echo hello world", 16, "<esc>bdb", "echo world", 5},
		{"echo hello world", 16, "<esc>0x", "cho hello world", 0},
		{"echo hello world", 16, "<esc>0fldd", "", 0},
		{"echo hello world", 16, "<esc>0fl;x", "echo helo world", 8},
		{"echo hello world", 16, "<esc>0dtw", "world", 0},
		{"echo hello world", 16, "<esc>0ywP", "echo echo hello world", 4},
		{"echo hello world", 16, "<esc>0dwu", "echo hello world", 0},
		{"echo hello world", 16, "<esc>0rE", "Echo hello world", 0},
		{"echo hello world", 16, "<esc>0~~", "ECho hello world", 2},
		{"echo hello world", 16, "<esc>0eaX<esc>", "echoX hello world", 4},
		{"echo hello world", 16, "<esc>IX<esc>", "Xecho hello world", 0},
		{"echo hello world", 16, "<esc>0AX<esc>", "echo hello worldX", 16},
		{"a.b c", 5, "<esc>0dW", "c", 0},
		{"a.b c", 5, "<esc>0dw", ".b c", 0},
		{"one two", 7, "<esc>0cc", "", 0},
		{"echo hello world", 16, "<M-b>dw", "echo hello ", 10},    // Esc typed fast before b
		{"one two three", 13, "<esc>0dw.", "three", 0},            // redo
		{"a b c d e", 9, "<esc>0x..", " c d e", 0},                // redo x
		{"one two three", 13, "<esc>0cwX<esc>w.", "X X three", 2}, // redo a change with insertion
		{"aaaa bbbb", 9, "<esc>0x3.", " bbbb", 0},                 // redo with a new count
		{"f(a(b)c)", 8, "<esc>0%", "f(a(b)c)", 7},                 // match
		{"f(a(b)c)", 8, "<esc>0f(%", "f(a(b)c)", 7},
		{"f(a(b)c)", 8, "<esc>0d%", "", 0},
		{"f(a(b)c)", 8, "<esc>0ld%", "f", 0},
		{"abcdef", 6, "<esc>4|", "abcdef", 3},                   // column
		{"abcdef", 6, "<esc>0Rxy<esc>", "xycdef", 1},            // replace mode
		{"abcdef", 6, "<esc>0Rxy<backspace><esc>", "xbcdef", 0}, // backspace restores
		{"abc", 3, "<esc>0dwU", "abc", 2},                       // revert-line
		{"one two", 7, "<esc>0wYP", "one twotwo", 6},            // Y yanks to the end
		{"abcdef", 6, "<esc>0lmb$d`b", "af", 1},                 // marks
		{"echo hello world", 16, "<M-C-h>", "echo hello world", 14},
	}
	for _, tt := range tests {
		e := &Editor{sh: Shell{Vi: true}, buf: []rune(tt.start), pos: tt.pos}
		e.origLine, e.origPos = []rune(tt.start), tt.pos
		for _, k := range keys(tt.input) {
			e.handle(k)
		}
		if string(e.buf) != tt.want || e.pos != tt.wpos {
			t.Errorf("%q + %q: got %q pos %d, want %q pos %d", tt.start, tt.input, string(e.buf), e.pos, tt.want, tt.wpos)
		}
	}
}

func TestEmacsKillYankUndo(t *testing.T) {
	e := &Editor{buf: []rune("echo hello world"), pos: 16}
	for _, k := range keys("<C-w><C-a><C-y> <C-_><C-_><C-_>") {
		e.handle(k)
	}
	if got := string(e.buf); got != "echo hello world" {
		t.Errorf("got %q", got)
	}
}
