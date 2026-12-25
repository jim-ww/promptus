// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestParseWidgets(t *testing.T) {
	// bind -X output of bash 5.3 for
	//   bind -x '"\C-t": echo '\''s'\'' "$x" \\n `y`'
	//   bind -x '"\C-x\C-w": READLINE_LINE+=" widget"; READLINE_POINT=${#READLINE_LINE}'
	out := `"\C-t" "echo 's' \"$x\" \\\\n ` + "`y`" + `"
"\C-x\C-w" "READLINE_LINE+=\" widget\"; READLINE_POINT=${#READLINE_LINE}"
`
	wantKeys := map[string]int{"C-t": 0, "C-x C-w": 1}
	wantCmds := []string{"echo 's' \"$x\" \\\\n `y`", `READLINE_LINE+=" widget"; READLINE_POINT=${#READLINE_LINE}`}
	// bash 5.2 and older: a colon after the key sequence
	old := strings.ReplaceAll(out, `" "`, `": "`)
	for _, out := range []string{out, old} {
		keys, cmds := parseWidgets(out)
		if !reflect.DeepEqual(keys, wantKeys) || !reflect.DeepEqual(cmds, wantCmds) {
			t.Errorf("got %v %q\nwant %v %q", keys, cmds, wantKeys, wantCmds)
		}
	}
}

func FuzzParseWidgets(f *testing.F) {
	f.Add(`"\C-t" "echo \"x\""` + "\n" + `"\C-x\C-w": "READLINE_POINT=0"`)
	f.Add(`"\"" "\\"` + "\n\"")
	f.Fuzz(func(t *testing.T, body string) {
		keys, cmds := parseWidgets(body)
		for k, i := range keys {
			if i < 0 || i >= len(cmds) {
				t.Fatalf("key %q: command %d of %d", k, i, len(cmds))
			}
		}
	})
}

func TestCommandSetNewProgram(t *testing.T) {
	dir := t.TempDir()
	var c commandSet
	c.setPath(dir)
	if c.has("newprog") {
		t.Fatal("before")
	}
	os.WriteFile(filepath.Join(dir, "newprog"), nil, 0o755)
	os.Chtimes(dir, time.Now().Add(time.Second), time.Now().Add(time.Second))
	c.setPath(dir)
	if !c.has("newprog") {
		t.Error("a program added to a PATH directory")
	}
	// a symlinked directory switched to another one with the same mtime
	a, b := filepath.Join(t.TempDir(), "a"), filepath.Join(t.TempDir(), "b")
	os.Mkdir(a, 0o755)
	os.Mkdir(b, 0o755)
	os.WriteFile(filepath.Join(b, "inb"), nil, 0o755)
	old := time.Unix(1, 0)
	os.Chtimes(a, old, old)
	os.Chtimes(b, old, old)
	link := filepath.Join(t.TempDir(), "bin")
	os.Symlink(a, link)
	c.setPath(link)
	os.Remove(link)
	os.Symlink(b, link)
	c.setPath(link)
	if !c.has("inb") {
		t.Error("a PATH symlink switched to another directory")
	}
}
