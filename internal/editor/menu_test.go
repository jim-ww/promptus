// SPDX-License-Identifier: GPL-3.0-only

package editor

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jim-ww/promptus/internal/complete"
	"github.com/jim-ww/promptus/internal/fuzzy"
	"github.com/jim-ww/promptus/internal/history"
)

var sgr = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func plain(lines []string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = strings.TrimRight(sgr.ReplaceAllString(l, ""), " ")
	}
	return out
}

func cands(names ...string) []complete.Candidate {
	var cs []complete.Candidate
	for _, n := range names {
		cs = append(cs, complete.Candidate{Insert: n, Display: n})
	}
	return cs
}

func TestMenuLines(t *testing.T) {
	th := NewTheme(nil)
	tests := []struct {
		name    string
		cands   []string
		sel     int
		cols    int
		maxRows int
		want    []string
	}{
		{"columns", []string{"a", "b", "c", "d", "e"}, -1, 20, 5, []string{"a  b  c  d  e"}},
		{"column-major", []string{"aaaaaa", "b", "c", "d"}, -1, 12, 5, []string{"aaaaaa  c", "b       d"}},
		{"one column", []string{"aaaaaaaaaa", "bbbbbbbbbb"}, -1, 12, 5, []string{"aaaaaaaaaa", "bbbbbbbbbb"}},
		{"truncated", []string{"aaaaaaaaaaaaaaa"}, -1, 8, 5, []string{"aaaaa…"}}, // room for the gap,
		{"footer", []string{"aaaaaaaaaa", "b", "c", "d"}, -1, 12, 3, []string{"aaaaaaaaaa", "b", "rows 1–2 of 4 (4 items)"}},
		{"scrolled to the selection", []string{"aaaaaaaaaa", "b", "c", "d"}, 3, 12, 3, []string{"c", "d", "rows 3–4 of 4 (4 items)"}},
	}
	for _, tt := range tests {
		m := &menu{cands: cands(tt.cands...), sel: tt.sel}
		if got := plain(m.lines(tt.cols, tt.maxRows, &th)); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
	// scrolling back up
	m := &menu{cands: cands("aaaaaaaaaa", "b", "c", "d"), sel: 3}
	m.lines(12, 3, &th)
	m.sel = 0
	if got := plain(m.lines(12, 3, &th)); got[0] != "aaaaaaaaaa" {
		t.Errorf("got %q", got)
	}
}

func TestMenuMarksSelectionAndDirs(t *testing.T) {
	th := NewTheme(nil)
	cs := cands("a", "b")
	cs[1].Dir = true
	m := &menu{cands: cs, sel: 0}
	l := m.lines(20, 5, &th)[0]
	if !strings.HasPrefix(l, th[stSelected]+"a") || !strings.Contains(l, th[stDir]+"b") {
		t.Errorf("got %q", l)
	}
}

func TestTruncate(t *testing.T) {
	for _, tt := range []struct {
		s    string
		w    int
		want string
	}{
		{"abc", 3, "abc"},
		{"abcd", 3, "ab…"},
		{"日本語", 4, "日…"},
		{"日本語", 6, "日本語"},
	} {
		if got := truncate(tt.s, tt.w); got != tt.want {
			t.Errorf("truncate(%q, %d) = %q, want %q", tt.s, tt.w, got, tt.want)
		}
	}
}

func TestAge(t *testing.T) {
	now := int64(1_000_000_000)
	for _, tt := range []struct {
		d    int64
		want string
	}{
		{-5, "0s"}, {42, "42s"}, {300, "5m"}, {3 * 3600, "3h"}, {2 * 86400, "2d"},
		{6 * 7 * 86400, "6w"}, {400 * 86400, "1y"},
	} {
		if got := age(now, now-tt.d); got != tt.want {
			t.Errorf("age %ds = %q, want %q", tt.d, got, tt.want)
		}
	}
	if got := age(now, 0); got != "" {
		t.Errorf("unknown time: %q", got)
	}
}

func TestResultLine(t *testing.T) {
	th := NewTheme(nil)
	r := fuzzy.Result{Text: "for i in 1; do\n\techo $i\ndone\n"}
	got := sgr.ReplaceAllString(resultLine(r, nil, "3h", 30, false, &th), "")
	if got != "  for i in 1; do↵ echo $…  3h" {
		t.Errorf("got %q", got)
	}
	got = sgr.ReplaceAllString(resultLine(fuzzy.Result{Text: "ls"}, nil, "", 30, true, &th), "")
	if got != "▌ ls" {
		t.Errorf("selected: got %q", got)
	}
	if l := resultLine(fuzzy.Result{Text: "ls"}, []int{1}, "", 30, false, &th); !strings.Contains(l, th[stMatch]+"s") {
		t.Errorf("match not emphasized: %q", l)
	}
}

func TestSearchLines(t *testing.T) {
	th := NewTheme(nil)
	h := history.New(filepath.Join(t.TempDir(), "history"))
	now := time.Now().Unix()
	for i := range 15 {
		h.Add(history.Entry{Cmd: "cmd " + strconv.Itoa(i), Time: now - 60})
	}
	e := &Editor{hist: h}
	e.startSearch()
	e.search.query, e.search.qpos = []rune("cmd"), 3
	e.search.update(e)
	lines, cursor := e.search.lines(40, 5, &th)
	got := plain(lines)
	if len(got) != 5 || got[0] != "  history ❯ cmd  15/15" || !strings.HasPrefix(got[1], "▌ cmd 14") || !strings.HasSuffix(got[1], "1m") {
		t.Errorf("got %q", got)
	}
	if cursor != 2+len([]rune(searchLabel))+3 {
		t.Errorf("cursor %d", cursor)
	}
	e.search.sel = 10 // scrolls to keep the selection visible
	got = plain(first(e.search.lines(40, 5, &th)))
	if !strings.HasPrefix(got[4], "▌ cmd 4") {
		t.Errorf("got %q", got)
	}
}

func first[T, U any](t T, _ U) T { return t }

func TestInputrcPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("INPUTRC", "")
	if got := inputrcPath(); got != "/etc/inputrc" {
		t.Errorf("without ~/.inputrc: %q", got)
	}
	rc := filepath.Join(home, ".inputrc")
	os.WriteFile(rc, []byte("\"\\C-t\": kill-word\n"), 0o600)
	if got := inputrcPath(); got != rc {
		t.Errorf("got %q", got)
	}
	if got := LoadInputrc(false).Bindings["C-t"]; got != "kill-word" {
		t.Errorf("binding %q", got)
	}
	t.Setenv("INPUTRC", "/x/rc")
	if got := inputrcPath(); got != "/x/rc" {
		t.Errorf("$INPUTRC: %q", got)
	}
}
