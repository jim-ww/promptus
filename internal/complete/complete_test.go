// SPDX-License-Identifier: GPL-3.0-only

package complete

import (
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
