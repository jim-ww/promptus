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
	rc.parse(src, "/", false, 0)
	want := map[string]string{
		"C-right": "forward-word",
		"C-u":     "kill-whole-line",
		"M-b":     "backward-word",
		"M-p":     "\x00echo macro",
		"C-k":     "unix-line-discard",
		"C-o":     "accept-suggestion",
	}
	if !reflect.DeepEqual(rc.Bindings, want) {
		t.Errorf("bindings:\n got  %q\n want %q", rc.Bindings, want)
	}
	if !rc.IgnoreCase {
		t.Error("completion-ignore-case not set")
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
