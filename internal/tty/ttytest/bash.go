// SPDX-License-Identifier: GPL-3.0-only

package ttytest

import (
	"bufio"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Bash is a plain interactive bash on a pseudo-terminal, without promptus:
// what it does with a line is what promptus is compared to.
type Bash struct {
	tty   *os.File
	lines *os.File      // lines for Set
	out   *bufio.Reader // NUL-terminated strings the rc writes to fd 3
	outF  *os.File
	// Reports are the strings the rc wrote to fd 3
	Reports []string
}

// Keys bound in every keymap: C-\ sets the line, C-^ reports line and point.
const bashRC = `PS1='$ ' HISTFILE=
stty intr undef quit undef susp undef start undef stop undef lnext undef werase undef kill undef
__set() { IFS= read -r -d '' -u 4 READLINE_LINE; IFS= read -r -d '' -u 4 READLINE_POINT; }
__get() { printf 'line\0%s\0%s\0' "$READLINE_LINE" "$READLINE_POINT" >&3; }
for m in emacs vi-insert vi-command; do
	bind -m $m -x '"\C-\\": __set'
	bind -m $m -x '"\C-^": __get'
done
`

// StartBash starts bash with rc run after the bindings; it is skipped
// without a bash 5.3, which the results of older ones may differ from.
func StartBash(t testing.TB, rc string) *Bash {
	t.Helper()
	if v, err := exec.Command("bash", "-c", "echo $BASH_VERSION").Output(); err != nil || !strings.HasPrefix(string(v), "5.3") {
		t.Skip("needs bash 5.3")
	}
	m, s := Open(t, 200, 24)
	dir := t.TempDir()
	file := filepath.Join(dir, "rc")
	if err := os.WriteFile(file, []byte(bashRC+rc+"\nprintf 'ready\\0' >&3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	linesR, linesW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "--noprofile", "--rcfile", file, "-i")
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + dir, "PATH=" + os.Getenv("PATH"), "TERM=xterm", "LANG=C.UTF-8", "INPUTRC=/dev/null"}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = s, s, s
	cmd.ExtraFiles = []*os.File{outW, linesR}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	outW.Close()
	linesR.Close()
	go io.Copy(io.Discard, m)
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
		outR.Close()
		linesW.Close()
	})
	b := &Bash{tty: m, lines: linesW, out: bufio.NewReader(outR), outF: outR}
	for {
		r := b.Next(t)
		if r == "ready" {
			break
		}
		b.Reports = append(b.Reports, r)
	}
	return b
}

// Set replaces the line; point is in characters.
func (b *Bash) Set(line string, point int) {
	b.lines.WriteString(line + "\x00" + strconv.Itoa(point) + "\x00")
	b.Type("\x1c")
}

// GetLine is the key that reports "line", the line and the point.
const GetLine = "\x1e"

// Type sends terminal input.
func (b *Bash) Type(s string) { b.tty.WriteString(s) }

// Line returns the line and the point.
func (b *Bash) Line(t testing.TB) (line string, point int) {
	t.Helper()
	b.Type(GetLine)
	if s := b.Next(t); s != "line" {
		t.Fatalf("bash: got %q", s)
	}
	line = b.Next(t)
	point, _ = strconv.Atoi(b.Next(t))
	return line, point
}

// Next is the next string bash wrote to fd 3.
func (b *Bash) Next(t testing.TB) string {
	t.Helper()
	b.outF.SetReadDeadline(time.Now().Add(10 * time.Second))
	s, err := b.out.ReadString(0)
	if err != nil {
		t.Fatalf("bash: %v after %q", err, s)
	}
	return strings.TrimSuffix(s, "\x00")
}
