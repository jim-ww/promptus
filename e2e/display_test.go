// SPDX-License-Identifier: GPL-3.0-only

package e2e

import (
	"strings"
	"testing"
)

// unwrapped is the screen with its lines joined: what the wrapped lines show.
func unwrapped(sc string, cols int) string {
	var b strings.Builder
	for _, l := range strings.Split(sc, "\n") {
		b.WriteString(l + strings.Repeat(" ", max(0, cols-len([]rune(l)))))
	}
	return strings.TrimRight(b.String(), " ")
}

func TestResizeWhileEditing(t *testing.T) {
	s := start(t, opts{})
	s.clear()
	word := "echo " + strings.Repeat("abcdefghij", 10) // wraps at 80 columns
	s.typ(word)
	s.waitFor("abc\ndefghij")
	s.tmux("resize-window", "-x", "40", "-y", "24")
	s.typ("XY")
	want := "$ " + word + "XY"
	s.wait("the line wrapped at 40 columns", func(sc string) bool {
		return unwrapped(sc, 40) == want
	})
	if x, y := s.cursor(); x != len(want)%40 || y != len(want)/40 {
		t.Errorf("cursor at %d,%d, want %d,%d", x, y, len(want)%40, len(want)/40)
	}
	s.tmux("resize-window", "-x", "100", "-y", "24") // wider again
	s.typ(" | wc -c")
	s.keys("Enter")
	s.waitFor("\n103\n$")
}

func TestWideCharactersAtTheWrap(t *testing.T) {
	s := start(t, opts{})
	s.clear()
	// "$ echo ab" is 9 columns; the 36th wide character would need columns
	// 79 and 80, so the terminal puts it on the next row
	s.typ("echo ab" + strings.Repeat("中", 40))
	s.waitFor("中\n中")
	if x, y := s.cursor(); x != 10 || y != 1 {
		t.Errorf("cursor at %d,%d, want 10,1", x, y)
	}
	// edit across the wrap: before the 36th character
	for range 5 {
		s.keys("Left")
	}
	s.typ("x")
	s.keys("End")
	s.typ(" z | sed s/中/c/g")
	s.keys("Enter")
	s.waitFor("\nab" + strings.Repeat("c", 35) + "x" + strings.Repeat("c", 5) + " z\n")
	s.waitLast("$")
}

func TestLargePaste(t *testing.T) {
	s := start(t, opts{})
	s.clear()
	s.tmux("set-buffer", "printf %s "+strings.Repeat("a", 5000)+" | wc -c")
	s.tmux("paste-buffer", "-p", "-d")
	s.waitFor(strings.Repeat("a", 60))
	s.keys("Enter")
	s.waitFor("\n5000\n$")
}

func TestMultiLinePaste(t *testing.T) {
	s := start(t, opts{})
	s.clear()
	s.tmux("set-buffer", "echo one\necho two")
	s.tmux("paste-buffer", "-p", "-d")
	s.waitFor("$ echo one\necho two")
	if strings.Contains(s.screen(), "\none\n") {
		t.Fatal("pasted lines ran before Enter")
	}
	s.keys("Enter")
	s.waitFor("\none\ntwo\n$")
}

func TestErrorHighlighting(t *testing.T) {
	s := start(t, opts{})
	s.typ("cd nodir; cat <nofile; echo $HOME $UNSET_X)")
	s.waitLast("$ cd nodir; cat <nofile; echo $HOME $UNSET_X)")
	sc := s.tmux("capture-pane", "-p", "-e")
	for _, red := range []string{"nodir", "nofile", "$UNSET_X)"} { // the ) too
		if !strings.Contains(sc, "\x1b[31m"+red) {
			t.Errorf("%q not red in %q", red, sc)
		}
	}
	if strings.Contains(sc, "\x1b[31m$HOME") {
		t.Errorf("$HOME red in %q", sc)
	}
}
