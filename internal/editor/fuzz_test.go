// SPDX-License-Identifier: GPL-3.0-only

package editor

import (
	"os"
	"strings"
	"testing"
)

func FuzzDecodeKey(f *testing.F) {
	for _, s := range []string{"a", "\x1b[A", "\x1b[1;5C", "\x1b[200~x\x1b[201~", "\x1bOP", "\x1b\x7f", "é中", "\x1b[27;5;13~", "\x1b[<0;1;2M", "\xff\xfe"} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		src := &bytesSource{b: b}
		for n := 0; len(src.b) > 0; n++ {
			before := len(src.b)
			k, err := decodeKey(src)
			if err != nil {
				return
			}
			if len(src.b) >= before {
				t.Fatalf("decodeKey consumed nothing of %q", b)
			}
			_ = eraseKey(k).String()
		}
	})
}

func FuzzKeySeq(f *testing.F) {
	for _, s := range []string{`\C-x\C-e`, `\e[A`, `\M-\C-h`, `\C-?`, `\077\x7f`, `\\\"`, `\C-`, `\x`, `\0`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		SeqName(s)
		KeyFromSeq(s)
		Untranslate(s)
	})
}

func FuzzKeymap(f *testing.F) {
	os.Setenv("INPUTRC", "/nonexistent")
	f.Add("\"\\C-t\": transpose-chars\n\"\\ex\": \"macro \\\"q\\\"\"\n# comment\n", "set completion-ignore-case on\n")
	f.Add("\"\\C-x\\C-_e\": \"\\C-x\\C-_q\"\n\"", "set")
	f.Fuzz(func(t *testing.T, keymap, vars string) {
		FromBash(keymap, vars, false)
		FromBash(keymap, vars, true)
		ParseKeymap(keymap)
	})
}

func FuzzInputrc(f *testing.F) {
	f.Add("$if mode=emacs\n\"\\C-t\": beginning-of-line\n$else\nset editing-mode vi\n$endif\n")
	f.Add("$if promptus\nTab: menu-complete\nControl-Meta-x: \"y\"\n$endif\n$if term=xterm\n$if Bash\nset keymap vi-insert\n$endif\n")
	f.Fuzz(func(t *testing.T, data string) {
		if strings.Contains(data, "$include") {
			return // would read arbitrary files
		}
		for _, vi := range []bool{false, true} {
			for _, own := range []bool{false, true} {
				rc := Inputrc{Bindings: map[string]string{}}
				rc.parse(data, t.TempDir(), vi, 0, own)
			}
		}
	})
}
