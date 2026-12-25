// SPDX-License-Identifier: GPL-3.0-only

package editor

import (
	"strings"
	"testing"
)

// BenchmarkRender is the redraw after every key: highlighting and layout.
func BenchmarkRender(b *testing.B) {
	script := strings.Repeat(`for f in *.go; do if [[ -f "$f" ]]; then echo "$(wc -l < "$f") $f" | grep -v x 2>&1; fi; done`+"\n", 200)
	for _, bc := range []struct{ name, line string }{
		{"line", `ls -la /usr/bin | grep x && echo "done $HOME"`},
		{"script200", script},
	} {
		b.Run(bc.name, func(b *testing.B) {
			e := &Editor{buf: []rune(bc.line), pos: len([]rune(bc.line)), cols: 120, rows: 40, prompt: "$ ", promptWidth: 2}
			e.theme = NewTheme(nil)
			e.hl = &highlighter{isCommand: func(string) bool { return true }, cwd: "/", paths: map[string]bool{}}
			for b.Loop() {
				e.render()
			}
		})
	}
}
