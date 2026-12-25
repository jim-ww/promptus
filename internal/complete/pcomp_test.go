// SPDX-License-Identifier: GPL-3.0-only

package complete

import (
	"reflect"
	"testing"
)

// Expected values recorded from bash 5.3: a completion function printing its
// arguments and COMP_* variables, invoked with Tab at the end of each line.
var pcompCases = []struct {
	line, cmd, text, prev, compLine string
	point, cword                    int
	words                           []string
}{
	{"mycmd ", "mycmd", "", "mycmd", "mycmd ", 6, 1, []string{"mycmd", ""}},
	{"mycmd a", "mycmd", "a", "mycmd", "mycmd a", 7, 1, []string{"mycmd", "a"}},
	{"mycmd a b", "mycmd", "b", "a", "mycmd a b", 9, 2, []string{"mycmd", "a", "b"}},
	{"mycmd --opt=val", "mycmd", "val", "=", "mycmd --opt=val", 15, 3, []string{"mycmd", "--opt", "=", "val"}},
	{"mycmd --opt=", "mycmd", "", "--opt", "mycmd --opt=", 12, 2, []string{"mycmd", "--opt", "="}},
	{"mycmd a:b", "mycmd", "b", ":", "mycmd a:b", 9, 3, []string{"mycmd", "a", ":", "b"}},
	{"mycmd \"quoted arg\" x", "mycmd", "x", "\"quoted arg\"", "mycmd \"quoted arg\" x", 20, 2, []string{"mycmd", "\"quoted arg\"", "x"}},
	{"mycmd 'single q", "mycmd", "single q", "mycmd", "mycmd 'single q", 15, 1, []string{"mycmd", "'single q"}},
	{"mycmd \"open dq", "mycmd", "open dq", "mycmd", "mycmd \"open dq", 14, 1, []string{"mycmd", "\"open dq"}},
	{"mycmd a\\ b c", "mycmd", "c", "a\\ b", "mycmd a\\ b c", 12, 2, []string{"mycmd", "a\\ b", "c"}},
	{"X=1 mycmd z", "mycmd", "z", "mycmd", "mycmd z", 7, 1, []string{"mycmd", "z"}},
	{"echo hi | mycmd p", "mycmd", "p", "mycmd", "mycmd p", 7, 1, []string{"mycmd", "p"}},
	{"echo hi; mycmd q", "mycmd", "q", "mycmd", "mycmd q", 7, 1, []string{"mycmd", "q"}},
	{"mycmd $(echo a b) c", "mycmd", "c", "$(echo a b)", "mycmd $(echo a b) c", 19, 2, []string{"mycmd", "$(echo a b)", "c"}},
	{"mycmd ${HOME} d", "mycmd", "d", "${HOME}", "mycmd ${HOME} d", 15, 2, []string{"mycmd", "${HOME}", "d"}},
	{"mycmd a >out e", "mycmd", "e", "out", "mycmd a >out e", 14, 4, []string{"mycmd", "a", ">", "out", "e"}},
	{"{ mycmd f", "mycmd", "f", "mycmd", "mycmd f", 7, 1, []string{"mycmd", "f"}},
	{"mycmd  two  spaces", "mycmd", "spaces", "two", "mycmd  two  spaces", 18, 2, []string{"mycmd", "two", "spaces"}},
	{"mycmd $'a b' c", "mycmd", "c", "$'a b'", "mycmd $'a b' c", 14, 2, []string{"mycmd", "$'a b'", "c"}},
	{"mycmd \"a `b c` d\" e", "mycmd", "e", "\"a `b c` d\"", "mycmd \"a `b c` d\" e", 19, 2, []string{"mycmd", "\"a `b c` d\"", "e"}},
	{"mycmd ${x:-a b} h", "mycmd", "h", "${x:-a b}", "mycmd ${x:-a b} h", 17, 2, []string{"mycmd", "${x:-a b}", "h"}},
	{`mycmd "a \"b c" i`, "mycmd", "i", `"a \"b c"`, `mycmd "a \"b c" i`, 17, 2, []string{"mycmd", `"a \"b c"`, "i"}},
	{"mycmd 'a''b c' j", "mycmd", "j", "'a''b c'", "mycmd 'a''b c' j", 16, 2, []string{"mycmd", "'a''b c'", "j"}},
	{`mycmd $(echo ")") k`, "mycmd", "k", `$(echo ")")`, `mycmd $(echo ")") k`, 19, 2, []string{"mycmd", `$(echo ")")`, "k"}},
	{`mycmd a\"b l`, "mycmd", "l", `a\"b`, `mycmd a\"b l`, 12, 2, []string{"mycmd", `a\"b`, "l"}},
	{"mycmd ${a[1]} m", "mycmd", "m", "${a[1]}", "mycmd ${a[1]} m", 15, 2, []string{"mycmd", "${a[1]}", "m"}},
	{"mycmd $((1 + 2)) n", "mycmd", "n", "$((1 + 2))", "mycmd $((1 + 2)) n", 18, 2, []string{"mycmd", "$((1 + 2))", "n"}},
}

func TestPrepareMatchesBash(t *testing.T) {
	for _, tt := range pcompCases {
		buf := []rune(tt.line)
		r, ok := Prepare(buf, len(buf), DefaultWordBreaks)
		if !ok {
			t.Errorf("%q: not prepared", tt.line)
			continue
		}
		got := []any{r.Cmd, r.Text, r.Prev, r.Line, r.Point, r.CWord, r.Words}
		want := []any{tt.cmd, tt.text, tt.prev, tt.compLine, tt.point, tt.cword, tt.words}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%q:\n got  %q\n want %q", tt.line, got, want)
		}
	}
}

// Recorded from bash 5.3 with `complete -I`, `complete -E` and a spec for
// mycmd: which compspec bash used (first step that applies with all three
// defined), and COMP_LINE, COMP_POINT, COMP_CWORD, $3, COMP_WORDS; steps ""
// when bash used none.
var initialCases = []struct {
	line, steps, compLine string
	point, cword          int
	prev                  string
	words                 []string
}{
	{"ec", "i", "ec", 2, 0, "ec", []string{"ec"}},
	{"X=1 ec", "i", "ec", 2, 0, "ec", []string{"ec"}},
	{"echo a | ec", "i", "ec", 2, 0, "ec", []string{"ec"}},
	{"", "ei", "", 0, -1, "", nil},
	{" ", "i", "", 0, -1, "", nil},
	{"echo a; ", "i", "", 0, -1, "", nil},
	{"X=1 ", "", "", 0, 0, "", nil},
	{"mycmd a", "c", "mycmd a", 7, 1, "mycmd", []string{"mycmd", "a"}},
	{"myc", "i", "myc", 3, 0, "myc", []string{"myc"}},
	{"(ec", "i", "ec", 2, 0, "ec", []string{"ec"}},
	{"echo a && ", "i", "", 0, -1, "", nil},
	{"  ec", "i", "ec", 2, 0, "ec", []string{"ec"}},
	{"mycmd", "i", "mycmd", 5, 0, "mycmd", []string{"mycmd"}},
	{"mycmd ", "c", "mycmd ", 6, 1, "mycmd", []string{"mycmd", ""}},
	{"X=1 Y=2 myc", "i", "myc", 3, 0, "myc", []string{"myc"}},
	{"X=1 mycmd b", "c", "mycmd b", 7, 1, "mycmd", []string{"mycmd", "b"}},
	{"echo a >| ec", "", "", 0, 0, "", nil},
	{"echo a >&ec", "", "", 0, 0, "", nil},
	{"{ ec", "i", "ec", 2, 0, "ec", []string{"ec"}},
	{"echo `ec", "", "", 0, 0, "", nil},
	{"echo `ls` ec", "", "", 0, 0, "", nil},
	{`"ec`, "", "", 0, 0, "", nil},
	{`echo "a" | "ec`, "", "", 0, 0, "", nil},
	{"mycmd a; X=1", "", "", 0, 0, "", nil},
	{"echo a|ec", "i", "ec", 2, 0, "ec", []string{"ec"}},
}

func TestPrepareInitialWord(t *testing.T) {
	for _, tt := range initialCases {
		buf := []rune(tt.line)
		r, ok := Prepare(buf, len(buf), DefaultWordBreaks)
		if !ok {
			if tt.steps != "" {
				t.Errorf("%q: not prepared, want steps %q", tt.line, tt.steps)
			}
			continue
		}
		got := []any{r.Steps, r.Line, r.Point, r.CWord, r.Prev, r.Words}
		want := []any{tt.steps, tt.compLine, tt.point, tt.cword, tt.prev, tt.words}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%q:\n got  %q\n want %q", tt.line, got, want)
		}
	}
}

func TestWithAlias(t *testing.T) {
	buf := []rune("g push or")
	r, ok := Prepare(buf, len(buf), DefaultWordBreaks)
	if !ok {
		t.Fatal("no request")
	}
	n, ok := r.WithAlias("git --no-pager", DefaultWordBreaks)
	if !ok {
		t.Fatal("no alias request")
	}
	want := Request{Cmd: "git", Text: "or", Prev: "push", Line: "git --no-pager push or", Point: 22,
		Words: []string{"git", "--no-pager", "push", "or"}, CWord: 3, TextStart: r.TextStart, Steps: "c"}
	if !reflect.DeepEqual(n, want) {
		t.Errorf("got %+v\nwant %+v", n, want)
	}
	if _, ok := r.WithAlias(" ", DefaultWordBreaks); ok {
		t.Error("alias without a first word")
	}
}
