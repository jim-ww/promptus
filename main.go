// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jim-ww/promptus/internal/complete"
	"github.com/jim-ww/promptus/internal/editor"
	"github.com/jim-ww/promptus/internal/glue"
	"github.com/jim-ww/promptus/internal/history"
	"github.com/jim-ww/promptus/internal/proto"
	"github.com/jim-ww/promptus/internal/tty"
)

// version is set at build time: -ldflags "-X main.version=v1.2.3"
// (goreleaser and the nix flake do).
var version = ""

func versionString() string {
	if version != "" {
		return version
	}
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" {
		return bi.Main.Version // go install ...@v1.2.3, or a pseudo-version
	}
	return "(devel)"
}

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	switch os.Args[1] {
	case "-v", "--version", "version":
		fmt.Println("promptus", versionString())
	case "doctor": // the glue's promptus function runs it in the shell
		fmt.Fprintln(os.Stderr, "promptus doctor: run it in a bash where promptus is started")
		os.Exit(1)
	case "init":
		if len(os.Args) < 3 || os.Args[2] != "bash" {
			usage()
		}
		exe, err := os.Executable()
		if err != nil {
			fatal(err)
		}
		keys, err := glue.WriteKeys(runtimeDir())
		if err != nil {
			fatal(err)
		}
		if exe, err = persistExe(exe); err != nil {
			fatal(err)
		}
		fmt.Print(glue.Bash(exe, keys))
	case "editor":
		if err := runEditor(); err != nil {
			fatal(err)
		}
	default:
		usage()
	}
}

// session is the editor process' state for one bash.
type session struct {
	conn *proto.Conn
	hist *history.History
	ed   *editor.Editor

	histfile       string
	histTimestamps bool          // HISTTIMEFORMAT set: bash writes timestamps
	histLoaded     chan struct{} // closed when the histories are read
	cwd            string
	prompt         string
	breaks         string
	config         map[string]string
	cmds           commandSet
	vars           []string
	pending        *history.Entry // accepted line, waiting for its exit status

	widgetKeys map[string]int // user bind -x widgets: key sequence → index in widgetCmds
	widgetCmds []string
	inputrc    map[bool]*editor.Inputrc // by vi mode
	keymapFile string                   // where the glue writes readline's keymaps and variables
	keymaps    map[string]string        // bash's readline keymaps (bind -p, bind -s) by name
	macros     []string                 // the user's macros at init: keymap \x1f bind -s line
	rlvars     string                   // bash's readline variables (bind -v)
	version    string                   // $BASH_VERSION ($MACHTYPE)
	viCmd      map[string]string        // parsed vi-command keymap
}

func runEditor() error {
	if p := os.Getenv("PROMPTUS_LOG"); p != "" {
		if f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
			log.SetOutput(f)
		}
	}
	t, err := tty.Open()
	if err != nil {
		return err
	}
	s := &session{
		conn: proto.New(os.Stdin, os.Stdout),
		hist: history.New(filepath.Join(stateDir(), "history")),
	}
	s.ed = editor.New(t, s.hist)
	defer s.flushPending(-1)

	for {
		m, err := s.conn.Read()
		if err != nil {
			return nil // bash closed the pipe
		}
		switch m.Kind {
		case "config":
			s.config = parseConfig(m.Body)
		case "histfile": // at init: read the histories while the user types
			s.histfile = m.Body
			s.histTimestamps = len(m.Args) > 0 && m.Args[0] == "1"
			s.loadHistory()
		case "keymapfile": // at init
			s.keymapFile = m.Body
			defer os.Remove(m.Body)
		case "version": // at init
			s.version = m.Body
		case "macros": // at init, and when macros were bound later
			s.macros = splitLines(m.Body)
			s.inputrc = nil
		case "keymaps": // after a command that may have changed bindings
			s.mergeKeymaps(m.Body)
		case "widgets":
			s.widgetKeys, s.widgetCmds = parseWidgets(m.Body)
		case "cwd":
			s.cwd = m.Body
		case "path":
			s.cmds.setPath(m.Body)
		case "wordbreaks":
			s.breaks = m.Body
		case "prompt":
			s.prompt = m.Body
		case "commands":
			if m.Body != "" { // empty: unchanged
				s.cmds.setShell(splitLines(m.Body), m.Args)
			}
		case "edit":
			if err := s.edit(m); err != nil {
				return err
			}
		}
	}
}

func (s *session) edit(m proto.Msg) error {
	arg := func(i int) string {
		if i < len(m.Args) {
			return m.Args[i]
		}
		return ""
	}
	point, _ := strconv.Atoi(arg(0))
	status, _ := strconv.Atoi(arg(1))
	vi := arg(2) == "vi"
	key := arg(3)
	if key == "-" {
		key = ""
	}
	cont := arg(4) == "1" // a line of a command bash is still reading
	if s.histLoaded == nil {
		s.loadHistory()
	}
	<-s.histLoaded
	if !cont {
		s.flushPending(status)
	}

	s.hist.Refresh()
	s.vars = nil

	rc := s.inputrc[vi]
	if rc == nil {
		if s.inputrc == nil {
			s.inputrc = map[bool]*editor.Inputrc{}
		}
		r := s.loadKeymap(vi)
		rc = &r
		s.inputrc[vi] = rc
	}
	sh := editor.Shell{
		Cwd:       s.cwd,
		CDPath:    s.config["CDPATH"],
		IsCommand: s.isCommand,
		Commands:  s.cmds.all,
		Vars:      s.loadVars,
		Compgen:   s.compgen,
		AutoCD:    s.cmds.autocd,

		Widgets:     s.widgetKeys,
		RunWidget:   s.runWidget,
		EditCommand: s.editCommand,
		HistExpand:  s.histExpand,
		Version:     s.version,
		ReReadInit:  s.reReadInit,

		Theme:       editor.NewTheme(s.config),
		Autosuggest: s.config["AUTOSUGGEST"] != "0",
		Vi:          vi,
		Bindings:    rc.Bindings,
		ViBindings:  s.viBindings(),
		IgnoreCase:  rc.IgnoreCase,

		WordBreaks:   s.breaks,
		Programmable: s.programmable,
	}
	if cont {
		sh.Programmable = nil // bash uses compspecs only at PS1
		sh.Continued = true
	}
	line, out, ps0, err := s.ed.Edit(sh, s.prompt, m.Body, point, key)
	if err != nil {
		log.Print(err)
	}
	switch out {
	case editor.Accept:
		if cont && s.pending != nil { // one entry for the whole command
			s.hist.Remove(s.pending.Cmd)
			s.pending.Cmd += "\n" + line
			s.hist.Add(*s.pending)
		} else if strings.TrimSpace(line) != "" {
			e := history.Entry{Cmd: line, Cwd: s.cwd, Time: time.Now().Unix(), Status: -1}
			s.pending = &e
			s.hist.Add(e)
		}
		s.conn.Send("ps0", ps0)
		if s.ed.Next != "" {
			s.conn.Send("next", s.ed.Next)
		}
		s.conn.Send("accept", line)
	case editor.Cancel:
		if cont {
			s.flushPending(130) // bash discards the command
		}
		s.conn.Send("cancel", "")
	case editor.EOF:
		s.conn.Send("eof", "")
	}
	return s.conn.Flush()
}

// loadHistory reads bash's history and the store in the background.
func (s *session) loadHistory() {
	s.histLoaded = make(chan struct{})
	go func() {
		defer close(s.histLoaded)
		s.hist.LoadBash(s.histfile, s.histTimestamps) // older than the store's entries
		s.hist.Refresh()
		if s.hist.NeedsCompact() {
			if err := s.hist.Compact(); err != nil {
				log.Print(err)
			}
		}
		s.hist.Prepare()
	}()
}

// loadKeymap builds the editor's bindings from bash's readline keymap for
// the editing mode. The glue rebound the user's macros in readline to start
// the editor with "macro:N" as the key, N counting the macros at init (bind
// -s order, emacs before vi-insert); those keys run the same macros here.
func (s *session) loadKeymap(vi bool) editor.Inputrc {
	km := "emacs"
	if vi {
		km = "vi-insert"
	}
	if s.keymaps == nil {
		s.readKeymaps()
	}
	text, ok := s.keymaps[km]
	if !ok {
		return editor.LoadInputrc(vi)
	}
	var mine []string
	for _, m := range s.macros {
		if k, line, _ := strings.Cut(m, "\x1f"); k == km {
			mine = append(mine, line)
		}
	}
	rc := editor.FromBash(text+"\n"+strings.Join(mine, "\n"), s.rlvars, vi)
	for i, m := range s.macros {
		if k, line, _ := strings.Cut(m, "\x1f"); k == km {
			if _, fn, ok := editor.ParseBinding(line); ok {
				rc.Bindings["macro:"+strconv.Itoa(i)] = fn
			}
		}
	}
	return rc
}

// viBindings is bash's vi-command keymap, nil if not known.
func (s *session) viBindings() map[string]string {
	if text, ok := s.keymaps["vi-command"]; ok && text != "" {
		if s.viCmd == nil {
			s.viCmd = editor.ParseKeymap(text)
		}
		return s.viCmd
	}
	return nil
}

// readKeymaps reads the file the glue's background subshell writes: bind
// -p and bind -s for emacs, then vi-insert, then bind -v, separated by
// marker lines. It waits up to 300 ms for the subshell to finish.
func (s *session) readKeymaps() {
	s.keymaps = map[string]string{}
	if s.keymapFile == "" {
		return
	}
	var data string
	for i := 0; i < 60; i++ {
		b, err := os.ReadFile(s.keymapFile)
		if err == nil && strings.HasSuffix(string(b), "#promptus end\n") {
			data = string(b)
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	os.Remove(s.keymapFile)
	if data == "" {
		return
	}
	emacs, rest, _ := strings.Cut(data, "#promptus vi-insert\n")
	vi, rest, _ := strings.Cut(rest, "#promptus vi-command\n")
	vicmd, rest, _ := strings.Cut(rest, "#promptus vars\n")
	s.rlvars, _, _ = strings.Cut(rest, "#promptus end\n")
	s.keymaps["emacs"], s.keymaps["vi-insert"], s.keymaps["vi-command"] = emacs, vi, vicmd
}

// reReadInit applies the inputrc to the current bindings, and asks the
// glue to have bash read it too (at the next prompt).
func (s *session) reReadInit(vi bool) {
	rc := s.inputrc[vi]
	if rc == nil {
		return
	}
	for k, v := range editor.LoadInputrc(vi).Bindings {
		rc.Bindings[k] = v
	}
	s.conn.Send("reread", "")
}

// mergeKeymaps adds the bindings and variables of a later snapshot (same
// format as the keymap file) that are not in the current ones. The snapshot
// includes promptus' own bindings, which the editor ignores; bindings
// removed since are kept.
func (s *session) mergeKeymaps(data string) {
	if s.keymaps == nil {
		s.readKeymaps()
	}
	emacs, rest, _ := strings.Cut(data, "#promptus vi-insert\n")
	vi, rest, _ := strings.Cut(rest, "#promptus vi-command\n")
	vicmd, rest, _ := strings.Cut(rest, "#promptus vars\n")
	vars, _, _ := strings.Cut(rest, "#promptus end\n")
	add := func(old, cur string) string {
		have := map[string]bool{}
		for _, l := range splitLines(old) {
			have[l] = true
		}
		for _, l := range splitLines(cur) {
			if !have[l] && !strings.Contains(l, `\C-x\C-_`) {
				old += "\n" + l
			}
		}
		return old
	}
	s.keymaps["emacs"] = add(s.keymaps["emacs"], emacs)
	s.keymaps["vi-insert"] = add(s.keymaps["vi-insert"], vi)
	s.keymaps["vi-command"] = add(s.keymaps["vi-command"], vicmd)
	s.rlvars = add(s.rlvars, vars)
	s.inputrc, s.viCmd = nil, nil
}

// request asks the glue for state while it waits in the widget.
func (s *session) request(kind string, f func(proto.Msg)) error {
	s.conn.Send(kind, "")
	if err := s.conn.Flush(); err != nil {
		return err
	}
	m, err := s.conn.Read()
	if err != nil {
		return err
	}
	if m.Kind == kind {
		f(m)
	}
	return nil
}

// parseWidgets reads bind -X output: lines `"keyseq" "command"`, both
// readline-escaped; the command is translated as readline does for a
// binding with a whitespace separator (bashline.c bind_keyseq_to_unix_command).
func parseWidgets(body string) (map[string]int, []string) {
	keys := map[string]int{}
	var cmds []string
	for _, line := range splitLines(body) {
		seq, rest, ok := quoted(line)
		if !ok {
			continue
		}
		// bash 5.3: "seq" "cmd"; before: "seq": "cmd"
		cmd, _, ok := quoted(strings.TrimLeft(strings.TrimPrefix(rest, ":"), " \t"))
		if !ok {
			continue
		}
		if name := editor.SeqName(seq); name != "" {
			keys[name] = len(cmds)
			cmds = append(cmds, editor.Untranslate(cmd))
		}
	}
	return keys, cmds
}

// quoted splits a leading "..." (backslash escapes kept) from s.
func quoted(s string) (string, string, bool) {
	if !strings.HasPrefix(s, `"`) {
		return "", "", false
	}
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '"':
			return s[1:i], s[i+1:], true
		}
	}
	return "", "", false
}

// runWidget asks bash to run a user bind -x widget on the buffer.
func (s *session) runWidget(i int, line string, point int) (string, int, error) {
	s.conn.Send("widget", s.widgetCmds[i]+"\x1f"+line, strconv.Itoa(point))
	if err := s.conn.Flush(); err != nil {
		return "", 0, err
	}
	m, err := s.conn.Read()
	if err != nil {
		return "", 0, err
	}
	if m.Kind != "widget" || len(m.Args) == 0 {
		return line, point, nil
	}
	p, _ := strconv.Atoi(m.Args[0])
	return m.Body, p, nil
}

// histExpand has bash perform history expansion on a line.
func (s *session) histExpand(line string) (string, bool) {
	s.conn.Send("histexpand", line)
	if err := s.conn.Flush(); err != nil {
		return "", false
	}
	m, err := s.conn.Read()
	if err != nil || m.Kind != "histexpand" || len(m.Args) == 0 || m.Args[0] != "0" {
		return "", false
	}
	return m.Body, true
}

// editCommand has bash run the user's editor on text in a temporary file.
func (s *session) editCommand(text string, vi bool) (string, bool) {
	f, err := os.CreateTemp(runtimeDir(), "edit-*.bash")
	if err != nil {
		return "", false
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(text + "\n")
	f.Close()
	if err != nil {
		return "", false
	}
	mode := "emacs"
	if vi {
		mode = "vi"
	}
	s.conn.Send("editcmd", f.Name(), mode)
	if err := s.conn.Flush(); err != nil {
		return "", false
	}
	m, err := s.conn.Read()
	if err != nil || m.Kind != "editcmd" || len(m.Args) == 0 || m.Args[0] != "0" {
		return "", false
	}
	data, err := os.ReadFile(f.Name())
	return string(data), err == nil
}

// programmable asks bash to run the completion spec for the request.
func (s *session) programmable(r complete.Request) (complete.Result, error) {
	var m proto.Msg
	flags := ""
	// with progcomp_alias, the glue replies "alias" when no compspec
	// applies and the command is an alias; bash stops after 32 retries
	for try := 0; ; try++ {
		fields := append([]string{r.Cmd, r.Text, r.Prev, r.Line}, r.Words...)
		s.conn.Send("pcomp", strings.Join(fields, "\x1f"), strconv.Itoa(r.Point), strconv.Itoa(r.CWord), r.Steps)
		if err := s.conn.Flush(); err != nil {
			return complete.Result{}, err
		}
		var err error
		m, err = s.conn.Read()
		if err != nil || m.Kind != "pcomp" {
			return complete.Result{}, err
		}
		flags = ""
		if len(m.Args) > 0 {
			flags = m.Args[0]
		}
		if flags != "alias" {
			break
		}
		breaks := s.breaks
		if breaks == "" {
			breaks = complete.DefaultWordBreaks
		}
		next, ok := r.WithAlias(m.Body, breaks)
		if !ok || try >= 32 {
			return complete.Result{}, nil
		}
		r = next
	}
	if flags == "nospec" {
		return complete.Result{}, nil
	}
	res := complete.Result{Found: true, Opts: map[string]bool{}}
	for _, f := range strings.Split(flags, ",") {
		if f != "" && f != "-" {
			res.Opts[f] = true
		}
	}
	if m.Body != "" {
		res.Matches = strings.Split(m.Body, "\x1f")
	}
	return res, nil
}

// compgen asks bash for compgen's matches of an action on a word.
func (s *session) compgen(action, word string) []string {
	var out []string
	s.conn.Send("compgen", word, action)
	if err := s.conn.Flush(); err != nil {
		return nil
	}
	if m, err := s.conn.Read(); err == nil && m.Kind == "compgen" {
		out = splitLines(m.Body)
	}
	return out
}

func (s *session) loadVars() []string {
	if s.vars == nil {
		s.request("vars", func(m proto.Msg) { s.vars = splitLines(m.Body) })
	}
	return s.vars
}

// flushPending writes the previous accepted line to the store, now that its
// exit status is known.
func (s *session) flushPending(status int) {
	if s.pending == nil {
		return
	}
	s.pending.Status = status
	if err := s.hist.Append(*s.pending); err != nil {
		log.Print(err)
	}
	s.pending = nil
}

func (s *session) isCommand(name string) bool {
	if s.cmds.has(name) {
		return true
	}
	if !strings.Contains(name, "/") && !s.cmds.autocd {
		return false
	}
	p := name
	if strings.HasPrefix(p, "~/") {
		home, _ := os.UserHomeDir()
		p = filepath.Join(home, p[2:])
	} else if !filepath.IsAbs(p) {
		p = filepath.Join(s.cwd, p)
	}
	st, err := os.Stat(p)
	if err != nil {
		return false
	}
	if st.IsDir() {
		return s.cmds.autocd
	}
	return strings.Contains(name, "/") && st.Mode()&0o111 != 0
}

// commandSet holds command names: shell builtins, keywords, aliases and
// functions from bash, and executables in PATH.
type commandSet struct {
	shell   map[string]bool
	path    string
	inPath  map[string]bool
	dirs    []os.FileInfo // PATH directories when read; nil entries for missing ones
	autocd  bool
	sorted  []string
	changed bool
}

func (c *commandSet) setShell(names []string, args []string) {
	c.shell = make(map[string]bool, len(names))
	for _, n := range names {
		c.shell[n] = true
	}
	c.autocd = len(args) > 0 && args[0] == "1"
	c.changed = true
}

// setPath rescans PATH when it or one of its directories changed: a new
// modification time, or another directory behind a symlink (a NixOS
// profile switch, where store directories all have the same mtime).
func (c *commandSet) setPath(path string) {
	list := filepath.SplitList(path)
	dirs := make([]os.FileInfo, len(list))
	for i, dir := range list {
		dirs[i], _ = os.Stat(dir)
	}
	if path == c.path && c.inPath != nil && sameDirs(dirs, c.dirs) {
		return
	}
	c.path, c.dirs = path, dirs
	c.inPath = map[string]bool{}
	for _, dir := range list {
		ents, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range ents {
			if !e.IsDir() {
				c.inPath[e.Name()] = true
			}
		}
	}
	c.changed = true
}

func sameDirs(a, b []os.FileInfo) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if (a[i] == nil) != (b[i] == nil) || a[i] != nil && (!os.SameFile(a[i], b[i]) || !a[i].ModTime().Equal(b[i].ModTime())) {
			return false
		}
	}
	return true
}

func (c *commandSet) has(name string) bool { return c.shell[name] || c.inPath[name] }

func (c *commandSet) all() []string {
	if c.changed || c.sorted == nil {
		c.sorted = c.sorted[:0]
		for n := range c.shell {
			c.sorted = append(c.sorted, n)
		}
		for n := range c.inPath {
			if !c.shell[n] {
				c.sorted = append(c.sorted, n)
			}
		}
		sort.Strings(c.sorted)
		c.changed = false
	}
	return c.sorted
}

// parseConfig reads NAME=value lines of PROMPTUS_* variables (prefix
// removed) and NO_COLOR.
func parseConfig(body string) map[string]string {
	cfg := map[string]string{}
	for _, l := range splitLines(body) {
		if k, v, ok := strings.Cut(l, "="); ok {
			cfg[strings.TrimPrefix(k, "PROMPTUS_")] = v
		}
	}
	return cfg
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

// persistExe copies a binary built by `go run` (deleted when it exits) to the
// runtime dir, so the glue can start the editor from it.
func persistExe(exe string) (string, error) {
	if !strings.Contains(exe, string(filepath.Separator)+"go-build") {
		return exe, nil
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		return "", err
	}
	dst := filepath.Join(runtimeDir(), "promptus")
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, data, 0o700); err != nil {
		return "", err
	}
	return dst, os.Rename(tmp, dst)
}

func runtimeDir() string {
	if d := os.Getenv("XDG_RUNTIME_DIR"); d != "" {
		return filepath.Join(d, "promptus")
	}
	if d, err := os.UserCacheDir(); err == nil {
		return filepath.Join(d, "promptus")
	}
	return filepath.Join(os.TempDir(), fmt.Sprintf("promptus-%d", os.Getuid()))
}

func stateDir() string {
	if d := os.Getenv("XDG_STATE_HOME"); d != "" {
		return filepath.Join(d, "promptus")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "state", "promptus")
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: promptus init bash | doctor | --version")
	os.Exit(2)
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "promptus:", err)
	os.Exit(1)
}
