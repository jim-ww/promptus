// SPDX-License-Identifier: GPL-3.0-only

package editor

import (
	"reflect"
	"testing"
)

func TestBackspaceBindings(t *testing.T) {
	t.Setenv("INPUTRC", "/nonexistent")
	// erase is ^?: ^H is Ctrl+Backspace
	user := FromBash("\"\\C-?\": backward-delete-char\n\"\\C-h\": backward-kill-word\n", "", false)
	if want := map[string]string{"backspace": "backward-delete-char", "C-backspace": "backward-kill-word"}; !reflect.DeepEqual(user.Bindings, want) {
		t.Errorf("user binding: %q", user.Bindings)
	}
	def := FromBash("\"\\C-?\": backward-delete-char\n\"\\C-h\": backward-delete-char\n", "", false)
	if want := map[string]string{"backspace": "backward-delete-char"}; !reflect.DeepEqual(def.Bindings, want) {
		t.Errorf("readline's default: %q", def.Bindings)
	}
}
