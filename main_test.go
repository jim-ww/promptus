// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"reflect"
	"strings"
	"testing"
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
