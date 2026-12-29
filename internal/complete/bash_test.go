// SPDX-License-Identifier: GPL-3.0-only

package complete

import (
	"fmt"
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"

	"github.com/jim-ww/promptus/internal/tty/ttytest"
)

// TestPrepareAgainstBash compares the completion request for random lines
// with what bash passes to a completion function. Left out, as they differ:
// lines starting with a redirection and newlines in the line.
func TestPrepareAgainstBash(t *testing.T) {
	sh := ttytest.StartBash(t, `
__report() {
	printf '%s\0' call "$2" "$3" "$COMP_LINE" "$COMP_POINT" "$COMP_CWORD" "${#COMP_WORDS[@]}" "${COMP_WORDS[@]}" >&3
	COMPREPLY=()
}
complete -D -F __report
printf '%s\0' "$COMP_WORDBREAKS" >&3`)
	pieces := []string{" ", " a", " b", " --opt=", "a:b", " | cmd ", " && cmd ", "; cmd ", " $(", ")", " 'a b' ", ` "c d" `, " '", ` "`,
		` \ x`, " $x", " ${y}", " $'q' ", " `ls` ", " > ", " 2>f ", " <f", "~/", "/", "*", "=", "é"}
	rng := rand.New(rand.NewPCG(1, 1))
	for range 1500 {
		line := "cmd "
		for range 1 + rng.IntN(5) {
			line += pieces[rng.IntN(len(pieces))]
		}
		want := bashRequest(t, sh, line)
		got := "none"
		r := []rune(line)
		if req, ok := Prepare(r, len(r), sh.Reports[0]); ok && strings.Contains(req.Steps, "c") {
			got = request(req.Text, req.Prev, req.Line, strconv.Itoa(req.CompPoint()), strconv.Itoa(req.CWord), req.Words)
		}
		if got != want {
			t.Errorf("%q:\n got  %s\n want %s", line, got, want)
		}
	}
}

func request(text, prev, line, point, cword string, words []string) string {
	return fmt.Sprintf("text=%q prev=%q line=%q point=%s cword=%s words=%q", text, prev, line, point, cword, words)
}

// bashRequest is the first call of the completion function for Tab at the
// end of line, "none" without one.
func bashRequest(t *testing.T, sh *ttytest.Bash, line string) string {
	sh.Set(line, len([]rune(line)))
	sh.Type("\t" + ttytest.GetLine)
	first := "none"
	for sh.Next(t) == "call" {
		text, prev, cl, point, cword := sh.Next(t), sh.Next(t), sh.Next(t), sh.Next(t), sh.Next(t)
		n, _ := strconv.Atoi(sh.Next(t))
		words := make([]string, n)
		for i := range words {
			words[i] = sh.Next(t)
		}
		if first == "none" {
			first = request(text, prev, cl, point, cword, words)
		}
	}
	sh.Next(t) // the line
	sh.Next(t)
	return first
}
