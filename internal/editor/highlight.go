package editor

import (
	"os"
	"path/filepath"
	"strings"
)

type style uint8

const (
	stPlain style = iota
	stCommand
	stError
	stOperator
	stString
	stVariable
	stComment
	stPath   // argument naming an existing file
	stGhost  // autosuggestion
	stOption // -x, --long
	stSelected
	stDir
	stDim
	stMatch  // fuzzy search match
	stAccent // search marker and prompt
	stBold   // selected search entry
	stCount
)

// Theme maps styles to escape sequences.
type Theme [stCount]string

var themeNames = map[string]style{
	"HL_COMMAND":    stCommand,
	"HL_ERROR":      stError,
	"HL_OPERATOR":   stOperator,
	"HL_STRING":     stString,
	"HL_VARIABLE":   stVariable,
	"HL_COMMENT":    stComment,
	"HL_PATH":       stPath,
	"HL_OPTION":     stOption,
	"HL_SUGGESTION": stGhost,
	"MENU_SELECTED": stSelected,
	"MENU_DIR":      stDir,
	"SEARCH_MATCH":  stMatch,
	"SEARCH_ACCENT": stAccent,
}

var defaultSGR = [stCount]string{
	stCommand:  "32",
	stError:    "31",
	stOperator: "36",
	stString:   "33",
	stVariable: "35",
	stComment:  "90",
	stPath:     "4",
	stGhost:    "90",
	stOption:   "34",
	stSelected: "7",
	stDir:      "34",
	stDim:      "90",
	stMatch:    "1;36",
	stAccent:   "35",
	stBold:     "1",
}

// NewTheme builds the theme from PROMPTUS_* settings: SGR parameters per
// style name, e.g. HL_COMMAND=1;32. With NO_COLOR set, only the selection is
// marked (reverse video).
func NewTheme(cfg map[string]string) Theme {
	var t Theme
	noColor := cfg["NO_COLOR"] != ""
	for st := range stCount {
		v := defaultSGR[st]
		if noColor && st != stSelected {
			v = ""
		}
		t[st] = "\x1b[0;" + v + "m"
	}
	if noColor {
		return t
	}
	for name, st := range themeNames {
		if v, ok := cfg[name]; ok {
			t[st] = "\x1b[0;" + v + "m"
		}
	}
	return t
}

const operators = "|&;()<>"

var keywords = map[string]bool{
	"if": true, "then": true, "else": true, "elif": true, "fi": true, "case": true, "esac": true,
	"for": true, "select": true, "while": true, "until": true, "do": true, "done": true,
	"in": true, "function": true, "time": true, "{": true, "}": true, "!": true, "[[": true, "]]": true,
	"coproc": true,
}

// highlighter assigns a style to every rune of the buffer. It is a simple
// tokenizer, not a parser: quotes, comments, operators, command position.
type highlighter struct {
	isCommand func(string) bool
	cwd       string
	paths     map[string]bool // cache of path existence for this edit
}

func (h *highlighter) styles(buf []rune) []style {
	st := make([]style, len(buf))
	cmdPos := true
	for i := 0; i < len(buf); {
		r := buf[i]
		switch {
		case r == ' ' || r == '\t':
			i++
		case r == '\n':
			cmdPos = true
			i++
		case r == '#' && (i == 0 || buf[i-1] == ' ' || buf[i-1] == '\t' || buf[i-1] == '\n'):
			for i < len(buf) && buf[i] != '\n' {
				st[i] = stComment
				i++
			}
		case strings.ContainsRune(operators, r):
			j := i
			for j < len(buf) && strings.ContainsRune(operators, buf[j]) {
				j++
			}
			op := string(buf[i:j])
			fill(st, i, j, stOperator)
			// after a redirection comes a file name, not a command
			cmdPos = !strings.ContainsAny(op, "<>")
			i = j
		default:
			j := h.word(buf, i, st)
			w := string(buf[i:j])
			switch {
			case cmdPos && isAssignment(w):
				// stays in command position
			case cmdPos:
				s := stCommand
				if !keywords[w] && !h.isCommand(unescape(w)) {
					s = stError
				}
				for k := i; k < j; k++ {
					if st[k] == stPlain {
						st[k] = s
					}
				}
				cmdPos = keywords[w] && w != "in"
			case strings.HasPrefix(w, "-"):
				fill(st, i, j, stOption)
			case h.pathExists(w):
				for k := i; k < j; k++ {
					if st[k] == stPlain {
						st[k] = stPath
					}
				}
			}
			i = j
		}
	}
	return st
}

// word scans one word starting at i, styling quoted parts and variables, and
// returns its end.
func (h *highlighter) word(buf []rune, i int, st []style) int {
	for i < len(buf) {
		r := buf[i]
		switch {
		case r == ' ' || r == '\t' || r == '\n' || strings.ContainsRune(operators, r):
			return i
		case r == '\\':
			i = min(i+2, len(buf))
		case r == '\'':
			j := i + 1
			for j < len(buf) && buf[j] != '\'' {
				j++
			}
			j = min(j+1, len(buf))
			fill(st, i, j, stString)
			i = j
		case r == '"':
			j := i + 1
			for j < len(buf) && buf[j] != '"' {
				if buf[j] == '\\' {
					j++
				}
				j++
			}
			j = min(j+1, len(buf))
			fill(st, i, j, stString)
			i = j
		case r == '$':
			j := i + 1
			if j < len(buf) && buf[j] == '{' {
				for j < len(buf) && buf[j] != '}' {
					j++
				}
				j = min(j+1, len(buf))
			} else if j < len(buf) && strings.ContainsRune("?$!#@*-0123456789", buf[j]) {
				j++
			} else {
				for j < len(buf) && isNameRune(buf[j]) {
					j++
				}
			}
			fill(st, i, j, stVariable)
			i = j
		default:
			i++
		}
	}
	return i
}

func (h *highlighter) pathExists(w string) bool {
	if strings.ContainsAny(w, "$`*?[") {
		return false
	}
	if v, ok := h.paths[w]; ok {
		return v
	}
	p := unescape(w)
	if strings.HasPrefix(p, "~/") {
		home, _ := os.UserHomeDir()
		p = filepath.Join(home, p[2:])
	} else if !filepath.IsAbs(p) {
		p = filepath.Join(h.cwd, p)
	}
	_, err := os.Lstat(p)
	h.paths[w] = err == nil
	return err == nil
}

func fill(st []style, i, j int, s style) {
	for k := i; k < j; k++ {
		st[k] = s
	}
}

func isAssignment(w string) bool {
	i := strings.IndexByte(w, '=')
	if i <= 0 {
		return false
	}
	for _, r := range strings.TrimSuffix(w[:i], "+") {
		if !isNameRune(r) {
			return false
		}
	}
	return true
}

func isNameRune(r rune) bool {
	return r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9'
}

func unescape(w string) string {
	if !strings.ContainsAny(w, `\'"`) {
		return w
	}
	var b strings.Builder
	for i := 0; i < len(w); i++ {
		switch w[i] {
		case '\\':
			if i+1 < len(w) {
				i++
				b.WriteByte(w[i])
			}
		case '\'', '"':
		default:
			b.WriteByte(w[i])
		}
	}
	return b.String()
}
