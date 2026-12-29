// SPDX-License-Identifier: GPL-3.0-only

// Package glue generates the bash side of promptus.
package glue

import (
	"bytes"
	_ "embed"
	"os"
	"path/filepath"
	"strings"
)

//go:embed glue.bash
var script string

// Readline key sequences used internally; bound by the glue.
const (
	seqQuote  = `\C-x\C-_q` // quoted-insert
	seqEdit   = `\C-x\C-_e` // bind -x __promptus_edit
	seqAccept = `\C-x\C-_a` // accept-line
	seqUp     = `\C-x\C-_U` // bind -x __promptus_edit up
	seqDown   = `\C-x\C-_D` // bind -x __promptus_edit down
	seqTab    = `\C-x\C-_T` // bind -x __promptus_edit tab
	seqSearch = `\C-x\C-_R` // bind -x __promptus_edit C-r
	seqPaste  = `\C-x\C-_P` // bind -x __promptus_edit paste-start
	// at the end of every macro: readline runs the rest of a macro in its
	// next call, so this runs at the next prompt. Bound to set-mark (no
	// visible effect); to bind -x __promptus_next when the editor leaves a
	// line for the next prompt (operate-and-get-next): bash clears the
	// prompt line around every bind -x command
	seqNext = `\C-x\C-_n`
)

// Bash returns the glue script for the editor binary at exe. The key
// bindings are read by readline from keysFile (see WriteKeys).
func Bash(exe, keysFile string) string {
	r := strings.NewReplacer(
		"@EXE@", shQuote(exe),
		"@KEYS_FILE@", shQuote(keysFile),
		"@KEYS@", keyList(),
	)
	return r.Replace(script)
}

// WriteKeys writes the inputrc with the key bindings to a file under dir,
// unless it already has the same content, and returns its path. One
// `bind -f` is much cheaper than a `bind` call per key (0.3 ms vs 2 ms).
func WriteKeys(dir string) (string, error) {
	path := filepath.Join(dir, "keys.inputrc")
	want := []byte(inputrc())
	if got, err := os.ReadFile(path); err == nil && bytes.Equal(got, want) {
		return path, nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, want, 0o600); err != nil {
		return "", err
	}
	return path, os.Rename(tmp, path)
}

// inputrc makes every printable key start the editor: insert the key itself
// (quoted-insert, so the macro does not recurse), run the editor widget,
// then accept the line it returns.
func inputrc() string {
	var b strings.Builder
	b.WriteString(`"` + seqQuote + `": quoted-insert` + "\n")
	b.WriteString(`"` + seqAccept + `": accept-line` + "\n")
	b.WriteString(`"` + seqNext + `": set-mark` + "\n")
	for c := byte(0x20); c < 0x7f; c++ {
		k := rlEscape(c)
		b.WriteString(`"` + k + `": "` + seqQuote + k + seqEdit + seqAccept + seqNext + `"` + "\n")
	}
	// keys that start the editor and are then handled by it
	for _, k := range []struct {
		keys []string
		seq  string
	}{
		{[]string{`\e[A`, `\eOA`}, seqUp},
		{[]string{`\e[B`, `\eOB`}, seqDown},
		{[]string{`\t`}, seqTab},
		{[]string{`\C-r`}, seqSearch},
		{[]string{`\e[200~`}, seqPaste},
	} {
		for _, key := range k.keys {
			b.WriteString(`"` + key + `": "` + k.seq + seqAccept + seqNext + `"` + "\n")
		}
	}
	return b.String()
}

// keyList is the bash array of bound keys, for rebinding on fallback.
func keyList() string {
	var b strings.Builder
	for c := byte(0x20); c < 0x7f; c++ {
		b.WriteString(" " + shQuote(rlEscape(c)))
	}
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
