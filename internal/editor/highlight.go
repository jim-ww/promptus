package editor

import (
	"strings"
	"unicode"
)

const (
	sgrReset   = "\x1b[0m"
	sgrCommand = "\x1b[32m"
	sgrError   = "\x1b[31m"
	sgrOp      = "\x1b[36m"
)

// highlight colors command words. Placeholder until the tolerant parser:
// a word is in command position at the start and after an operator.
func highlight(buf []rune, isCommand func(string) bool) string {
	var b strings.Builder
	cmdPos := true
	for i := 0; i < len(buf); {
		r := buf[i]
		switch {
		case unicode.IsSpace(r):
			b.WriteRune(r)
			if r == '\n' {
				cmdPos = true
			}
			i++
		case strings.ContainsRune("|&;()", r):
			j := i
			for j < len(buf) && strings.ContainsRune("|&;()", buf[j]) {
				j++
			}
			b.WriteString(sgrOp + string(buf[i:j]) + sgrReset)
			cmdPos = true
			i = j
		default:
			j := i
			for j < len(buf) && !unicode.IsSpace(buf[j]) && !strings.ContainsRune("|&;()", buf[j]) {
				j++
			}
			w := string(buf[i:j])
			if cmdPos && !strings.Contains(w, "=") {
				if isCommand(w) {
					b.WriteString(sgrCommand + w + sgrReset)
				} else {
					b.WriteString(sgrError + w + sgrReset)
				}
				cmdPos = false
			} else {
				b.WriteString(w)
			}
			i = j
		}
	}
	return b.String()
}
