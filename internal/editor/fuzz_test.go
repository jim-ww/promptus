// SPDX-License-Identifier: GPL-3.0-only

package editor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jim-ww/promptus/internal/complete"
	"github.com/jim-ww/promptus/internal/history"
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

// FuzzEditor feeds terminal input to the editor: it must not panic or hang,
// and point must stay in the line. mode chooses emacs or vi and the width.
func FuzzEditor(f *testing.F) {
	for _, s := range []string{
		"echo hi\x1b[A\x1b[B\t\t\r", "\x12fo\x7f\x1b", "a b\x1bb\x1bt\x17\x19\x1by\x1f", "\x1b0dwP..u/ab\rnN",
		"ls \t\t\x1b[Z\x1b[D\x07", "\x1b9\x1b9x\x18(ab\x18)\x18e", "\x1b.\x1b.\x1b-\x1b.", "v\x1bRabc\x7f\x7f\x1b3G5|", "é中\x02\x14",
		"echo $(date) f",                                                // completion context after a )
		"ab\x1b66666666666666666b",                                      // a huge count
		"\x1b.\x18(\x1b.\x15\x1b.\x18)\x18e",                            // yank-last-arg in a macro
		"x\x1bT.T..\x7f.T..\x7f.",                                       // redo within a redo
		"\x18(\x18ea\x18e\x18e\x18e\x18e\x18e\x18e\x18e\x18e\x18)\x18e", // a macro that runs itself
	} {
		f.Add([]byte(s), byte(80))
		f.Add([]byte(s), byte(81))
	}
	dir := f.TempDir()
	for _, n := range []string{"foo", "fob ar", "é中", "log.1", "a.log"} {
		os.WriteFile(filepath.Join(dir, n), nil, 0o600)
	}
	os.Mkdir(filepath.Join(dir, "sub"), 0o700)
	h := history.New(filepath.Join(dir, "none"))
	for _, c := range []string{"ls foo", "echo 'a b' | cat", "multi\nline é", "git commit -m x"} {
		h.Add(history.Entry{Cmd: c, Cwd: dir})
	}
	bindings := map[string]string{
		"C-x C-a": "menu-complete-backward", "C-x C-b": "complete-into-braces", "C-x C-c": "glob-expand-word",
		"C-x C-d": "insert-completions", "C-x C-f": "possible-completions", "C-x C-h": "dynamic-complete-history",
		"C-x C-n": "non-incremental-reverse-search-history", "C-x C-o": "overwrite-mode",
		"C-x C-x": "exchange-point-and-mark", "C-x C-s": "set-mark", "C-x C-k": "kill-region",
		"C-]": "character-search", "M-t": "transpose-words", "M-.": "yank-last-arg", "M-y": "yank-pop",
		"M-C-y": "yank-nth-arg", "C-v": "quoted-insert", "C-x (": "start-kbd-macro", "C-x )": "end-kbd-macro",
		"C-x e": "call-last-kbd-macro", "M-<": "beginning-of-history", "M->": "end-of-history",
		"C-o": "operate-and-get-next", "M-~": "tilde-expand", "C-x C-t": "shell-transpose-words",
		"M-C-d": "shell-kill-word", "M-C-w": "shell-backward-kill-word", "M-\\": "delete-horizontal-space",
		"M-r": "revert-line", "C-x C-r": "history-expand-line", "M-9": "digit-argument", "M-1": "digit-argument",
		"M--": "digit-argument", "C-x C-v": "universal-argument",
	}
	f.Fuzz(func(t *testing.T, in []byte, mode byte) {
		if len(in) > 200 {
			return
		}
		sh := Shell{
			Vi: mode&1 == 1, Autosuggest: true, AutoCD: true, Cwd: dir, Bindings: bindings,
			IsCommand: func(s string) bool { return s == "ls" },
			Commands:  func() []string { return []string{"echo", "ls", "log"} },
			Vars:      func() []string { return []string{"HOME", "x"} },
			Compgen:   func(_, w string) []string { return []string{w + "x", w + "y z"} },
			Programmable: func(r complete.Request) complete.Result {
				return complete.Result{Found: len(r.Words)%2 == 0, Matches: []string{r.Text + "1", "zz"}, Opts: map[string]bool{"filenames": true}}
			},
			HistExpand: func(l string) (string, bool) { return l + "!", true },
		}
		e := &Editor{hist: h, cols: 1 + int(mode>>1)%60, rows: 5, sh: sh, theme: NewTheme(nil)}
		e.hl = &highlighter{isCommand: sh.IsCommand, cwd: dir, paths: map[string]bool{}, vars: sh.Vars}
		reset := func() {
			e.lineState = lineState{mark: -1, histIdx: -1, nsPos: -1, prefixes: map[string]bool{}, dirCache: map[string][]os.DirEntry{}}
			for _, m := range []map[string]string{defaultKeymap, bindings} {
				for seq := range m {
					e.addPrefixes(seq)
				}
			}
		}
		reset()
		for src := (&bytesSource{b: in}); len(src.b) > 0 && len(e.buf) < 5000; {
			k, err := decodeKey(src)
			if err != nil {
				return
			}
			if k = eraseKey(k); k.Name == "paste-start" {
				continue // reads the terminal
			}
			r := e.handle(k)
			if e.pos < 0 || e.pos > len(e.buf) {
				t.Fatalf("%s: point %d of %d", k, e.pos, len(e.buf))
			}
			e.suggest()
			e.render()
			if r != resNone {
				e.overlay()
				reset()
			}
		}
	})
}
