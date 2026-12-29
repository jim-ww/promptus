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
		{"b", 1, "<esc>0iX<M-.>", "XXb", 0},                       // Esc typed fast ends the change
		{"a b cdef", 8, "<esc>0d2wrz.", "zdef", 0},                // the count of d2w is not that of r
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
		{"abc", 3, "<esc>X", "ac", 1},                 // rubout
		{"abc", 3, "<esc>0sx<esc>", "xbc", 0},         // subst
		{"abc", 3, "<esc>Sx<esc>", "x", 0},            // subst the line
		{"AB", 2, "<esc>0~", "aB", 1},                 // change case to lower
		{"ab", 2, "<esc>p", "ab", 1},                  // nothing to put
		{"a bc", 4, "<esc><C-w>", "a c", 2},           // unix-word-rubout
		{"abc", 3, "<esc>dx", "abc", 2},               // operator without a motion
		{"abc", 3, "<esc>d<esc>x", "ab", 1},           // Esc cancels the operator
		{"ab", 2, "<esc>.", "ab", 1},                  // nothing to redo
		{"a b c d", 7, "<esc>0dw2.", "d", 0},          // redo a counted change
		{"one two", 7, "<esc>0dfz", "one two", 0},     // failed motion
		{"a.b", 3, "<esc>0dfz;x", ".b", 0},            // ; without a search
		{"one two", 7, "<esc>0cwX<esc>.", "X two", 0}, // cw on a one-letter word
		{"a  b", 4, "<esc>0lcwX<esc>", "aX b", 1},     // cw on blanks changes one
		{"ab cd", 5, "<esc>0lcwX<esc>", "aX cd", 1},   // from inside a word
		{"one two", 7, "<esc>0wcwX<esc>", "one X", 4}, // at the end of the line
		{"a b c", 5, "<esc>0c2wX<esc>", "X c", 0},     // with a count
		{"a.b c", 5, "<esc>0cWX<esc>", "X c", 0},
		{"a.b.c", 5, "<esc>F.", "a.b.c", 3},  // find backward
		{"a.b.c", 5, "<esc>T.", "a.b.c", 4},  // till backward
		{"a.b.c", 5, "<esc>2F.", "a.b.c", 1}, // with a count
		{"a.b.c", 5, "<esc>02f.", "a.b.c", 3},
		{"a.b.c", 5, "<esc>02t.", "a.b.c", 2},
		{"abcd", 4, "<esc>03rx", "xxxd", 2},    // on the last character changed
		{"abcd", 4, "<esc>2ma0x", "bcd", 0},    // a count before m is dropped
		{"a.b.c", 5, "<esc>02f.;", "a.b.c", 3}, // ; repeats with no count
		{"a.b.c", 5, "<esc>Fz", "a.b.c", 4},    // not found
		{"a.b.c", 5, "<esc>0fz", "a.b.c", 0},
		{"a.b.c", 5, "<esc>0t.", "a.b.c", 0},    // till: just before
		{"a.b.c", 5, "<esc>F.,", "a.b.c", 3},    // , finds forward: none
		{"a.b.c", 5, "<esc>0f.f.,", "a.b.c", 1}, // , goes back
		{"a.b.c", 5, "<esc>dF.", "a.bc", 3},     // d find backward, exclusive
		{"  ab", 4, "<esc>^", "  ab", 2},        // first non-blank
		{"abc", 3, "<esc>0%", "abc", 0},         // no bracket
		{"(ab", 3, "<esc>0%", "(ab", 0},         // unmatched
		{"(a)", 3, "<esc>%", "(a)", 0},          // from a closing one
		{"abc", 3, "<esc>`z", "abc", 2},         // unset mark
		{"abc", 3, "<esc>0iX<esc>", "Xabc", 0},  // insert
		{"ab", 2, "<esc>0ee", "ab", 1},          // e at the end
		{"ab", 2, "<esc>0ww", "ab", 1},          // w at the end
		{"  ab", 4, "<esc>bb", "  ab", 0},       // b to the start
		{"ab", 2, "<esc>h<C-k>", "", 0},         // a regular function: kill-line
		{"abc", 3, "<esc>0r<C-x>", "abc", 0},    // r and a key without a character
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

func TestViHistory(t *testing.T) {
	tests := []struct {
		name, line string
		keys       string
		want       string
		pos        int
	}{
		{"k", "", "<esc>k", "cat a b", 0},
		{"2k", "", "<esc>2k", "echo first", 0},
		{"kkj", "", "<esc>kkj", "cat a b", 0},
		{"G", "x", "<esc>G", "echo first", 0},
		{"count G", "x", "<esc>3G", "hist !3", 0},
		{"yank-arg", "echo", "<esc>_", "echo b", 6},
		{"yank-arg count", "echo", "<esc>2_", "echo a", 6},
		{"search", "", "<esc>/first<enter>", "echo first", 0},
		{"search again", "", "<esc>/c<enter>n", "echo first", 0},
		{"search again newer", "", "<esc>/c<enter>nN", "cat a b", 0},
	}
	for _, tt := range tests {
		e := rlEditor(t, tt.line, "echo first", "cat a b")
		e.sh.Vi, e.sh.Bindings, e.nsPos = true, nil, -1
		e.sh.HistExpand = func(s string) (string, bool) { return "hist " + s, true }
		for _, k := range keys(tt.keys) {
			e.handle(k)
		}
		if string(e.buf) != tt.want || e.pos != tt.pos {
			t.Errorf("%s: %q + %s: got %q pos %d, want %q pos %d", tt.name, tt.line, tt.keys, string(e.buf), e.pos, tt.want, tt.pos)
		}
	}
}
