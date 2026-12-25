// SPDX-License-Identifier: GPL-3.0-only

package editor

import (
	"os"
	"path/filepath"
	"testing"
)

// styleCodes shows styles as one letter per rune.
var styleCodes = map[style]byte{
	stPlain: '.', stCommand: 'c', stError: 'e', stOperator: 'o', stString: 's',
	stVariable: 'v', stComment: '#', stPath: 'p', stOption: '-', stUnset: 'u',
}

func TestSyntaxStyles(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "file"), nil, 0o600)
	os.Mkdir(filepath.Join(dir, "sub"), 0o700)
	known := map[string]bool{"cd": true, "echo": true, "ls": true, "cat": true, "grep": true, "true": true, "sudo": true}
	h := &highlighter{isCommand: func(s string) bool { return known[s] }, cwd: dir, paths: map[string]bool{}}
	tests := []struct{ in, want string }{
		{"echo hi", "cccc..."},
		{"nope x", "eeee.."},
		{"echo file", "cccc.pppp"},
		{"for x in a b; do echo $x; done", "ccc.v.cc....o.cc.cccc.vvo.cccc"},
		{"[[ -f file && $y == z ]]", "cc.--.pppp.oo.vv......cc"},
		{"a=(1 2) echo", "..o...o.cccc"},
		{"(( i++ ))", "oo.....oo"},
		{"case $x in a|b) echo;; esac", "cccc.vv.cc..o.o.ccccoo.cccc"},
		{`echo "a $b $(ls) c"`, "cccc.sssvvsooccosss"},
		{"cat <<EOF\nhello $x\nEOF\necho", "ccc.oosss.ssssssss.sss.cccc"},
		{">out echo", "o....cccc"},
		{`echo $'a\'b' x`, "cccc.sssssss.."},
		{"f() { echo; }", "coo.c.cccco.c"},
		{"echo x # note", "cccc...######"},
		{"ls 2>&1 | grep -v x", "cc.ooo..o.cccc.--.."},
		{"echo `ls`", "cccc.occo"},
		{"x=1", "..."},
		{"time -p ls", "cccc.--.cc"},
		{"if true; then nope; fi", "cc.cccco.cccc.eeeeo.cc"},
		{"echo $(echo $(ls))", "cccc.oocccc.ooccoo"},
		{"cat <(ls) file", "ccc.oocco.pppp"},
		{`echo "unterminated $x`, "cccc.ssssssssssssssvv"},
		{"echo ${x:-a b}", "cccc.vvvvvvvvv"},
		{"echo $((1 + $y))", "cccc.ooo....vvoo"},
		{"function g { ls; }", "cccccccc.c.c.cco.c"},
		{"! nope", "c.eeee"},
		{"echo a\\\n  ls", "cccc........"},
		{"echo a &>/dev/null", "cccc...ooppppppppp"},
		{"cat <file", "ccc.opppp"},
		{"cat <nofile", "ccc.oeeeeee"},
		{"echo >new", "cccc.o..."}, // can be created
		{"echo >>file", "cccc.oopppp"},
		{"echo >nodir/x", "cccc.oeeeeeee"},
		{"echo >/", "cccc.oe"},             // a directory
		{"echo >$f", "cccc.ovv"},           // not checked
		{"cat <<<nofile", "ccc.ooo......"}, // a string
		{"cd sub", "cc.ppp"},
		{"cd file", "cc.eeee"}, // not a directory
		{"cd nope", "cc.eeee"},
		{"cd -P sub", "cc.--.ppp"},
		{"cd -", "cc.-"},
		{"cd $x", "cc.vv"},
		{"cd sub; cd x", "cc.pppo.cc.e"},
		{"echo nope", "cccc....."},
		{"echo a)", "cccc..e"},   // nothing open
		{"(echo a)", "occcc..o"}, // a subshell
		{"echo $(ls)", "cccc.oocco"},
		{"case x in a) ls;; esac", "cccc...cc..o.ccoo.cccc"},
	}
	for _, tt := range tests {
		st := h.styles([]rune(tt.in))
		got := make([]byte, len(st))
		for i, s := range st {
			got[i] = styleCodes[s]
		}
		if string(got) != tt.want {
			t.Errorf("%q\n got  %s\n want %s", tt.in, got, tt.want)
		}
	}
}

func TestSyntaxNeverHangs(t *testing.T) {
	h := &highlighter{isCommand: func(string) bool { return false }, paths: map[string]bool{}}
	for _, in := range []string{"((", "$((", "$(", "${", "`", "<<", "[[", "case", "case x in", "case x in (", "for", ")))", "a=(", ";;", "&&&", "<(", "\\", "'", "\"$(", "f(", "function", "2>", "esac esac", "\"`", "$'\\"} {
		h.styles([]rune(in))
	}
}

func FuzzSyntax(f *testing.F) {
	for _, s := range []string{"for x in a; do echo $x; done", "case $x in a) ls;; esac", `echo "$(ls ${x:-y})"`, "cat <<-EOF\n\tx\n\tEOF", "[[ a < b ]]", "a=(1 2) ((x++))"} {
		f.Add(s)
	}
	h := &highlighter{isCommand: func(string) bool { return true }, paths: map[string]bool{}, vars: func() []string { return []string{"x"} }}
	f.Fuzz(func(t *testing.T, s string) {
		if st := h.styles([]rune(s)); len(st) != len([]rune(s)) {
			t.Fatalf("%d styles for %d runes", len(st), len([]rune(s)))
		}
	})
}

func BenchmarkSyntax(b *testing.B) {
	h := &highlighter{isCommand: func(string) bool { return true }, paths: map[string]bool{"x": false}}
	buf := []rune(`for f in *.go; do if [[ -f "$f" ]]; then echo "$(wc -l < "$f") $f" | grep -v x 2>&1; fi; done # count`)
	for b.Loop() {
		h.styles(buf)
	}
}

func TestSyntaxContinued(t *testing.T) {
	h := &highlighter{isCommand: func(string) bool { return true }, paths: map[string]bool{}, continued: true}
	if st := h.styles([]rune("echo a)")); st[6] != stOperator {
		t.Errorf("a ) on a continuation line: %v", st[6])
	}
}

func TestSyntaxCDPath(t *testing.T) {
	dir, other := t.TempDir(), t.TempDir()
	os.Mkdir(filepath.Join(other, "proj"), 0o700)
	h := &highlighter{isCommand: func(string) bool { return true }, cwd: dir, paths: map[string]bool{}, cdpath: ":" + other}
	if st := h.styles([]rune("cd proj")); st[3] == stError {
		t.Error("a directory in CDPATH")
	}
	if st := h.styles([]rune("cd ./proj")); st[3] != stError {
		t.Error("./ does not use CDPATH")
	}
}

func TestSyntaxUnsetVariables(t *testing.T) {
	h := &highlighter{isCommand: func(string) bool { return true }, paths: map[string]bool{},
		vars: func() []string { return []string{"HOME", "PATH"} }}
	for in, want := range map[string]string{
		"echo $HOME $NOPE":         "cccc.vvvvv.uuuuu",
		`echo "${NOPE}" ${HOME}`:   "cccc.suuuuuuus.vvvvvvv",
		"echo ${NOPE:-x} $1 $?":    "cccc.vvvvvvvvvv.vv.vv",
		"x=1; echo $x":             "...o.cccc.vv",
		"for f in a; do echo $f":   "ccc.v.cc..o.cc.cccc.vv",
		"read -r line; echo $line": "cccc.--.....o.cccc.vvvvv",
		"echo ${NOP":               "cccc.vvvvv", // unfinished
	} {
		st := h.styles([]rune(in))
		got := make([]byte, len(st))
		for i, s := range st {
			got[i] = styleCodes[s]
		}
		if string(got) != want {
			t.Errorf("%q\n got  %s\n want %s", in, got, want)
		}
	}
}
