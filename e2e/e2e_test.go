// SPDX-License-Identifier: GPL-3.0-only

// Package e2e drives promptus in a real interactive bash inside tmux.
// Skipped when tmux or bash is missing, or with -short.
package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

var exe string // the promptus binary under test

func TestMain(m *testing.M) {
	code := 0
	if _, err := exec.LookPath("tmux"); err == nil {
		dir, _ := os.MkdirTemp("", "promptus-e2e")
		exe = filepath.Join(dir, "promptus")
		if out, err := exec.Command("go", "build", "-o", exe, "..").CombinedOutput(); err != nil {
			fmt.Fprintf(os.Stderr, "build: %v\n%s", err, out)
			os.Exit(1)
		}
		code = m.Run()
		os.RemoveAll(dir)
	} else {
		code = m.Run()
	}
	os.Exit(code)
}

var touchOnce sync.Once

// touchSources opens the module's sources: go test caches results by the
// files tests open, and the binary is built outside of its view.
func touchSources() {
	filepath.WalkDir("..", func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() && (d.Name() == "docs" || strings.HasPrefix(d.Name(), ".")) && path != ".." {
			return filepath.SkipDir
		}
		if ext := filepath.Ext(path); ext == ".go" || ext == ".bash" || d.Name() == "go.mod" {
			if f, err := os.Open(path); err == nil {
				f.Close()
			}
		}
		return nil
	})
}

// term is a bash session in a private tmux server.
type term struct {
	t    *testing.T
	sock string
	Dir  string // working directory of the shell, empty at start
	Home string
}

type opts struct {
	before  string // rc lines before the init line
	after   string // rc lines after it
	inputrc string
	history string // bash history file contents
}

func start(t *testing.T, o opts) *term {
	t.Helper()
	if testing.Short() || exe == "" {
		t.Skip("needs tmux")
	}
	touchOnce.Do(touchSources)
	t.Parallel()
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("needs bash")
	}
	// not t.TempDir: bash and the editor may still write while exiting
	root, err := os.MkdirTemp("", "promptus-e2e")
	if err != nil {
		t.Fatal(err)
	}
	s := &term{t: t, sock: filepath.Join(root, "tmux.sock"), Dir: filepath.Join(root, "work"), Home: filepath.Join(root, "home")}
	for _, d := range []string{s.Dir, s.Home, filepath.Join(root, "run"), filepath.Join(root, "state")} {
		os.MkdirAll(d, 0o700)
	}
	inputrc := filepath.Join(root, "inputrc")
	os.WriteFile(inputrc, []byte(o.inputrc), 0o600)
	histfile := filepath.Join(root, "bash_history")
	os.WriteFile(histfile, []byte(o.history), 0o600)
	rc := fmt.Sprintf(`PS1='$ '
PS2='> '
unset PROMPT_COMMAND
HISTFILE=%q
%s
eval "$(%q init bash)"
%s
`, histfile, o.before, exe, o.after)
	rcfile := filepath.Join(root, "rc")
	os.WriteFile(rcfile, []byte(rc), 0o600)

	env := []string{
		"HOME=" + s.Home, "PATH=" + os.Getenv("PATH"), "TERM=tmux-256color", "LANG=C.UTF-8",
		"XDG_RUNTIME_DIR=" + filepath.Join(root, "run"), "XDG_STATE_HOME=" + filepath.Join(root, "state"),
		"INPUTRC=" + inputrc, "PROMPTUS_BASH_COMPLETION=0", "PROMPTUS_LOG=" + filepath.Join(root, "log"),
	}
	cmd := "exec env -i " + shellQuote(env...) + " bash --noprofile --rcfile " + shellQuote(rcfile) + " -i"
	s.tmux("-f", "/dev/null", "new-session", "-d", "-x", "80", "-y", "24", "-c", s.Dir, cmd)
	t.Cleanup(func() {
		if t.Failed() {
			if log, err := os.ReadFile(filepath.Join(root, "log")); err == nil && len(log) > 0 {
				t.Logf("promptus log:\n%s", log)
			}
		}
		exec.Command("tmux", "-S", s.sock, "kill-server").Run()
		for i := 0; i < 50 && os.RemoveAll(root) != nil; i++ {
			time.Sleep(20 * time.Millisecond)
		}
	})
	s.waitLast("$")
	return s
}

func shellQuote(args ...string) string {
	q := make([]string, len(args))
	for i, a := range args {
		q[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
	}
	return strings.Join(q, " ")
}

func (s *term) tmux(args ...string) string {
	s.t.Helper()
	out, err := exec.Command("tmux", append([]string{"-S", s.sock}, args...)...).CombinedOutput()
	if err != nil {
		s.t.Fatalf("tmux %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// keys sends tmux key names (Enter, C-r, Left, ...).
func (s *term) keys(k ...string) {
	s.t.Helper()
	for _, key := range k {
		s.tmux("send-keys", key)
		time.Sleep(20 * time.Millisecond)
	}
}

// typ types text literally.
func (s *term) typ(text string) {
	s.t.Helper()
	s.tmux("send-keys", "-l", text)
	time.Sleep(20 * time.Millisecond)
}

// screen is the visible screen without trailing blank lines.
func (s *term) screen() string {
	out, err := exec.Command("tmux", "-S", s.sock, "capture-pane", "-p").CombinedOutput()
	if err != nil {
		return "(no screen: " + strings.TrimSpace(string(out)) + ")"
	}
	return strings.TrimRight(string(out), "\n ")
}

// cursor is the cursor position (column, row).
func (s *term) cursor() (int, int) {
	var x, y int
	fmt.Sscan(s.tmux("display", "-p", "#{cursor_x} #{cursor_y}"), &x, &y)
	return x, y
}

// waitCursor waits until the cursor is at column x, and row y unless -1.
func (s *term) waitCursor(x, y int) {
	s.t.Helper()
	s.wait(fmt.Sprintf("cursor at %d,%d", x, y), func(string) bool {
		cx, cy := s.cursor()
		return cx == x && (y < 0 || cy == y)
	})
}

func (s *term) wait(what string, ok func(screen string) bool) {
	s.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		sc := s.screen()
		if ok(sc) {
			return
		}
		if time.Now().After(deadline) {
			s.t.Fatalf("timeout waiting for %s; screen:\n%s", what, sc)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (s *term) waitFor(sub string) {
	s.t.Helper()
	s.wait(fmt.Sprintf("%q", sub), func(sc string) bool { return strings.Contains(sc, sub) })
}

// waitLast waits until the last screen line is want.
func (s *term) waitLast(want string) {
	s.t.Helper()
	s.wait(fmt.Sprintf("last line %q", want), func(sc string) bool {
		lines := strings.Split(sc, "\n")
		return strings.TrimRight(lines[len(lines)-1], " ") == want
	})
}

// run types a command, runs it and waits for the next prompt.
func (s *term) run(cmd string) {
	s.t.Helper()
	s.typ(cmd)
	s.keys("Enter")
	s.waitLast("$")
}

// clear clears the screen with a command, so only what follows is on it.
func (s *term) clear() {
	s.t.Helper()
	s.run("clear")
	s.wait("cleared", func(sc string) bool { return sc == "$" })
}

func runQuiet(name string, args ...string) error {
	return exec.Command(name, args...).Run()
}
