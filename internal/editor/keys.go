package editor

import (
	"unicode/utf8"

	"promptus/internal/tty"
)

type Key struct {
	Rune rune   // printable character, 0 for named keys
	Name string // "C-a", "M-f", "left", "enter", ...
}

const escTimeoutMs = 25

func readKey(t *tty.TTY) (Key, error) {
	b, _, err := t.ReadByteTimeout(-1)
	if err != nil {
		return Key{}, err
	}
	switch {
	case b == 0x1b:
		return readEsc(t)
	case b == '\r' || b == '\n':
		return Key{Name: "enter"}, nil
	case b == '\t':
		return Key{Name: "tab"}, nil
	case b == 0x7f || b == 0x08:
		return Key{Name: "backspace"}, nil
	case b < 0x20:
		return Key{Name: "C-" + string(rune(b+'a'-1))}, nil
	case b < 0x80:
		return Key{Rune: rune(b)}, nil
	}
	// UTF-8 sequence
	buf := []byte{b}
	for !utf8.FullRune(buf) && len(buf) < utf8.UTFMax {
		c, ok, err := t.ReadByteTimeout(escTimeoutMs)
		if err != nil {
			return Key{}, err
		}
		if !ok {
			break
		}
		buf = append(buf, c)
	}
	r, _ := utf8.DecodeRune(buf)
	return Key{Rune: r}, nil
}

func readEsc(t *tty.TTY) (Key, error) {
	b, ok, err := t.ReadByteTimeout(escTimeoutMs)
	if err != nil {
		return Key{}, err
	}
	if !ok {
		return Key{Name: "esc"}, nil
	}
	if b != '[' && b != 'O' {
		if b >= 0x20 && b < 0x7f {
			return Key{Name: "M-" + string(rune(b))}, nil
		}
		if b == 0x7f {
			return Key{Name: "M-backspace"}, nil
		}
		return Key{Name: "esc"}, nil
	}
	// CSI / SS3: parameters then a final byte in 0x40..0x7e
	var params []byte
	for {
		c, ok, err := t.ReadByteTimeout(escTimeoutMs)
		if err != nil {
			return Key{}, err
		}
		if !ok {
			return Key{Name: "esc"}, nil
		}
		if c >= 0x40 && c <= 0x7e {
			return Key{Name: csiName(string(params), c)}, nil
		}
		params = append(params, c)
	}
}

func csiName(params string, final byte) string {
	switch final {
	case 'A':
		return "up"
	case 'B':
		return "down"
	case 'C':
		return modName(params) + "right"
	case 'D':
		return modName(params) + "left"
	case 'Z':
		return "shift-tab"
	case 'H':
		return "home"
	case 'F':
		return "end"
	case '~':
		switch params {
		case "1", "7":
			return "home"
		case "4", "8":
			return "end"
		case "3":
			return "delete"
		case "200":
			return "paste-start"
		}
	}
	return "unknown"
}

// modName maps xterm modifier parameters ("1;3" = Alt, "1;5" = Ctrl).
func modName(params string) string {
	switch params {
	case "1;3":
		return "M-"
	case "1;5":
		return "C-"
	}
	return ""
}
