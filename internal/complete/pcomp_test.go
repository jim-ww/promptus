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

func TestPrepareCommandPosition(t *testing.T) {
	for _, line := range []string{"", "myc", "X=1 myc", "echo a | myc", "X=1"} {
		buf := []rune(line)
		if _, ok := Prepare(buf, len(buf), DefaultWordBreaks); ok {
			t.Errorf("%q: prepared, want command position", line)
		}
	}
}
