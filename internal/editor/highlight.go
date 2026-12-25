// SPDX-License-Identifier: GPL-3.0-only

package editor

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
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
	stUnset  // a variable that is not set
	stCount
)

// Theme maps styles to escape sequences.
type Theme [stCount]string

var themeNames = map[string]style{
	"HL_COMMAND":        stCommand,
	"HL_ERROR":          stError,
	"HL_OPERATOR":       stOperator,
	"HL_STRING":         stString,
	"HL_VARIABLE":       stVariable,
	"HL_COMMENT":        stComment,
	"HL_PATH":           stPath,
	"HL_OPTION":         stOption,
	"HL_SUGGESTION":     stGhost,
	"MENU_SELECTED":     stSelected,
	"MENU_DIR":          stDir,
	"SEARCH_MATCH":      stMatch,
	"SEARCH_ACCENT":     stAccent,
	"HL_UNSET_VARIABLE": stUnset,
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
	stUnset:    "31",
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

// highlighter assigns a style to every rune of the buffer (syntax.go).
type highlighter struct {
	isCommand func(string) bool
	cwd       string
	paths     map[string]bool // cache of path existence for this edit
	redirs    map[string]int  // cache of redirTarget
	continued bool            // a continuation line: earlier lines are not known
	cdpath    string          // $CDPATH
	vars      func() []string // the shell's variables; nil: not checked
	varSet    map[string]bool
	mentioned map[string]bool // names in the buffer other than in expansions
}

func (h *highlighter) pathExists(w string) bool {
	if strings.ContainsAny(w, "$`*?[") {
		return false
	}
	if v, ok := h.paths[w]; ok {
		return v
	}
	_, err := os.Lstat(h.resolve(w))
	h.paths[w] = err == nil
	return err == nil
}

// unset reports whether $name expands to nothing because the variable is
// not set. Names the line mentions otherwise (x=, for x, read x, local x)
// count as set: the line may set them.
func (h *highlighter) unset(name string) bool {
	if h.vars == nil || h.mentioned[name] {
		return false
	}
	if h.varSet == nil {
		h.varSet = map[string]bool{}
		for _, v := range h.vars() {
			h.varSet[v] = true
		}
	}
	return !h.varSet[name]
}

// mentions collects the names in buf that are not expansions.
func mentions(buf []rune) map[string]bool {
	m := map[string]bool{}
	for i := 0; i < len(buf); {
		if !isNameRune(buf[i]) || buf[i] >= '0' && buf[i] <= '9' {
			i++
			continue
		}
		j := i
		for j < len(buf) && isNameRune(buf[j]) {
			j++
		}
		if !(i > 0 && buf[i-1] == '$' || i > 1 && buf[i-1] == '{' && buf[i-2] == '$') {
			m[string(buf[i:j])] = true
		}
		i = j
	}
	return m
}

// resolve is the path a literal word names, relative to cwd.
func (h *highlighter) resolve(w string) string {
	p := unescape(w)
	if strings.HasPrefix(p, "~/") {
		home, _ := os.UserHomeDir()
		p = filepath.Join(home, p[2:])
	} else if !filepath.IsAbs(p) {
		p = filepath.Join(h.cwd, p)
	}
	return p
}

// cdDir reports whether cd can change to the directory w names: absolute,
// or in a $CDPATH entry (unless it starts with . or ..), or relative to
// cwd (builtins/cd.def). ok is false for words with expansions.
func (h *highlighter) cdDir(w string) (dir, ok bool) {
	if strings.ContainsAny(w, "$`*?[{") || strings.HasPrefix(w, "~") && w != "~" && !strings.HasPrefix(w, "~/") {
		return false, false
	}
	isDir := func(p string) bool {
		st, err := os.Stat(p)
		return err == nil && st.IsDir()
	}
	p := unescape(w)
	if p == "~" {
		home, _ := os.UserHomeDir()
		return isDir(home), true
	}
	if h.cdpath != "" && !filepath.IsAbs(p) && !strings.HasPrefix(p, "~/") && p != "." && p != ".." &&
		!strings.HasPrefix(p, "./") && !strings.HasPrefix(p, "../") {
		for _, d := range filepath.SplitList(h.cdpath) {
			if d == "" {
				d = h.cwd
			} else if !filepath.IsAbs(d) {
				d = filepath.Join(h.cwd, d)
			}
			if isDir(filepath.Join(d, p)) {
				return true, true
			}
		}
	}
	return isDir(h.resolve(w)), true
}

const (
	targetUnknown = iota // expansions: not checked
	targetExists
	targetNew // an output file that can be created
	targetBad
)

// redirTarget checks the file of a redirection as bash would open it: an
// input file must exist and be readable; an output file must be writable,
// or else be creatable in its directory.
func (h *highlighter) redirTarget(op, w string) int {
	if strings.ContainsAny(w, "$`*?[{") || strings.HasPrefix(w, "~") && !strings.HasPrefix(w, "~/") {
		return targetUnknown
	}
	key := op + "\x00" + w
	if v, ok := h.redirs[key]; ok {
		return v
	}
	if h.redirs == nil {
		h.redirs = map[string]int{}
	}
	p := h.resolve(w)
	r := targetBad
	st, err := os.Stat(p)
	switch {
	case op == "<":
		if err == nil && unix.Access(p, unix.R_OK) == nil {
			r = targetExists
		}
	case err == nil:
		if !st.IsDir() && unix.Access(p, unix.W_OK) == nil {
			r = targetExists
		}
	case os.IsNotExist(err):
		dir := filepath.Dir(p)
		if d, err := os.Stat(dir); err == nil && d.IsDir() && unix.Access(dir, unix.W_OK|unix.X_OK) == nil {
			r = targetNew
		}
	}
	h.redirs[key] = r
	return r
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

// isName reports whether s is a shell variable name.
func isName(s string) bool {
	for i, r := range s {
		if !isNameRune(r) || i == 0 && r >= '0' && r <= '9' {
			return false
		}
	}
	return s != ""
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
