// SPDX-License-Identifier: GPL-3.0-only

package fuzzy

import (
	"fmt"
	"reflect"
	"testing"
)

func Match(query, text string) (score int, pos []int, ok bool) {
	qs, fold := parseQuery(query)
	return matchText(qs, text, nil, fold, true)
}

func Filter(query string, texts []string) []Result { return NewIndex(texts).Filter(query) }

func TestMatch(t *testing.T) {
	tests := []struct {
		query, text string
		ok          bool
		pos         []int
	}{
		{"", "anything", true, nil},
		{"gco", "git checkout", true, []int{0, 4, 9}},
		{"gco", "go", false, nil},
		{"GC", "git checkout", false, nil}, // uppercase: case-sensitive
		{"gc", "Git Checkout", true, []int{0, 4}},
		{"ls doc", "ls -la docs", true, []int{0, 1, 7, 8, 9}},
		{"ls zz", "ls -la docs", false, nil},
		{"ab", "xaxxab", true, []int{4, 5}}, // shortest window
	}
	for _, tt := range tests {
		_, pos, ok := Match(tt.query, tt.text)
		if ok != tt.ok || (ok && !reflect.DeepEqual(pos, tt.pos)) {
			t.Errorf("Match(%q, %q) = %v %v, want %v %v", tt.query, tt.text, pos, ok, tt.pos, tt.ok)
		}
	}
}

func BenchmarkFilter100k(b *testing.B) {
	cmds := []string{"make install", "ls -la docs", "go test ./...", "nix build .#default", "cd ~/Projects/go-shell", "echo $PATH | tr : x"}
	texts := make([]string, 100_000)
	for i := range texts {
		texts[i] = fmt.Sprintf("%s %d", cmds[i%len(cmds)], i)
	}
	ix := NewIndex(texts)
	for b.Loop() {
		ix.Filter("g")
		ix.Filter("gc")
		ix.Filter("gco")
	}
}

func TestIndexNarrowing(t *testing.T) {
	ix := NewIndex([]string{"git status", "go test", "grep x"})
	steps := []struct {
		query string
		n     int
	}{{"g", 3}, {"gs", 2}, {"g", 3}, {"go", 1}, {"go t", 1}, {"go z", 0}, {"G", 0}}
	for _, s := range steps {
		if got := len(ix.Filter(s.query)); got != s.n {
			t.Errorf("%q: %d results, want %d", s.query, got, s.n)
		}
	}
}

func TestRanking(t *testing.T) {
	tests := []struct {
		query string
		texts []string // newest first
		want  []string
	}{
		// word starts beat mid-word matches
		{"gch", []string{"magic hat", "git checkout main", "gcc main.c"}, []string{"git checkout main", "magic hat"}},
		// equal scores keep the newest first
		{"ls", []string{"ls b", "ls a"}, []string{"ls b", "ls a"}},
		// consecutive beats scattered
		{"main", []string{"m a i n", "git checkout main"}, []string{"git checkout main", "m a i n"}},
	}
	for _, tt := range tests {
		var order []string
		for _, r := range Filter(tt.query, tt.texts) {
			order = append(order, r.Text)
		}
		if fmt.Sprint(order) != fmt.Sprint(tt.want) {
			t.Errorf("%q:\n got  %q\n want %q", tt.query, order, tt.want)
		}
	}
}

func BenchmarkStart100k(b *testing.B) {
	texts := make([]string, 100_000)
	for i := range texts {
		texts[i] = fmt.Sprintf("git commit -m 'change number %d'", i)
	}
	for b.Loop() {
		NewIndex(texts).Filter("")
	}
}
