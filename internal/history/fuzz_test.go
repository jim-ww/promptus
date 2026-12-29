// SPDX-License-Identifier: GPL-3.0-only

package history

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func FuzzFormat(f *testing.F) {
	f.Add("echo a\tb\\n\nc", "/d\n\\t", int64(5), 3)
	f.Add("#1 x\n#2", "", int64(0), -1)
	f.Fuzz(func(t *testing.T, cmd, cwd string, tm int64, status int) {
		if cmd == "" || status > 999 || status < -1 || tm < 0 {
			return
		}
		for _, l := range strings.Split(cmd, "\n")[1:] {
			if _, _, info := parseStamp(l); isStamp(l) && info {
				return // taken for the next entry
			}
		}
		want := Entry{Cmd: cmd, Cwd: cwd, Time: tm, Status: status}
		s := format(want)
		for _, multiline := range []bool{false, true} {
			got, n := parse("first\n"+s+"last\n", 0, multiline, 3)
			if len(got) != 3 || n != len(s)+11 || got[0].Cmd != "first" || got[2].Cmd != "last" {
				t.Fatalf("%q: got %+v", s, got)
			}
			if got[1].info = 0; got[1] != want {
				t.Errorf("%q: got %+v, want %+v", s, got[1], want)
			}
		}
	})
}

func FuzzReadFile(f *testing.F) {
	f.Add("#1\nls\n#2\na\nb\n", true, 5)
	f.Add("# x\n#1 \n#", false, 3)
	f.Add("#1 st=000 lines=3 cwd=/\na\n#2 st=1 cwd=/\nb", false, 30)
	f.Fuzz(func(t *testing.T, data string, stamps bool, split int) {
		path := filepath.Join(t.TempDir(), "history")
		os.WriteFile(path, []byte(data), 0o600)
		h := New(path)
		h.stamps = stamps
		h.Refresh()
		for _, e := range h.Entries() {
			if s, ok := h.Suggest(e.Cmd[:1], "/"); ok && !strings.HasPrefix(s, e.Cmd[:1]) {
				t.Errorf("suggested %q for %q", s, e.Cmd[:1])
			}
		}
		// saving a command leaves what is there
		unlock := h.Begin()
		bashAppends(path, "new")
		if err := h.Commit(Entry{Cmd: "new", Cwd: "/"}); err != nil {
			t.Fatal(err)
		}
		unlock()
		b, _ := os.ReadFile(path)
		if data != "" && !strings.HasSuffix(data, "\n") {
			data += "\n"
		}
		if string(b) != data+"#1700000000 st=000 cwd=/\nnew\n" {
			t.Errorf("file %q", b)
		}
	})
}
