// SPDX-License-Identifier: GPL-3.0-only

package editor

import "testing"

// KeyFromSeq converts a readline key sequence to the key the editor
// decodes for the same bytes; ok is false if the sequence is more than one key.
func KeyFromSeq(seq string) (Key, bool) {
	ks := KeysFromSeq(seq)
	if len(ks) != 1 {
		return Key{}, false
	}
	return ks[0], true
}

func TestKeyFromSeq(t *testing.T) {
	tests := []struct {
		seq  string
		want string
	}{
		{`\C-t`, "C-t"},
		{`\C-r`, "C-r"},
		{`\ec`, "M-c"},
		{`\M-c`, "M-c"},
		{`\e[A`, "up"},
		{`\eOB`, "down"},
		{`\e[1;5C`, "C-right"},
		{`\t`, "tab"},
		{`\C-m`, "enter"},
		{`\C-?`, "backspace"},
		{`x`, "x"},
		{`\e\C-e`, "M-C-e"},
		{`\x41`, "A"},
		{`\101`, "A"},
	}
	for _, tt := range tests {
		k, ok := KeyFromSeq(tt.seq)
		if !ok || k.String() != tt.want {
			t.Errorf("KeyFromSeq(%q) = %q %v, want %q", tt.seq, k, ok, tt.want)
		}
	}
	if _, ok := KeyFromSeq(`\C-x\C-e`); ok {
		t.Error("two-key sequence accepted")
	}
}

func TestReplyTail(t *testing.T) {
	for s, want := range map[string]bool{
		"39;158t":                     true, // window size, after readline ate ESC[8;
		"12;80t":                      true,
		"?62;22c":                     true, // device attributes
		"24;1R":                       true, // cursor position
		"11;rgb:1e1e/1e1e/1e1e\x1b\\": true, // OSC color
		"10;rgb:ffff/ffff/ffff\x07":   true,
		"123":                         false,
		"1 2":                         false,
		"5t":                          false,
	} {
		if got := replyTail.MatchString(s); got != want {
			t.Errorf("%q: %v, want %v", s, got, want)
		}
	}
}

func TestCursorKeyModifiers(t *testing.T) {
	for seq, want := range map[string]string{
		`\e[D`: "left", `\eOD`: "left", `\e[1;5D`: "C-left", `\e[5D`: "C-left",
		`\e[1;3C`: "M-right", `\e[1;2D`: "csi-1;2D",
	} {
		if k, ok := KeyFromSeq(seq); !ok || k.String() != want {
			t.Errorf("%s: %q %v, want %q", seq, k.String(), ok, want)
		}
	}
}
