// Package editor implements the interactive line editor.
package editor

import (
	"bytes"
	"strconv"
	"strings"
	"unicode"

	"promptus/internal/tty"
)

// Completer returns candidates for the word at point.
type Completer func(line string, point int) (cands []string, err error)

type Editor struct {
	tty      *tty.TTY
	complete Completer
	commands func(name string) bool

	prompt      string // last line of the prompt, without \001/\002 markers
	promptWidth int
	buf         []rune
	pos         int
	cols        int
	below       []string // lines shown under the input (completion list)
	out         bytes.Buffer
}

func New(t *tty.TTY, complete Completer, commands func(string) bool) *Editor {
	return &Editor{tty: t, complete: complete, commands: commands}
}

// Edit takes over the terminal. bash has cleared the prompt's last line and
// left the cursor at its column 0; prompt is the expanded prompt, line and
// point readline's buffer. It returns the final line, whether it was accepted
// (false: cancelled), and an escape sequence that repaints the accepted line
// highlighted once readline has redrawn it plain (printed through PS0).
func (e *Editor) Edit(prompt, line string, point int) (string, bool, string, error) {
	if i := strings.LastIndexByte(prompt, '\n'); i >= 0 {
		prompt = prompt[i+1:]
	}
	e.prompt, e.promptWidth = visible(prompt)
	e.buf = []rune(line)
	e.pos = min(max(point, 0), len(e.buf))
	e.below = nil
	e.cols, _ = e.tty.Size()

	if err := e.tty.Raw(); err != nil {
		return line, true, "", err
	}
	defer e.tty.Restore()
	e.render()

	for {
		k, err := readKey(e.tty)
		if err != nil {
			e.finish()
			return line, true, "", err
		}
		e.below = nil
		switch k.Name {
		case "enter":
			e.finish()
			return string(e.buf), true, e.overlay(), nil
		case "C-c":
			e.finish()
			return "", false, "", nil
		case "paste-start":
			e.paste()
		case "tab":
			e.doComplete()
		default:
			e.handle(k)
		}
		e.render()
	}
}

func (e *Editor) handle(k Key) {
	if k.Rune != 0 {
		e.insert(k.Rune)
		return
	}
	switch k.Name {
	case "left", "C-b":
		e.pos = max(e.pos-1, 0)
	case "right", "C-f":
		e.pos = min(e.pos+1, len(e.buf))
	case "home", "C-a":
		e.pos = 0
	case "end", "C-e":
		e.pos = len(e.buf)
	case "backspace", "C-h":
		if e.pos > 0 {
			e.buf = append(e.buf[:e.pos-1], e.buf[e.pos:]...)
			e.pos--
		}
	case "delete", "C-d":
		if e.pos < len(e.buf) {
			e.buf = append(e.buf[:e.pos], e.buf[e.pos+1:]...)
		}
	case "C-u":
		e.buf = append([]rune{}, e.buf[e.pos:]...)
		e.pos = 0
	case "C-k":
		e.buf = e.buf[:e.pos]
	case "C-w", "M-backspace":
		i := e.pos
		for i > 0 && unicode.IsSpace(e.buf[i-1]) {
			i--
		}
		for i > 0 && !unicode.IsSpace(e.buf[i-1]) {
			i--
		}
		e.buf = append(e.buf[:i], e.buf[e.pos:]...)
		e.pos = i
	case "M-b", "C-left":
		e.pos = wordLeft(e.buf, e.pos)
	case "M-f", "C-right":
		e.pos = wordRight(e.buf, e.pos)
	}
}

func (e *Editor) insert(r ...rune) {
	e.buf = append(e.buf[:e.pos], append(r, e.buf[e.pos:]...)...)
	e.pos += len(r)
}

func (e *Editor) paste() {
	var b []byte
	for {
		c, _, err := e.tty.ReadByteTimeout(-1)
		if err != nil {
			break
		}
		b = append(b, c)
		if bytes.HasSuffix(b, []byte("\x1b[201~")) {
			b = b[:len(b)-6]
			break
		}
	}
	s := strings.ReplaceAll(string(b), "\r\n", "\n")
	e.insert([]rune(strings.ReplaceAll(s, "\r", "\n"))...)
}

func (e *Editor) doComplete() {
	cands, err := e.complete(string(e.buf), e.pos)
	if err != nil || len(cands) == 0 {
		return
	}
	start := e.pos
	for start > 0 && !unicode.IsSpace(e.buf[start-1]) {
		start--
	}
	word := string(e.buf[start:e.pos])
	prefix := commonPrefix(cands)
	if len(cands) == 1 {
		prefix += " "
	}
	if len(prefix) > len(word) && strings.HasPrefix(prefix, word) {
		e.insert([]rune(prefix[len(word):])...)
	}
	if len(cands) > 1 {
		e.below = []string{strings.Join(cands, "  ")}
	}
}

// finish clears everything from the prompt row down and leaves the cursor at
// its column 0, where readline redraws the prompt and the final line.
func (e *Editor) finish() {
	e.tty.Write([]byte("\r\x1b[J"))
}

// overlay moves up over the plain line readline printed on accept, repaints
// it highlighted, and returns to where the command's output starts.
func (e *Editor) overlay() string {
	if strings.ContainsRune(string(e.buf), '\n') {
		return "" // multi-row rendering not handled yet
	}
	return "\x1b[1A\r" + e.prompt + highlight(e.buf, e.commands) + "\x1b[K\r\n"
}

// render draws the prompt's last line and the buffer on a single row.
// Wrapping and multi-line buffers are not handled yet.
func (e *Editor) render() {
	e.out.Reset()
	e.out.WriteString("\x1b[?25l\r")
	e.out.WriteString(e.prompt)
	e.out.WriteString(highlight(e.buf, e.commands))
	e.out.WriteString("\x1b[J")
	for _, l := range e.below {
		e.out.WriteString("\r\n")
		e.out.WriteString(l)
		e.out.WriteString("\x1b[K")
	}
	if n := len(e.below); n > 0 {
		e.out.WriteString("\x1b[" + strconv.Itoa(n) + "A")
	}
	e.out.WriteString("\r")
	e.moveRight(e.promptWidth + width(e.buf[:e.pos]))
	e.out.WriteString("\x1b[?25h")
	e.tty.Write(e.out.Bytes())
}

func (e *Editor) moveRight(n int) {
	if n > 0 {
		e.out.WriteString("\x1b[" + strconv.Itoa(n) + "C")
	}
}

// width is the display width; wide characters are not handled yet.
func width(r []rune) int { return len(r) }

func wordLeft(b []rune, i int) int {
	for i > 0 && !isWord(b[i-1]) {
		i--
	}
	for i > 0 && isWord(b[i-1]) {
		i--
	}
	return i
}

func wordRight(b []rune, i int) int {
	for i < len(b) && !isWord(b[i]) {
		i++
	}
	for i < len(b) && isWord(b[i]) {
		i++
	}
	return i
}

func isWord(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

func commonPrefix(s []string) string {
	p := s[0]
	for _, x := range s[1:] {
		for !strings.HasPrefix(x, p) {
			p = p[:len(p)-1]
		}
	}
	return p
}

// visible strips readline's \001/\002 markers from a prompt line and returns
// it with its display width. Text between the markers and escape sequences
// outside them take no space.
func visible(p string) (string, int) {
	var b strings.Builder
	w, hidden := 0, false
	for i := 0; i < len(p); i++ {
		switch c := p[i]; {
		case c == 1:
			hidden = true
		case c == 2:
			hidden = false
		case c == 0x1b:
			j := i + 1
			if j < len(p) && p[j] == '[' {
				for j++; j < len(p) && (p[j] < 0x40 || p[j] > 0x7e); j++ {
				}
			}
			end := min(j+1, len(p))
			b.WriteString(p[i:end])
			i = end - 1
		default:
			b.WriteByte(c)
			if !hidden && (c < 0x80 || c >= 0xc0) {
				w++
			}
		}
	}
	return b.String(), w
}
