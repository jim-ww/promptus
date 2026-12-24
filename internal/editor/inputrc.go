package editor

import (
	"os"
	"path/filepath"
	"strings"
)

// Inputrc holds what the editor uses from readline's init file.
type Inputrc struct {
	Bindings   map[string]string // key → readline function name, or "\x00"+macro text
	IgnoreCase bool              // completion-ignore-case
}

// LoadInputrc reads readline's init file like readline does: $INPUTRC,
// else ~/.inputrc, else /etc/inputrc. vi is the editing mode, for $if mode=.
func LoadInputrc(vi bool) Inputrc {
	rc := Inputrc{Bindings: map[string]string{}}
	path := os.Getenv("INPUTRC")
	if path == "" {
		home, _ := os.UserHomeDir()
		path = filepath.Join(home, ".inputrc")
		if _, err := os.Stat(path); err != nil {
			path = "/etc/inputrc"
		}
	}
	rc.read(path, vi, 0)
	return rc
}

func (rc *Inputrc) read(path string, vi bool, depth int) {
	data, err := os.ReadFile(path)
	if err != nil || depth > 8 {
		return
	}
	rc.parse(string(data), filepath.Dir(path), vi, depth)
}

// parse handles key bindings, set, and $if/$else/$endif/$include. Only
// bindings for the emacs and vi-insert keymaps apply (the editor's insert
// mode); vi-command bindings are ignored.
func (rc *Inputrc) parse(data, dir string, vi bool, depth int) {
	keymap := "emacs"
	if vi {
		keymap = "vi-insert"
	}
	type cond struct{ active, taken bool }
	var stack []cond
	active := func() bool {
		for _, c := range stack {
			if !c.active {
				return false
			}
		}
		return true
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
				ok := evalCond(strings.TrimSpace(strings.TrimPrefix(line, "$if")), vi)
				stack = append(stack, cond{active: ok, taken: ok})
			case "$else":
				if n := len(stack); n > 0 {
					stack[n-1].active = !stack[n-1].taken
				}
			case "$endif":
				if n := len(stack); n > 0 {
					stack = stack[:n-1]
				}
			case "$include":
				if active() && len(f) > 1 {
					p := expandTilde(f[1])
					if !filepath.IsAbs(p) {
						p = filepath.Join(dir, p)
					}
					rc.read(p, vi, depth+1)
				}
			}
			continue
		}
		if !active() {
			continue
		}
		if strings.HasPrefix(line, "set ") {
			f := strings.Fields(line)
			if len(f) >= 3 {
				switch strings.ToLower(f[1]) {
				case "completion-ignore-case":
					rc.IgnoreCase = strings.EqualFold(f[2], "on")
				case "keymap":
					keymap = f[2]
				case "editing-mode":
					keymap = map[string]string{"vi": "vi-insert", "emacs": "emacs"}[f[2]]
				}
			}
			continue
		}
		if keymap != "emacs" && keymap != "vi-insert" && keymap != "vi" {
			continue
		}
		key, fn, ok := parseBinding(line)
		if !ok {
			continue
		}
		k, ok := KeyFromSeq(key)
		if !ok {
			continue // multi-key sequences are not supported
		}
		rc.Bindings[k.String()] = fn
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
