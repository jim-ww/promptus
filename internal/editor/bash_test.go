// SPDX-License-Identifier: GPL-3.0-only

package editor

import (
	"math/rand/v2"
	"path/filepath"
	"testing"

	"github.com/jim-ww/promptus/internal/history"
	"github.com/jim-ww/promptus/internal/tty/ttytest"
)

// Commands for TestAgainstReadline, each complete on its own. Left out, as
// they differ: shell word functions starting inside quotes, negative
// arguments, counts of transpose-words and kills typed ahead right after
// text (readline joins them with the kill before), and in vi mode yy, yb, I, b over a
// single punctuation character, d% without a bracket and counts of ~
// and ;.
var (
	emacsInput = []string{"a", "Z", "1", "_", " ", ".", "-", "/", "(", "\"", "é", "中", ";", "\\",
		"\x01", "\x05", "\x02", "\x06", "\x1bb", "\x1bf", "\x04", "\x7f", "\x0b", "\x15", "\x17", "\x1bd", "\x1b\x7f", "\x14", "\x1bt",
		"\x1b\\", "\x1d.", "\x1b\x1da", "\x16x", "\x1b2\x02", "\x1b3\x06", "\x1b2\x1bb", "\x1b2\x1bf", "\x1b3\x7f", "\x1b2\x04", "\x1b3a",
		"Q\x02\x06\x17\x19", "Q\x02\x0b\x19", "Q\x02\x06\x15\x19",
		"\x1b[C", "\x1b[D", "\x1b[1;5C", "\x1b[1;5D", "\x1b[3~", "\x1b[H", "\x1b[F"}
	viInput = []string{"h", "l", "w", "b", "e", "W", "B", "E", "0", "^", "$", "x", "X", "D", "rz", "~", "x3p", "iZ\x1b0dwP",
		"dw", "db", "de", "dW", "dB", "dE", "d$", "d0", "dd", "yw", "ye", "y$", "dh", "dl", "fa", "Fa", "ta", "Ta", "f ", "t ",
		"dfa", "dta", "dFa", "dTa", "fa;", "fa,", "Fa;", "2w", "3l", "2b", "2x", "d2w", "2dw", "3h", "2e", "3rz", "y2w", "3|",
		"iQ\x1b", "aQ\x1b", "AQ\x1b", "cwQ\x1b", "cbQ\x1b", "ceQ\x1b", "ccQ\x1b", "CQ\x1b", "sQ\x1b", "SQ\x1b", "RQR\x1b",
		"%", "d^", "ma2l`a", "x.", "iQ\x1b.", "rz."}
)

// TestAgainstReadline types random commands into the editor and into plain
// bash and compares the line and point.
func TestAgainstReadline(t *testing.T) {
	for _, vi := range []bool{false, true} {
		name, input, setup := "emacs", emacsInput, "set -o emacs\n"
		if vi {
			name, input, setup = "vi", viInput, "set -o vi\n"
		}
		t.Run(name, func(t *testing.T) {
			againstReadline(t, vi, input, setup)
		})
	}
}

func againstReadline(t *testing.T, vi bool, input []string, setup string) {
	sh := ttytest.StartBash(t, setup+`IGNOREEOF=100000
km=emacs; [[ -o vi ]] && km=vi-insert
{ bind -m $km -p; bind -m $km -s; } >insert; bind -m vi-command -p >command; bind -v >vars
printf '%s\0' "$(<insert)" "$(<command)" "$(<vars)" >&3`)
	rc := FromBash(sh.Reports[0], sh.Reports[2], vi)
	viBindings := ParseKeymap(sh.Reports[1])
	h := history.New(filepath.Join(t.TempDir(), "history"))
	lines := []string{"foo bar", "a.b c-d  (e f) \"g h\" é中 x", "one two three four", "ls -la /tmp/foo; echo 'a b' c", "a", "  lead x_y z1"}
	rng := rand.New(rand.NewPCG(1, 1))
	for range 1500 {
		line := []rune(lines[rng.IntN(len(lines))])
		pos := rng.IntN(len(line) + 1)
		var in string
		for range 1 + rng.IntN(4) {
			in += input[rng.IntN(len(input))]
		}

		if vi {
			sh.Type("\x1bddi")
		}
		sh.Set(string(line), pos)
		if vi {
			sh.Type("\x1b")
		}
		sh.Type(in)
		want, wantPos := sh.Line(t)

		e := &Editor{hist: h, lineState: lineState{buf: append([]rune{}, line...), pos: pos, mark: -1, histIdx: -1, nsPos: -1, prefixes: map[string]bool{}}}
		e.sh = Shell{Vi: vi, Bindings: rc.Bindings, ViBindings: viBindings, Cwd: "/nonexistent"}
		for _, m := range []map[string]string{defaultKeymap, rc.Bindings} {
			for seq := range m {
				e.addPrefixes(seq)
			}
		}
		if vi {
			e.handle(Key{Name: "esc"})
		}
		for src := (&bytesSource{b: []byte(in)}); len(src.b) > 0; {
			k := Key{Name: "esc"}
			if vi && src.b[0] == 0x1b { // on its own, not Alt+key
				src.b = src.b[1:]
			} else {
				k, _ = decodeKey(src)
			}
			if e.handle(eraseKey(k)) == resEOF { // bash prompts again
				e.arg = numArg{}
			}
		}
		if got := string(e.buf); got != want || e.pos != wantPos {
			t.Errorf("%q at %d, %q: got %q at %d, want %q at %d", string(line), pos, in, got, e.pos, want, wantPos)
		}
	}
}
