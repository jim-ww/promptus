// SPDX-License-Identifier: GPL-3.0-only

package editor

import (
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jim-ww/promptus/internal/tty"
)

type Key struct {
	Rune rune   // printable character, 0 for named keys
	Name string // "C-a", "M-f", "left", "enter", "resize", ...
	raw  byte   // the byte of a backspace key
}

func lastByte(k Key) byte { return k.raw }

// eraseByte is the tty's erase character (VERASE): what Backspace sends.
var eraseByte byte = 0x7f

// eraseKey names the backspace byte that is not the erase character
// Ctrl+Backspace, which it is in most terminals; for typed keys and for key
// sequences in bindings alike.
func eraseKey(k Key) Key {
	if k.Name == "backspace" && lastByte(k) != eraseByte {
		k.Name = "C-backspace"
	}
	return k
}

// String names the key for bindings; the space key is SPC, so key sequences
// can be named with space-separated key names.
func (k Key) String() string {
	if k.Rune == ' ' {
		return "SPC"
	}
	if k.Rune != 0 {
		return string(k.Rune)
	}
	return k.Name
}

const escTimeoutMs = 25

// byteSource yields input bytes; ok is false when none arrives within
// timeoutMs (negative: wait forever).
type byteSource interface {
	ReadByteTimeout(timeoutMs int) (b byte, ok bool, err error)
}

func readKey(t *tty.TTY) (Key, error) {
	k, err := decodeKey(t)
	// Backspace sends the erase character; the other of ^? and ^H is
	// Ctrl+Backspace in most terminals
	if err == nil {
		k = eraseKey(k)
	}
	if errors.Is(err, tty.ErrResize) {
		return Key{Name: "resize"}, nil
	}
	return k, err
}

func decodeKey(src byteSource) (Key, error) {
	b, _, err := src.ReadByteTimeout(-1)
	if err != nil {
		return Key{}, err
	}
	switch {
	case b == 0x1b:
		return decodeEsc(src)
	case b == '\r' || b == '\n':
		return Key{Name: "enter"}, nil
	case b == '\t':
		return Key{Name: "tab"}, nil
	case b == 0x7f:
		return Key{Name: "backspace", raw: 0x7f}, nil
	case b == 0x08:
		return Key{Name: "backspace", raw: 0x08}, nil
	case b == 0:
		return Key{Name: "C-space"}, nil
	case b < 0x20:
		return Key{Name: "C-" + string(rune(b+'a'-1))}, nil
	case b < 0x80:
		return Key{Rune: rune(b)}, nil
	}
	// UTF-8 sequence
	buf := []byte{b}
	for !utf8.FullRune(buf) && len(buf) < utf8.UTFMax {
		c, ok, err := src.ReadByteTimeout(escTimeoutMs)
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

func decodeEsc(src byteSource) (Key, error) {
	b, ok, err := src.ReadByteTimeout(escTimeoutMs)
	if err != nil {
		return Key{}, err
	}
	if !ok {
		return Key{Name: "esc"}, nil
	}
	if b != '[' && b != 'O' {
		switch {
		case b >= 0x20 && b < 0x7f:
			return Key{Name: "M-" + string(rune(b))}, nil
		case b == 0x7f || b == 0x08:
			return Key{Name: "M-backspace"}, nil
		case b < 0x20 && b != 0x1b:
			return Key{Name: "M-C-" + string(rune(b+'a'-1))}, nil
		}
		return Key{Name: "esc"}, nil
	}
	// CSI / SS3: parameters then a final byte in 0x40..0x7e
	var params []byte
	for {
		c, ok, err := src.ReadByteTimeout(escTimeoutMs)
		if err != nil {
			return Key{}, err
		}
		if !ok {
			if len(params) == 0 {
				return Key{Name: "M-" + string(rune(b))}, nil
			}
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
	case 'A', 'B', 'C', 'D':
		if mod, ok := modName(params); ok {
			return mod + [...]string{"up", "down", "right", "left"}[final-'A']
		}
	case 'H':
		return "home"
	case 'F':
		return "end"
	case 'Z':
		return "shift-tab"
	case 'u': // CSI u keyboard protocol
		if params == "127;5" {
			return "C-backspace"
		}
	case '~':
		switch params {
		case "27;5;127": // xterm modifyOtherKeys
			return "C-backspace"
		case "3;5":
			return "C-delete"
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
	return "csi-" + params + string(final)
}

// modName maps the modifier parameters of a cursor key: xterm's "1;3" = Alt,
// "1;5" = Ctrl, and the older "3", "5". Other modifiers are not known keys.
func modName(params string) (string, bool) {
	switch params {
	case "", "1":
		return "", true
	case "1;3", "3":
		return "M-", true
	case "1;5", "5":
		return "C-", true
	}
	return "", false
}

// bytesSource decodes keys from a fixed byte sequence.
type bytesSource struct{ b []byte }

func (s *bytesSource) ReadByteTimeout(int) (byte, bool, error) {
	if len(s.b) == 0 {
		return 0, false, nil
	}
	c := s.b[0]
	s.b = s.b[1:]
	return c, true, nil
}

// KeyFromSeq converts a readline key sequence ("\C-t", "\ec", "\e[A") to
// the key the editor decodes for the same bytes; ok is false if the
// sequence is more than one key.
func KeyFromSeq(seq string) (Key, bool) {
	ks := KeysFromSeq(seq)
	if len(ks) != 1 {
		return Key{}, false
	}
	return ks[0], true
}

// KeysFromSeq converts a readline key sequence to the keys the editor
// decodes for its bytes.
func KeysFromSeq(seq string) []Key {
	src := &bytesSource{b: seqBytes(seq)}
	var ks []Key
	for len(src.b) > 0 {
		k, err := decodeKey(src)
		if err != nil {
			return nil
		}
		ks = append(ks, eraseKey(k))
	}
	return ks
}

// SeqName is the name of a key sequence: its keys' names joined by spaces.
func SeqName(seq string) string {
	ks := KeysFromSeq(seq)
	names := make([]string, len(ks))
	for i, k := range ks {
		names[i] = k.String()
	}
	return strings.Join(names, " ")
}

// Untranslate returns the text of a readline-escaped string (\C-x, \e,
// \\, \", octal, ...), as readline's rl_translate_keyseq reads it.
func Untranslate(s string) string { return string(seqBytes(s)) }

// seqBytes interprets readline's key sequence notation.
func seqBytes(s string) []byte {
	var out []byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != '\\' || i+1 >= len(s) {
			out = append(out, c)
			continue
		}
		i++
		switch s[i] {
		case 'C':
			if i+2 < len(s) && s[i+1] == '-' {
				i += 2
				ch := s[i]
				if ch == '?' {
					out = append(out, 0x7f)
				} else {
					out = append(out, ch&0x1f)
				}
				continue
			}
			out = append(out, 'C')
		case 'M':
			if i+2 < len(s) && s[i+1] == '-' {
				i++
				out = append(out, 0x1b) // meta as escape prefix
				continue
			}
			out = append(out, 'M')
		case 'e':
			out = append(out, 0x1b)
		case 'a':
			out = append(out, 7)
		case 'b':
			out = append(out, 8)
		case 'd':
			out = append(out, 0x7f)
		case 'f':
			out = append(out, 12)
		case 'n':
			out = append(out, '\n')
		case 'r':
			out = append(out, '\r')
		case 't':
			out = append(out, '\t')
		case 'v':
			out = append(out, 11)
		case 'x':
			j := i + 1
			for j < len(s) && j < i+3 && isHex(s[j]) {
				j++
			}
			v, _ := strconv.ParseUint(s[i+1:j], 16, 8)
			out = append(out, byte(v))
			i = j - 1
		case '0', '1', '2', '3', '4', '5', '6', '7':
			j := i
			for j < len(s) && j < i+3 && s[j] >= '0' && s[j] <= '7' {
				j++
			}
			v, _ := strconv.ParseUint(s[i:j], 8, 8)
			out = append(out, byte(v))
			i = j - 1
		default:
			out = append(out, s[i])
		}
	}
	return out
}

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}
