// SPDX-License-Identifier: GPL-3.0-only

package editor

import (
	"reflect"
	"testing"
)

func TestInputrcParse(t *testing.T) {
	src := `
# comment
set completion-ignore-case on
"\e[1;5C": forward-word
Control-u: kill-whole-line
Meta-b: backward-word
"\C-x\C-e": edit-and-execute-command
"\ep": "echo macro"
$if mode=vi
"\C-a": end-of-line
$else
"\C-k": unix-line-discard
$endif
$if Bash
"\C-o": accept-suggestion
$endif
$if Python
"\C-q": abort
$endif
set keymap vi-command
"x": backward-char
`
	rc := Inputrc{Bindings: map[string]string{}}
	rc.parse(src, "/", false, 0, false)
	want := map[string]string{
		"C-right": "forward-word",
		"C-u":     "kill-whole-line",
		"M-b":     "backward-word",
		"M-p":     "\x00echo macro",
		"C-k":     "unix-line-discard",
		"C-o":     "accept-suggestion",
		"C-x C-e": "edit-and-execute-command",
	}
	if !reflect.DeepEqual(rc.Bindings, want) {
		t.Errorf("bindings:\n got  %q\n want %q", rc.Bindings, want)
	}
	if !rc.IgnoreCase {
		t.Error("completion-ignore-case not set")
	}
}

func TestInputrcOnlyOwn(t *testing.T) {
	src := `
"\C-a": end-of-line
$if promptus
"\C-o": accept-suggestion
$endif
set keymap vi-command
$if promptus
"x": backward-char
$endif
`
	rc := Inputrc{Bindings: map[string]string{}}
	rc.parse(src, "/", false, 0, true)
	if want := map[string]string{"C-o": "accept-suggestion"}; !reflect.DeepEqual(rc.Bindings, want) {
		t.Errorf("got %q, want %q", rc.Bindings, want)
	}
}

func TestFromBash(t *testing.T) {
	t.Setenv("INPUTRC", "/nonexistent")
	keymap := `# abort (not bound)
"\C-a": beginning-of-line
"\e[1;5D": backward-word
"\C-x\C-e": edit-and-execute-command
"\C-xp": "PATH=\\\"x\\\""
`
	rc := FromBash(keymap, "set completion-ignore-case on\nset bell-style none\n", false)
	want := map[string]string{"C-a": "beginning-of-line", "C-left": "backward-word",
		"C-x C-e": "edit-and-execute-command", "C-x p": "\x00PATH=\\\"x\\\""}
	if !reflect.DeepEqual(rc.Bindings, want) || !rc.IgnoreCase {
		t.Errorf("got %q %v, want %q", rc.Bindings, rc.IgnoreCase, want)
	}
}

func TestKeySequences(t *testing.T) {
	e := &Editor{buf: []rune("echo hello"), pos: 10}
	e.sh.Bindings = map[string]string{"C-x a": "\x00AA", "C-x": "\x00X", "M-x b c": "\x00BC"}
	e.prefixes = map[string]bool{}
	for seq := range e.sh.Bindings {
		e.addPrefixes(seq)
	}
	for seq := range defaultKeymap {
		e.addPrefixes(seq)
	}
	for _, k := range keys("<C-x>a<C-x>z<M-x>bc<M-x>q!<C-x><C-u>") {
		e.handle(k)
	}
	// C-x a: macro; C-x z: C-x's macro, then z; M-x b c: macro; M-x q:
	// unbound, dropped; C-x C-u: undo of the last insert (the "!")
	if got := string(e.buf); got != "echo helloAAXzBC" {
		t.Errorf("got %q", got)
	}
}

func TestInputrcBindingsApply(t *testing.T) {
	e := &Editor{buf: []rune("echo hello"), pos: 10}
	e.sh.Bindings = map[string]string{"C-u": "kill-whole-line", "M-p": "\x00!!"}
	e.handle(Key{Name: "C-u"})
	e.handle(Key{Name: "M-p"})
	if string(e.buf) != "!!" {
		t.Errorf("got %q", string(e.buf))
	}
}

func TestKeyName(t *testing.T) {
	for n, want := range map[string]string{
		"Control-u": `\C-u`, "ctrl-x": `\C-x`, "C-a": `\C-a`, "Meta-f": `\ef`, "M-Rubout": `\e\d`,
		"DEL": `\d`, "Escape": `\e`, "ESC": `\e`, "Newline": `\n`, "LFD": `\n`, "Return": `\r`,
		"RET": `\r`, "Space": " ", "SPC": " ", "Tab": `\t`, "x": "x", "C-Space": `\C- `,
	} {
		if got := keyName(n); got != want {
			t.Errorf("keyName(%q) = %q, want %q", n, got, want)
		}
	}
}
