// SPDX-License-Identifier: GPL-3.0-only

package history

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var benchWords = strings.Fields("git status commit -m ls -la cd docs go test ./... nix build grep -rn TODO internal echo hello make docker run kubectl get pods")

// benchStore writes a file of n entries in a few directories.
func benchStore(b *testing.B, n int) string {
	r := rand.New(rand.NewSource(1))
	var sb strings.Builder
	for i := 0; i < n; i++ {
		var w []string
		for j := 0; j < 1+r.Intn(6); j++ {
			w = append(w, benchWords[r.Intn(len(benchWords))])
		}
		fmt.Fprintf(&sb, "#%d st=000 cwd=/home/u/p%d\n%s %d\n", 1790000000+i, r.Intn(20), strings.Join(w, " "), i)
	}
	path := filepath.Join(b.TempDir(), "history")
	os.WriteFile(path, []byte(sb.String()), 0o600)
	return path
}

// BenchmarkLoad100k is what a session does at startup: read the file and
// build the suggestion indexes.
func BenchmarkLoad100k(b *testing.B) {
	path := benchStore(b, 100000)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		h := New(path)
		h.Refresh()
		h.Prepare()
	}
}

func BenchmarkSuggest100k(b *testing.B) {
	h := New(benchStore(b, 100000))
	h.Refresh()
	for _, prev := range []string{"", "never run"} { // a previous command that no entry follows: the longest scan
		h.sessionLast = prev
		for _, q := range []string{"g", "git st", "nomatch", "ls -la docs", "make 9"} {
			b.Run(fmt.Sprintf("%s/prev=%v", q, prev != ""), func(b *testing.B) {
				for i := 0; i < b.N; i++ {
					h.cache.valid = false
					h.Suggest(q, "/home/u/p3")
				}
			})
		}
	}
}
