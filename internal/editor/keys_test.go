package editor

import "testing"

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
