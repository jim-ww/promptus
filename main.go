package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"promptus/internal/editor"
	"promptus/internal/glue"
	"promptus/internal/proto"
	"promptus/internal/tty"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	switch os.Args[1] {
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

func runEditor() error {
	if p := os.Getenv("PROMPTUS_LOG"); p != "" {
		f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err == nil {
			log.SetOutput(f)
		}
	}
	t, err := tty.Open()
	if err != nil {
		return err
	}
	conn := proto.New(os.Stdin, os.Stdout)
	cmds := newCommandSet()

	complete := func(line string, point int) ([]string, error) {
		conn.Send("complete", line, strconv.Itoa(point))
		if err := conn.Flush(); err != nil {
			return nil, err
		}
		m, err := conn.Read()
		if err != nil {
			return nil, err
		}
		if m.Body == "" {
			return nil, nil
		}
		return strings.Split(m.Body, "\n"), nil
	}
	// shell command names are requested on the first edit, not at startup
	loadCommands := func() {
		if cmds.shell != nil {
			return
		}
		conn.Send("commands", "")
		if conn.Flush() != nil {
			return
		}
		if m, err := conn.Read(); err == nil && m.Kind == "commands" {
			cmds.setShell(strings.Split(m.Body, "\n"))
		}
	}
	ed := editor.New(t, complete, cmds.has)
	var prompt string

	for {
		m, err := conn.Read()
		if err != nil {
			return nil // bash closed the pipe
		}
		switch m.Kind {
		case "cwd":
			if err := os.Chdir(m.Body); err != nil {
				log.Print(err)
			}
		case "prompt":
			prompt = m.Body
		case "edit":
			point, _ := strconv.Atoi(first(m.Args))
			loadCommands()
			line, ok, ps0, err := ed.Edit(prompt, m.Body, point)
			if err != nil {
				log.Print(err)
			}
			if ok {
				conn.Send("ps0", ps0)
				conn.Send("accept", line)
			} else {
				conn.Send("cancel", "")
			}
			if err := conn.Flush(); err != nil {
				return err
			}
		}
	}
}

type commandSet struct {
	shell map[string]bool
	path  map[string]bool
}

func newCommandSet() *commandSet {
	c := &commandSet{path: map[string]bool{}}
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		ents, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range ents {
			c.path[e.Name()] = true
		}
	}
	return c
}

func (c *commandSet) setShell(names []string) {
	c.shell = make(map[string]bool, len(names))
	for _, n := range names {
		c.shell[n] = true
	}
}

func (c *commandSet) has(name string) bool {
	if strings.Contains(name, "/") {
		st, err := os.Stat(name)
		return err == nil && !st.IsDir() && st.Mode()&0o111 != 0
	}
	return c.shell[name] || c.path[name]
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

func first(s []string) string {
	if len(s) == 0 {
		return ""
	}
	return s[0]
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: promptus init bash")
	os.Exit(2)
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "promptus:", err)
	os.Exit(1)
}
