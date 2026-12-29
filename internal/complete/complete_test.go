// SPDX-License-Identifier: GPL-3.0-only

package complete

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setup(t *testing.T) Source {
	dir := t.TempDir()
	for _, d := range []string{"docs", "Downloads", "internal", ".hidden", "with space"} {
		os.Mkdir(filepath.Join(dir, d), 0o755)
	}
	for _, f := range []string{"main.go", "go.mod", "docs/a.md", "with space/x.txt"} {
		os.WriteFile(filepath.Join(dir, f), nil, 0o644)
	}
	os.WriteFile(filepath.Join(dir, "run.sh"), nil, 0o755)
	return Source{
		Cwd:      dir,
		Commands: func() []string { return []string{"ls", "lsblk", "cd", "cat", "go"} },
		Vars:     func() []string { return []string{"HOME", "HISTFILE", "PATH"} },
		AutoCD:   true,
	}
}

func inserts(c []Candidate) string {
	var s []string
	for _, x := range c {
		s = append(s, x.Insert)
	}
	return strings.Join(s, ",")
}

func TestComplete(t *testing.T) {
	src := setup(t)
	tests := []struct {
		line      string // | marks the cursor
		wantStart int
		want      string
	}{
		{"ls|", 0, "ls ,lsblk "},
		{"ls |", 3, "docs/,Downloads/,go.mod ,internal/,main.go ,run.sh ,with\\ space/"},
		{"cat d|", 4, "docs/"}, // case-sensitive match first
		{"cat D|", 4, "Downloads/"},
		{"cat docs/|", 4, "docs/a.md "},
		{"cat .h|", 4, ".hidden/"},
		{"cat with\\ s|", 4, "with\\ space/"},
		{"cat with\\ space/|", 4, "with\\ space/x.txt "},
		{"cd |", 3, "docs/,Downloads/,internal/,with\\ space/"},
		{"echo $HI|", 5, "$HISTFILE"},
		{"echo ${PA|", 5, "${PATH}"},
		{"ls | ca|", 5, "cat "},
		{"ls && c|", 6, "cat ,cd "},
		{"x=1 l|", 4, "ls ,lsblk "},
		{"sudo l|", 5, "ls ,lsblk "},
		{"in|", 0, "internal/"}, // autocd
		{"./r|", 0, "./run.sh "},
		{"echo > ma|", 7, "main.go "},
		{"MAI|", 0, ""},
		{"cat MAI|", 4, "main.go "}, // case-insensitive fallback
	}
	for _, tt := range tests {
		pos := strings.IndexByte(tt.line, '|')
		line := []rune(strings.Replace(tt.line, "|", "", 1))
		if strings.Count(tt.line, "|") > 1 { // first | is a pipe
			pos = strings.LastIndexByte(tt.line, '|')
			line = []rune(tt.line[:pos])
		}
		start, cands := Complete(line, len([]rune(string(line[:min(pos, len(line))]))), src)
		if got := inserts(cands); got != tt.want || (len(cands) > 0 && start != tt.wantStart) {
			t.Errorf("%q: start %d, got %q; want start %d, %q", tt.line, start, got, tt.wantStart, tt.want)
		}
	}
}

func TestCompleteInner(t *testing.T) {
	src := setup(t)
	for _, f := range []string{"debug_1.log", "debug_2.LOG", ".old.log", "docs/run.log"} {
		os.WriteFile(filepath.Join(src.Cwd, f), nil, 0o644)
	}
	for line, want := range map[string]string{
		"zstd log":      "debug_1.log ,debug_2.LOG ",
		"zstd _1":       "debug_1.log ",
		"zstd .log":     ".old.log ,debug_1.log ,debug_2.LOG ",
		"zstd docs/log": "docs/run.log ",
		"cd load":       "Downloads/",
		"cd log":        "",
		"load":          "", // command names and autocd match at the start only
	} {
		_, cands := Complete([]rune(line), len(line), src)
		if got := inserts(cands); got != want {
			t.Errorf("%q: got %q, want %q", line, got, want)
		}
		for _, c := range cands {
			if !c.Inner {
				t.Errorf("%q: %q is not marked inner", line, c.Insert)
			}
		}
	}
	if _, cands := Complete([]rune("zstd d"), 6, src); inserts(cands) != "debug_1.log ,debug_2.LOG ,docs/" || cands[0].Inner {
		t.Errorf("names starting with the word do not win: %q", inserts(cands))
	}
}

func TestAfterReservedWord(t *testing.T) {
	src := setup(t)
	src.Commands = func() []string { return []string{"git", "grep"} }
	for line, want := range map[string]struct {
		cands string // of the built-in completion
		cmd   string // of the request for a completion script
	}{
		"if gi":               {"git ", ""},
		"if true; then gi":    {"git ", ""},
		"while ! gi":          {"git ", ""},
		"for x in a; do gi":   {"git ", ""},
		"{ gi":                {"git ", ""},
		"echo do gi":          {"", "echo"},
		"if git ch":           {"", "git"},
		"x; then time git ch": {"", "git"},
		"if X=1 git ch":       {"", "git"},
		"if git ":             {"", "git"},
		"cmd if ch":           {"", "cmd"},
	} {
		r := []rune(line)
		if want.cands != "" {
			if _, c := Complete(r, len(r), src); inserts(c) != want.cands {
				t.Errorf("%q: got %q, want %q", line, inserts(c), want.cands)
			}
		}
		req, ok := Prepare(r, len(r), DefaultWordBreaks)
		got := ""
		if ok && strings.Contains(req.Steps, "c") {
			got = req.Cmd
			if !strings.HasPrefix(req.Line, got) && !strings.Contains(line, "=") || req.Words[0] != got {
				t.Errorf("%q: line %q words %q", line, req.Line, req.Words)
			}
		}
		if got != want.cmd {
			t.Errorf("%q: request for %q (steps %q), want %q", line, got, req.Steps, want.cmd)
		}
	}
}

func TestContextAfterParen(t *testing.T) {
	for line, want := range map[string]struct {
		cmdPos bool
		cmd    string
	}{
		"echo $(date) ":        {false, "echo"},
		"cd $(f $(g) h) ":      {false, "cd"},
		"diff <(a) >(b) ":      {false, "diff"},
		"$(which ls) ":         {false, "$(which ls)"},
		"(cd /) ":              {true, ""},
		"f() ":                 {true, ""},
		"case x in x) ":        {true, ""},
		"case x in x) ls ":     {false, "ls"},
		") ":                   {true, ""},
		"echo a\\) ":           {false, "echo"},
		"x=$(date) ":           {true, ""},
		"echo a$(b)c$(d) $(e)": {false, "echo"},
	} {
		if cmdPos, cmd := context([]rune(line), len(line)); cmdPos != want.cmdPos || cmd != want.cmd {
			t.Errorf("%q: got %v %q, want %v %q", line, cmdPos, cmd, want.cmdPos, want.cmd)
		}
	}
}

func TestCommonPrefix(t *testing.T) {
	c := []Candidate{{Insert: "docs/"}, {Insert: "docker "}}
	if got := CommonPrefix(c); got != "doc" {
		t.Errorf("got %q", got)
	}
	if got := CommonPrefix(c[1:]); got != "docker " {
		t.Errorf("single: got %q", got)
	}
}

func TestSuggest(t *testing.T) {
	dir := t.TempDir()
	for _, d := range []string{"Documents", "Downloads", "sub/deep"} {
		os.MkdirAll(filepath.Join(dir, d), 0o755)
	}
	for _, f := range []string{"README.md", "my file.txt", ".hidden", "sub/deep/x.go"} {
		os.WriteFile(filepath.Join(dir, f), nil, 0o644)
	}
	os.WriteFile(filepath.Join(dir, "run.sh"), nil, 0o755)
	for line, want := range map[string]string{
		"ls Docu":       "ments/",
		"ls D":          "", // two
		"cat RE":        "ADME.md",
		"cat README.md": "", // complete already
		"cd Docu":       "ments/",
		"cd RE":         "", // not a directory
		"cat my":        `\ file.txt`,
		"cat my\\ f":    "ile.txt",
		"ls .hid":       "den",
		"ls h":          "",
		"ls sub/d":      "eep/",
		"ls sub/deep/":  "x.go",
		"./ru":          "n.sh",
		"ru":            "", // a command name
		"ls -":          "",
		"ls 'Docu":      "",
		"ls $HO":        "",
		"ls Docu*":      "",
		"echo x; ./ru":  "n.sh",
		"ls Documents":  "/",
		"ls nothing":    "",
		"ls ":           "",
		"grep x > READ": "ME.md",
	} {
		if got := Suggest([]rune(line), dir, map[string][]os.DirEntry{}); got != want {
			t.Errorf("Suggest(%q) = %q, want %q", line, got, want)
		}
	}
}

func TestForced(t *testing.T) {
	src := setup(t)
	src.Compgen = func(action, word string) []string {
		switch action {
		case "-u":
			return []string{"root"}
		case "-A hostname":
			return []string{"localhost"}
		case "-G":
			m, _ := filepath.Glob(filepath.Join(src.Cwd, word))
			for i := range m {
				m[i] = filepath.Base(m[i])
			}
			return m
		}
		return nil
	}
	tests := []struct {
		kind, line string
		want       string
	}{
		{"file", "x ma", "main.go "},
		{"command", "x l", "ls ,lsblk "},
		{"variable", "x $P", "$PATH"},
		{"user", "x ~r", "~root/"},
		{"user", "x r", "root "},
		{"host", "x a@lo", "a@localhost "},
		{"glob", "x do", "docs/"},
		{"glob-expand", "x m*", "main.go "},
		{"nope", "x m", ""},
	}
	for _, tt := range tests {
		_, cands := Forced([]rune(tt.line), len(tt.line), src, tt.kind)
		if got := inserts(cands); got != tt.want {
			t.Errorf("%s %q: got %q, want %q", tt.kind, tt.line, got, tt.want)
		}
	}
	src.Compgen = nil // run in bash: nothing without it
	for _, kind := range []string{"user", "host", "glob"} {
		if _, cands := Forced([]rune("x a"), 3, src, kind); cands != nil {
			t.Errorf("%s without compgen: %q", kind, inserts(cands))
		}
	}
}

func TestHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	os.Mkdir(filepath.Join(home, "my dir"), 0o755)
	os.WriteFile(filepath.Join(home, "my dir", "f"), nil, 0o644)
	src := setup(t)
	for line, want := range map[string]string{
		"cat ~/my":        `~/my\ dir/`,
		"cat ~/my\\ dir/": `~/my\ dir/f `,
		"cat ~nouser/x":   "",
	} {
		if _, cands := Complete([]rune(line), len([]rune(line)), src); inserts(cands) != want {
			t.Errorf("%q: got %q, want %q", line, inserts(cands), want)
		}
	}
	if got := HomeOf(""); got != home {
		t.Errorf("HomeOf(\"\") = %q", got)
	}
	if got := HomeOf("root"); got == "" {
		t.Error("no home for root")
	}
	if got := HomeOf("no-such-user-x"); got != "" {
		t.Errorf("unknown user: %q", got)
	}
	if got := expandHome("~root/x"); got != filepath.Join(HomeOf("root"), "x")+"/" {
		t.Errorf("expandHome(~root/x) = %q", got)
	}
}

// BenchmarkSuggestBigDir is the path suggestion after every key in a
// directory with a cached listing of 5000 files.
func BenchmarkSuggestBigDir(b *testing.B) {
	dir := b.TempDir()
	for i := range 5000 {
		os.WriteFile(filepath.Join(dir, fmt.Sprintf("file%04d.txt", i)), nil, 0o644)
	}
	cache := map[string][]os.DirEntry{}
	line := []rune("cat file004")
	for b.Loop() {
		Suggest(line, dir, cache)
	}
}
