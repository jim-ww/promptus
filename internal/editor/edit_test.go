// SPDX-License-Identifier: GPL-3.0-only

package editor

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jim-ww/promptus/internal/history"
	"github.com/jim-ww/promptus/internal/tty"
	"github.com/jim-ww/promptus/internal/tty/ttytest"
)

// pause in test input waits longer than the Esc timeout.
const pause = "\x00"

// edit is the result of runEdit.
type edit struct {
	line, out, ps0 string
	outcome        Outcome
}

// runEdit runs Edit on a pseudo-terminal, typing input; the input must end
// the edit.
func runEdit(t *testing.T, sh Shell, hist []string, line, key, input string) edit {
	t.Helper()
	m, s := ttytest.Open(t, 40, 10)
	tt, err := tty.New(s)
	if err != nil {
		t.Fatal(err)
	}
	if sh.IsCommand == nil {
		sh.IsCommand = func(name string) bool { return name == "echo" }
	}
	if sh.Cwd == "" {
		sh.Cwd = t.TempDir()
	}
	h := history.New(filepath.Join(t.TempDir(), "history"))
	for _, c := range hist {
		h.Add(history.Entry{Cmd: c})
	}
	e := New(tt, h)
	tt.Raw() // the input is not echoed or translated before Edit takes over
	var out bytes.Buffer
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); io.Copy(&out, m) }()
	go func() {
		for i, chunk := range strings.Split(input, pause) {
			if i > 0 {
				time.Sleep(4 * escTimeoutMs * time.Millisecond)
			}
			m.Write([]byte(chunk))
		}
	}()
	l, o, ps0, err := e.Edit(sh, "$ ", line, len([]rune(line)), key)
	if err != nil {
		t.Fatal(err)
	}
	s.Close() // ends the copy
	wg.Wait()
	return edit{l, out.String(), ps0, o}
}

func TestEditOutcomes(t *testing.T) {
	tests := []struct {
		name, line, key, input string
		want                   string
		outcome                Outcome
	}{
		{"accept", "", "", "echo hi\r", "echo hi", Accept},
		{"cancel", "abc", "", "\x03", "", Cancel},
		{"eof", "", "", "\x04", "", EOF},
		{"start key", "", "up", "\r", "old", Accept},
		{"start key accepts", "", "C-o", "", "", Accept},
	}
	for _, tt := range tests {
		sh := Shell{Bindings: map[string]string{"C-o": "accept-line"}}
		got := runEdit(t, sh, []string{"old"}, tt.line, tt.key, tt.input)
		if got.line != tt.want || got.outcome != tt.outcome {
			t.Errorf("%s: got %q %v, want %q %v", tt.name, got.line, got.outcome, tt.want, tt.outcome)
		}
	}
}

func TestEditKeys(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"fa", "fb", "fc", "debug_1.log", "debug_2.log"} {
		os.WriteFile(filepath.Join(dir, f), nil, 0o600)
	}
	hist := []string{"git status", "git commit", "ls"}
	tests := []struct {
		name, input string
		want        string
		shown       string // in the output
	}{
		{"paste", "\x1b[200~echo a\r\nb\rc\x1b[201~\r", "echo a\nb\nc", ""},
		{"wrap", strings.Repeat("x", 50) + "\r", strings.Repeat("x", 50), "$ " + strings.Repeat("x", 38) + "\r\r\n" + strings.Repeat("x", 12)},
		{"clear-screen", "a\x0cb\r", "ab", "\x1b[H\x1b[2J"},
		{"menu", "cat f\t\r", "cat f", "fb"},
		{"menu select", "cat f\t\t\t\r\r", "cat fb ", ""},
		{"menu back", "cat f\t\t\t\x1b[Z\r\r", "cat fa ", ""},
		{"menu wraps", "cat f\t\x1b[Z\r\r", "cat fc ", ""},
		{"menu columns", "cat f\t\x1b[C\x1b[C\x1b[C\x1b[D\r\r", "cat fb ", ""},
		{"menu cancel", "cat f\t\t\x1b" + pause + "\r", "cat f", ""},
		{"menu closes on typing", "cat f\tx\r", "cat fx", ""},
		{"menu inside names", "cat log\t\r", "cat log", "debug_2.log"},
		{"menu inside names select", "cat log\t\t\r\r", "cat debug_1.log ", ""},
		{"complete inside name", "cat _2\t\r", "cat debug_2.log ", ""},
		{"search", "\x12git\r\r", "git commit", "history ❯ git"},
		{"search older", "\x12git\x12\r\r", "git status", ""},
		{"search newer", "\x12git\x12\x10\r\r", "git commit", ""},
		{"search cancel", "x\x12git\x1b" + pause + "\r", "x", ""},
		{"search edit query", "\x12gix\x08t\x01\x06\x06\x06\r\r", "git commit", ""},
		{"search no match", "\x12zzz\r\r", "", "0/3"},
		{"search accept at end", "\x12ls\x06\r", "ls", ""},
		{"search ctrl-c", "\x12git\x03\r", "", ""},
	}
	for _, tt := range tests {
		got := runEdit(t, Shell{Cwd: dir}, hist, "", "", tt.input)
		if got.line != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got.line, tt.want)
		}
		if !strings.Contains(got.out, tt.shown) {
			t.Errorf("%s: %q not in %q", tt.name, tt.shown, got.out)
		}
	}
}

func TestEditShell(t *testing.T) {
	var widgetLine string
	var widgetPoint int
	widget := func(i int, line string, point int) (string, int) {
		widgetLine, widgetPoint = line, point
		return line + "!", 0
	}
	edited := func(text string, vi bool) (string, bool) { return text + " edited\n", true }
	failed := func(text string, vi bool) (string, bool) { return "", false }
	hist := []string{"echo hello world"}
	tests := []struct {
		name, line, input string
		sh                Shell
		want              string
		shown             string
	}{
		{"widget", "ab", "\x14\r", Shell{Widgets: map[string]int{"C-t": 0}, RunWidget: widget}, "ab!", ""},
		{"edit-and-execute", "ls", "\x18\x05", Shell{EditCommand: edited}, "ls edited", ""},
		{"edit-and-execute fails", "ls", "\x18\x05", Shell{EditCommand: failed}, "", ""},
		{"display-shell-version", "ls", "\x18v\r", Shell{Version: "5.3", Bindings: map[string]string{"C-x v": "display-shell-version"}}, "ls", "GNU bash, version 5.3"},
		{"clear-display", "ls", "\x18l\r", Shell{Bindings: map[string]string{"C-x l": "clear-display"}}, "ls", "\x1b[3J"},
		{"suggestion", "", "echo h\x1b[C\r", Shell{Autosuggest: true}, "echo hello world", "ello world"},
		{"suggestion word", "", "echo h\x1bf\r", Shell{Autosuggest: true}, "echo hello", ""},
		{"no suggestion mid-line", "", "echo h\x02\x1b[C\r", Shell{Autosuggest: true}, "echo h", ""},
		{"vi", "", "abc\x1b" + pause + "0x\r", Shell{Vi: true}, "bc", cursorBlock},
		{"vi cancel resets the cursor", "", "abc\x03", Shell{Vi: true}, "", cursorReset},
	}
	for _, tt := range tests {
		got := runEdit(t, tt.sh, hist, tt.line, "", tt.input)
		if got.line != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got.line, tt.want)
		}
		if !strings.Contains(got.out, tt.shown) {
			t.Errorf("%s: %q not in %q", tt.name, tt.shown, got.out)
		}
	}
	if widgetLine != "ab" || widgetPoint != 2 {
		t.Errorf("widget got %q %d", widgetLine, widgetPoint)
	}
}

func TestEditPS0(t *testing.T) {
	got := runEdit(t, Shell{}, nil, "", "", "echo hi\r")
	if !strings.Contains(got.ps0, "echo") {
		t.Errorf("PS0 overlay %q", got.ps0)
	}
	if got := runEdit(t, Shell{}, nil, "", "", "\x1b[200~echo a\necho b\x1b[201~\r"); got.line != "echo a\necho b" || !strings.Contains(got.ps0, "echo") {
		t.Errorf("multi-line PS0 overlay %q for %q", got.ps0, got.line)
	}
	got = runEdit(t, Shell{Continued: true}, nil, "", "", "done\r")
	if got.line != "done" {
		t.Errorf("got %q", got.line)
	}
}

func TestEditDropsTerminalReply(t *testing.T) {
	// readline swallowed "\x1b[" of a cursor position reply and the 2
	// started the editor
	got := runEdit(t, Shell{}, nil, "2", "", "4;1Rls\r")
	if got.line != "ls" {
		t.Errorf("got %q", got.line)
	}
	got = runEdit(t, Shell{}, nil, "2", "", "3\r") // typed
	if got.line != "23" {
		t.Errorf("got %q", got.line)
	}
}
