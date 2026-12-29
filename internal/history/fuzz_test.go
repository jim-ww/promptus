// SPDX-License-Identifier: GPL-3.0-only

package history

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func FuzzStoreFormat(f *testing.F) {
	f.Add("echo a\tb\\n\nc", "/d\n\\t", int64(5), 3)
	f.Fuzz(func(t *testing.T, cmd, cwd string, tm int64, status int) {
		want := Entry{Cmd: cmd, Cwd: cwd, Time: tm, Status: status}
		line, ok := strings.CutSuffix(format(want), "\n")
		if got, parsed := parse(line); !ok || strings.Contains(line, "\n") || !parsed || got != want {
			t.Errorf("%q: got %+v, want %+v", line, got, want)
		}
	})
}

func FuzzLoadBash(f *testing.F) {
	f.Add("#1\nls\n#2\na\nb\n", true)
	f.Add("# x\n#1 \n#", false)
	f.Fuzz(func(t *testing.T, data string, timestamps bool) {
		path := filepath.Join(t.TempDir(), "bash_history")
		os.WriteFile(path, []byte(data), 0o600)
		h := New(path + ".store")
		h.LoadBash(path, timestamps)
		for _, e := range h.Entries() {
			if s, ok := h.Suggest(e.Cmd[:1], "/"); ok && !strings.HasPrefix(s, e.Cmd[:1]) {
				t.Errorf("suggested %q for %q", s, e.Cmd[:1])
			}
		}
	})
}
