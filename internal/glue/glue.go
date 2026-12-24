// Package glue generates the bash side of promptus.
package glue

import (
	_ "embed"
	"strings"
)

//go:embed glue.bash
var script string

// Readline key sequences used internally; bound by the glue.
const (
	seqQuote  = `\C-x\C-_q` // quoted-insert
	seqEdit   = `\C-x\C-_e` // bind -x __promptus_edit
	seqAccept = `\C-x\C-_a` // accept-line
)

// Bash returns the glue script for the editor binary at exe.
func Bash(exe string) string {
	s := strings.ReplaceAll(script, "@EXE@", shQuote(exe))
	return strings.ReplaceAll(s, "@BINDS@", binds())
}

// binds makes every printable key start the editor: insert the key itself
// (quoted-insert, so the macro does not recurse), run the editor widget,
// then accept the line it returns.
func binds() string {
	var b, keys strings.Builder
	for c := byte(0x20); c < 0x7f; c++ {
		k := rlEscape(c)
		macro := seqQuote + k + seqEdit + seqAccept
		b.WriteString("\tbind " + shQuote(`"`+k+`": "`+macro+`"`) + "\n")
		keys.WriteString(" " + shQuote(k))
	}
	b.WriteString("\t__promptus_keys=(" + keys.String() + " )")
	return b.String()
}

// rlEscape escapes a byte for a readline double-quoted key sequence or macro.
func rlEscape(c byte) string {
	switch c {
	case '"', '\\':
		return `\` + string(c)
	}
	return string(c)
}

func shQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
