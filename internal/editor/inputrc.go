// SPDX-License-Identifier: GPL-3.0-only

package editor

import (
	"os"
	"path/filepath"
	"strings"
)

// Inputrc holds the editor's key bindings and readline settings.
type Inputrc struct {
	Bindings   map[string]string // key sequence (SeqName) → readline function name, or "\x00"+macro text
	IgnoreCase bool              // completion-ignore-case
}

// FromBash builds the bindings from bash's own view of a readline keymap
// (bind -p and bind -s output) and its variables (bind -v), then adds the
// editor-only bindings of the init file ($if promptus).
func FromBash(keymap, vars string, vi bool) Inputrc {
	rc := Inputrc{Bindings: map[string]string{}}
	for _, line := range strings.Split(keymap, "\n") {
		if line == "" || line[0] != '"' {
			continue // comments: unbound functions
		}
		key, fn, ok := parseBinding(line)
		if !ok || strings.HasPrefix(fn, "\x00\x18\x1f") {
			continue // promptus' own macros (\C-x\C-_...)
		}
		name := SeqName(key)
		// readline's default for the other backspace byte; Ctrl+Backspace
		// deletes a word unless the user bound it
		if name == "" || name == "C-backspace" && fn == "backward-delete-char" {
			continue
		}
		rc.Bindings[name] = fn
	}
	for _, line := range strings.Split(vars, "\n") {
		if f := strings.Fields(line); len(f) == 3 && f[0] == "set" && f[1] == "completion-ignore-case" {
			rc.IgnoreCase = f[2] == "on"
		}
	}
	own := Inputrc{Bindings: map[string]string{}, IgnoreCase: rc.IgnoreCase}
	own.read(inputrcPath(), vi, 0, true)
	for k, v := range own.Bindings {
		rc.Bindings[k] = v
	}
	rc.IgnoreCase = own.IgnoreCase
	return rc
}

// ParseKeymap reads bind -p and bind -s output into key (SeqName) →
// function or "\x00"+macro.
func ParseKeymap(text string) map[string]string {
	m := map[string]string{}
	for _, line := range strings.Split(text, "\n") {
		if line == "" || line[0] != '"' {
			continue
		}
		if key, fn, ok := parseBinding(line); ok {
			if name := SeqName(key); name != "" {
				m[name] = fn
			}
		}
	}
	return m
}

// ParseBinding splits a binding line: `"keyseq": function` or a macro,
// returned as "\x00"+text.
func ParseBinding(line string) (key, fn string, ok bool) { return parseBinding(line) }

// LoadInputrc reads readline's init file like readline does, for when
// bash's keymaps are not known.
func LoadInputrc(vi bool) Inputrc {
	rc := Inputrc{Bindings: map[string]string{}}
	rc.read(inputrcPath(), vi, 0, false)
	return rc
}

// inputrcPath: $INPUTRC, else ~/.inputrc, else /etc/inputrc.
func inputrcPath() string {
	if p := os.Getenv("INPUTRC"); p != "" {
		return p
	}
	home, _ := os.UserHomeDir()
	if p := filepath.Join(home, ".inputrc"); fileExists(p) {
		return p
	}
	return "/etc/inputrc"
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func (rc *Inputrc) read(path string, vi bool, depth int, onlyOwn bool) {
	data, err := os.ReadFile(path)
	if err != nil || depth > 8 {
		return
	}
	rc.parse(string(data), filepath.Dir(path), vi, depth, onlyOwn)
}

// parse handles key bindings, set, and $if/$else/$endif/$include. Only
// bindings for the emacs and vi-insert keymaps apply (the editor's insert
// mode); vi-command bindings are ignored. onlyOwn: only what is inside
// $if promptus (bash's readline has the rest).
func (rc *Inputrc) parse(data, dir string, vi bool, depth int, onlyOwn bool) {
	keymap := "emacs"
	if vi {
		keymap = "vi-insert"
	}
	type cond struct{ active, taken, own bool }
	var stack []cond
	// conditions hold; and inside $if promptus
	conds := func() (bool, bool) {
		own := false
		for _, c := range stack {
			if !c.active {
				return false, false
			}
			own = own || c.own
		}
		return true, own
	}
	active := func() bool {
		ok, own := conds()
		return ok && (own || !onlyOwn)
	}
	for _, line := range strings.Split(data, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' {
			continue
		}
		if line[0] == '$' {
			f := strings.Fields(line)
			switch f[0] {
			case "$if":
				c := strings.TrimSpace(strings.TrimPrefix(line, "$if"))
				ok := evalCond(c, vi)
				stack = append(stack, cond{active: ok, taken: ok, own: strings.EqualFold(c, "promptus")})
			case "$else":
				if n := len(stack); n > 0 {
					stack[n-1].active = !stack[n-1].taken
				}
			case "$endif":
				if n := len(stack); n > 0 {
					stack = stack[:n-1]
				}
			case "$include":
				if ok, own := conds(); ok && len(f) > 1 {
					p := expandTilde(f[1])
					if !filepath.IsAbs(p) {
						p = filepath.Join(dir, p)
					}
					rc.read(p, vi, depth+1, onlyOwn && !own)
				}
			}
			continue
		}
		if ok, _ := conds(); !ok {
			continue
		}
		if strings.HasPrefix(line, "set ") {
			f := strings.Fields(line)
			if len(f) >= 3 {
				switch strings.ToLower(f[1]) {
				case "completion-ignore-case":
					if active() {
						rc.IgnoreCase = strings.EqualFold(f[2], "on")
					}
				case "keymap":
					keymap = f[2]
				case "editing-mode":
					keymap = map[string]string{"vi": "vi-insert", "emacs": "emacs"}[f[2]]
				}
			}
			continue
		}
		if !active() {
			continue
		}
		if keymap != "emacs" && keymap != "vi-insert" && keymap != "vi" {
			continue
		}
		key, fn, ok := parseBinding(line)
		if !ok {
			continue
		}
		if name := SeqName(key); name != "" {
			rc.Bindings[name] = fn
		}
	}
}

// evalCond evaluates a $if condition: mode=, term=, or an application name.
func evalCond(c string, vi bool) bool {
	switch {
	case strings.HasPrefix(c, "mode="):
		m := strings.TrimPrefix(c, "mode=")
		return (m == "vi") == vi
	case strings.HasPrefix(c, "term="):
		t := strings.TrimPrefix(c, "term=")
		term := os.Getenv("TERM")
		return term == t || strings.HasPrefix(term, t+"-")
	case strings.Contains(c, "=") || strings.Contains(c, "version"):
		return false
	}
	return strings.EqualFold(c, "bash") || strings.EqualFold(c, "promptus")
}

// parseBinding splits `"keyseq": function` or `Control-x: function`; a
// quoted right side is a macro, returned as "\x00"+text.
func parseBinding(line string) (key, fn string, ok bool) {
	if line[0] == '"' {
		end := 1
		for end < len(line) && line[end] != '"' {
			if line[end] == '\\' {
				end++
			}
			end++
		}
		if end >= len(line) {
			return "", "", false
		}
		key = line[1:end]
		line = line[end+1:]
	} else {
		i := strings.IndexByte(line, ':')
		if i < 0 {
			return "", "", false
		}
		key = keyName(strings.TrimSpace(line[:i]))
		line = line[i:]
	}
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, ":") {
		return "", "", false
	}
	rhs := strings.TrimSpace(line[1:])
	if strings.HasPrefix(rhs, "\"") && strings.HasSuffix(rhs, "\"") && len(rhs) >= 2 {
		return key, "\x00" + string(seqBytes(rhs[1:len(rhs)-1])), true
	}
	if i := strings.IndexAny(rhs, " \t"); i >= 0 {
		rhs = rhs[:i]
	}
	return key, rhs, rhs != ""
}

// keyName converts readline key names (Control-u, Meta-f, C-x, M-x,
// Rubout, ...) to key sequence notation.
func keyName(n string) string {
	lower := strings.ToLower(n)
	for _, p := range []struct{ name, seq string }{
		{"control-", `\C-`}, {"ctrl-", `\C-`}, {"c-", `\C-`},
		{"meta-", `\e`}, {"m-", `\e`},
	} {
		if strings.HasPrefix(lower, p.name) {
			return p.seq + keyName(n[len(p.name):])
		}
	}
	switch lower {
	case "rubout", "del":
		return `\d`
	case "escape", "esc":
		return `\e`
	case "newline", "lfd":
		return `\n`
	case "return", "ret":
		return `\r`
	case "space", "spc":
		return " "
	case "tab":
		return `\t`
	}
	return n
}

func expandTilde(p string) string {
	if strings.HasPrefix(p, "~/") {
		home, _ := os.UserHomeDir()
		return filepath.Join(home, p[2:])
	}
	return p
}
