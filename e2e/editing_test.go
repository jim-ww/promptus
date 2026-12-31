// SPDX-License-Identifier: GPL-3.0-only

package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestRunAndOverlay(t *testing.T) {
	s := start(t, opts{})
	s.run("echo hello")
	s.waitFor("$ echo hello\nhello\n$")
}

func TestSuggestion(t *testing.T) {
	s := start(t, opts{})
	s.run("echo suggested")
	s.clear()
	s.typ("echo s")
	s.waitLast("$ echo suggested")
	s.waitCursor(8, -1)
	s.keys("Right", "Enter")
	s.waitFor("$ echo suggested\nsuggested\n$")
}

func TestSuggestionSkipsFailed(t *testing.T) {
	s := start(t, opts{})
	s.run("ls .")
	s.run("ls asdfasdasda")
	s.clear()
	s.typ("ls")
	s.waitLast("$ ls .")
}

func TestSuggestFailedSetting(t *testing.T) {
	s := start(t, opts{})
	s.run("ls .")
	s.run("ls asdfasdasda")
	s.run("PROMPTUS_SUGGEST_FAILED=1")
	s.clear()
	s.typ("ls")
	s.waitLast("$ ls asdfasdasda")
}

func TestTabListsDirectory(t *testing.T) {
	s := start(t, opts{})
	for _, f := range []string{"alpha.txt", "beta.txt"} {
		os.WriteFile(filepath.Join(s.Dir, f), nil, 0o600)
	}
	os.Mkdir(filepath.Join(s.Dir, "sub"), 0o700)
	s.typ("cat ")
	s.keys("Tab")
	s.waitFor("alpha.txt")
	s.waitFor("sub/")
	s.typ("b")
	s.keys("Tab")
	s.waitLast("$ cat beta.txt")
}

func TestAutocd(t *testing.T) {
	s := start(t, opts{})
	os.Mkdir(filepath.Join(s.Dir, "sub"), 0o700)
	s.run("sub")
	s.run("pwd")
	s.waitFor(filepath.Join(s.Dir, "sub") + "\n$")
}

func TestHistoryUp(t *testing.T) {
	s := start(t, opts{history: "echo from-bash-history\n"})
	s.run("echo one")
	s.run("echo two")
	s.clear()
	s.keys("Up")
	s.waitLast("$ clear")
	s.keys("Up")
	s.waitLast("$ echo two")
	s.keys("Down", "C-u")
	s.typ("bash-hist")
	s.keys("Up")
	s.waitLast("$ echo from-bash-history")
}

func TestHistorySearch(t *testing.T) {
	s := start(t, opts{})
	s.run("echo nix build")
	s.run("echo go test")
	s.clear()
	s.keys("C-r")
	s.waitFor("history ❯")
	s.typ("nix bdd")
	s.keys("C-h") // ctrl+backspace in tmux
	s.waitFor("history ❯ nix  ")
	s.typ("bld")
	s.keys("Left", "Left")
	s.typ("ui")
	s.waitFor("history ❯ nix build")
	s.keys("C-a", "C-k")
	s.typ("go")
	s.keys("Enter")
	s.waitLast("$ echo go test")
	s.keys("C-u", "C-r")
	s.typ("zzz")
	s.keys("Escape")
	s.waitLast("$")
}

func TestCtrlC(t *testing.T) {
	s := start(t, opts{})
	s.typ("echo abandoned")
	s.waitLast("$ echo abandoned")
	s.keys("C-c")
	s.waitFor("$ echo abandoned^C\n$")
	s.run("echo after")
	s.waitFor("^C\n$ echo after\nafter\n$")
}

func TestHistorySettings(t *testing.T) {
	for name, tt := range map[string]struct {
		after, cmd string
		memory     bool // still found in this session
	}{
		"ignorespace":   {"HISTCONTROL=ignoredups:ignorespace", " echo secret", false},
		"ignoreboth":    {"HISTCONTROL=ignoreboth", " echo secret", false},
		"multiline":     {"HISTCONTROL=ignoreboth", " echo 'secret", false},
		"HISTIGNORE":    {"HISTIGNORE='&:ls:[[:alpha:]]*secret'", "echo secret", false},
		"history off":   {"set +o history", "echo secret", false},
		"no HISTFILE":   {"unset HISTFILE", "echo secret", true},
		"HISTFILE null": {"HISTFILE=/dev/null", "echo secret", true},
	} {
		t.Run(name, func(t *testing.T) {
			s := start(t, opts{after: tt.after})
			s.typ(tt.cmd)
			s.keys("Enter")
			if name == "multiline" {
				s.waitLast(">")
				s.typ("secret2'")
				s.keys("Enter")
			}
			s.waitLast("$")
			s.clear()
			s.typ("secret")
			s.keys("Up")
			if tt.memory {
				s.waitLast("$ " + tt.cmd)
			} else {
				time.Sleep(100 * time.Millisecond)
				s.waitLast("$ secret")
			}
			s.keys("C-u")
			s.typ("exec sleep 100") // the editor exits
			s.keys("Enter")
			time.Sleep(200 * time.Millisecond)
			store, _ := os.ReadFile(s.histfile())
			if strings.Contains(string(store), "secret") {
				t.Errorf("stored:\n%s", store)
			}
			if strings.HasPrefix(tt.after, "HIST") && !tt.memory && !strings.Contains(string(store), "\nclear\n") {
				t.Errorf("other commands are not stored:\n%s", store)
			}
		})
	}
}

func TestHistoryFile(t *testing.T) {
	s := start(t, opts{history: "old\n", after: `PROMPT_COMMAND+=('history -a; history -n')`})
	s.run("false")
	s.typ("echo 'a")
	s.keys("Enter")
	s.waitLast(">")
	s.typ("b'")
	s.keys("Enter")
	s.waitLast("$")
	s.run("cd /")
	s.run("true")
	s.clear()
	s.run("history")
	s.waitFor("1  old\n    2  false\n    3  echo 'a b'\n    4  cd /\n    5  true\n    6  clear\n    7  history\n$")
	s.typ("exit")
	s.keys("Enter")
	want := regexp.MustCompile(`^old
#\d+ st=001 cwd=(/.*/work)
false
#\d+ st=000 cwd=(/.*/work)
echo 'a b'
#\d+ st=000 cwd=(/.*/work)
cd /
#\d+ st=000 cwd=/
true
#\d+ st=000 cwd=/
clear
#\d+ st=000 cwd=/
history
exit
$`)
	var b []byte
	for range 100 {
		if b, _ = os.ReadFile(s.histfile()); want.Match(b) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Errorf("history file:\n%s", b)
}

// Ctrl-C while the last command is being saved
func TestCtrlCWhileSaving(t *testing.T) {
	s := start(t, opts{})
	for i := range 40 {
		s.typ("true")
		s.keys("Enter")
		time.Sleep(time.Duration(i%10) * time.Millisecond)
		s.keys("C-c")
	}
	s.waitLast("$")
	s.clear()
	s.run("echo alive")
	s.waitFor("alive\n$")
}

func TestCompletionWithIFS(t *testing.T) {
	s := start(t, opts{after: `f() { COMPREPLY=("p$COMP_POINT-$COMP_CWORD"); }; complete -o nospace -o nosort -F f foo; IFS=:`})
	s.typ("foo p")
	s.keys("Tab")
	s.typ("z")
	s.waitLast("$ foo p5-1z")
}

func TestShellOptions(t *testing.T) {
	for _, o := range []string{"-u", "-e"} {
		t.Run(o, func(t *testing.T) {
			s := start(t, opts{after: "set " + o})
			s.run("echo one")
			s.run("echo two")
			s.waitFor("$ echo one\none\n$ echo two\ntwo\n$")
		})
	}
}

func TestLineWithSubstitution(t *testing.T) {
	s := start(t, opts{})
	s.run("echo $(echo a) f")
	s.waitFor("$ echo $(echo a) f\na f\n$")
}

func TestIntTrapKept(t *testing.T) {
	s := start(t, opts{after: `trap 'echo "it is" mine' INT`})
	s.run("echo one")
	s.run("trap -p INT")
	s.waitFor("\ntrap -- 'echo \"it is\" mine' SIGINT\n$")
	s.run("trap - INT")
	s.run("trap -p INT; echo none")
	s.waitFor("echo none\nnone\n$")
}

// Ctrl-C before the editor took over the terminal arrives as SIGINT.
func TestCtrlCWhileStarting(t *testing.T) {
	s := start(t, opts{})
	for i := range 30 {
		s.tmux("send-keys", "x")
		time.Sleep(time.Duration(i%10) * time.Millisecond)
		s.tmux("send-keys", "C-c")
		s.waitLast("$")
		s.typ(fmt.Sprintf("echo n%d", i))
		s.keys("Enter")
		s.waitFor(fmt.Sprintf("$ echo n%d\nn%d\n$", i, i))
	}
}

func TestCtrlDExits(t *testing.T) {
	s := start(t, opts{})
	s.run("false")
	s.keys("C-d")
	s.wait("shell exit", func(string) bool {
		return s.tmuxFails("has-session")
	})
}

func (s *term) tmuxFails(args ...string) bool {
	return runQuiet("tmux", append([]string{"-S", s.sock}, args...)...) != nil
}

func TestContinuationLine(t *testing.T) {
	s := start(t, opts{})
	s.typ(`echo "a`)
	s.keys("Enter")
	s.waitLast(">")
	s.typ(`b"`)
	s.keys("Enter")
	s.waitFor("$ echo \"a\n> b\"\na\nb\n$")
	s.clear()
	s.keys("Up", "Up")
	s.waitFor("$ echo \"a\nb\"") // one history entry
}

func TestCtrlCInContinuation(t *testing.T) {
	s := start(t, opts{})
	s.typ(`echo "a`)
	s.keys("Enter")
	s.waitLast(">")
	s.typ("xx")
	s.waitLast("> xx")
	s.keys("C-c")
	s.waitFor("> xx^C\n$")
	s.run("echo after")
	s.waitFor("> xx^C\n$ echo after\nafter\n$")
}

func TestInputrc(t *testing.T) {
	s := start(t, opts{inputrc: `"\e[5D": backward-word
"\C-o": accept-suggestion
"\ep": "echo macro"
`})
	s.typ("echo abc")
	s.keys("Left")
	s.waitCursor(9, -1)
	s.keys("C-e", "C-u", "M-p")
	s.waitLast("$ echo macro")
	s.keys("Enter")
	s.waitLast("$")
	s.typ("echo m")
	s.keys("C-o")
	s.waitLast("$ echo macro")
}

func TestTerminalReplyDropped(t *testing.T) {
	s := start(t, opts{})
	s.run(`printf '\e[18t'`)
	s.waitLast("$")
}

func TestProgrammableCompletion(t *testing.T) {
	s := start(t, opts{before: `_fruit() { COMPREPLY=($(compgen -W "apple apricot banana" -- "$2")); }
complete -F _fruit fruit`})
	s.typ("fruit a")
	s.keys("Tab")
	s.waitFor("apple")
	s.waitFor("apricot")
	s.waitFor("$ fruit ap\n") // the common prefix
	s.typ("p")
	s.keys("Tab")
	s.waitLast("$ fruit apple")
}

func TestUserWidget(t *testing.T) {
	s := start(t, opts{before: `bind -x '"\C-t": READLINE_LINE+=" widget"; READLINE_POINT=${#READLINE_LINE}'`})
	s.typ("echo")
	s.keys("C-t")
	s.waitLast("$ echo widget")
	s.keys("Enter")
	s.waitFor("\nwidget\n$")
}

func TestViMode(t *testing.T) {
	s := start(t, opts{before: "set -o vi"})
	s.typ("echo one two")
	s.keys("Escape")
	s.typ("bdw")
	s.waitLast("$ echo one")
	s.typ("0wcwhi")
	s.keys("Escape", "Enter")
	s.waitFor("\nhi\n$")
}

func TestSyntaxColors(t *testing.T) {
	s := start(t, opts{})
	s.typ("echo x | nosuchcommand")
	s.waitLast("$ echo x | nosuchcommand")
	out := s.tmux("capture-pane", "-p", "-e")
	if !strings.Contains(out, "\x1b[32mecho") || !strings.Contains(out, "\x1b[31mnosuchcommand") {
		t.Errorf("colors missing:\n%q", out)
	}
}

func TestFallbackWhenEditorDies(t *testing.T) {
	s := start(t, opts{})
	s.run("kill $__promptus_pid")
	s.typ("echo still")
	s.keys("Enter")
	s.waitFor("\nstill\n$")
	s.typ("echo works")
	s.keys("Enter")
	s.waitFor("\nworks\n$")
}

func TestUserAndHostCompletion(t *testing.T) {
	s := start(t, opts{before: `printf '127.0.0.1 localhost\n10.0.0.1 example.org other.example.org\n' > "$HOME/hosts"; HOSTFILE=$HOME/hosts`})
	s.typ("echo me@exa")
	s.keys("Tab")
	s.waitLast("$ echo me@example.org")
	s.keys("C-u")
	s.typ("echo ~ro")
	s.keys("Tab")
	s.waitLast("$ echo ~root/")
}

func TestInitialAndEmptyCompletion(t *testing.T) {
	s := start(t, opts{before: `_iw() { COMPREPLY=($(compgen -W "initial-$1" -- "$2")); }
_ew() { COMPREPLY=(empty-$1); }
complete -I -F _iw
complete -E -F _ew`})
	s.typ("ini")
	s.keys("Tab")
	s.waitLast("$ initial-_InitialWorD_")
	s.keys("C-u", "Tab")
	s.waitLast("$ empty-_EmptycmD_")
}

func TestKeySequences(t *testing.T) {
	s := start(t, opts{
		inputrc: `"\C-x\C-t": "echo seq"` + "\n" + `"\C-xp": "\C-a\C-kprintf ok\n"` + "\n",
		before:  `bind -x '"\C-x\C-w": READLINE_LINE+=" widget"; READLINE_POINT=${#READLINE_LINE}'; unset VISUAL; EDITOR='sed -i s/foo/bar/'`,
	})
	s.keys("C-x", "C-t") // a macro at an empty prompt, where readline has the keys
	s.waitLast("$ echo seq")
	s.keys("C-x", "C-w")
	s.waitLast("$ echo seq widget")
	s.keys("C-u")
	s.typ("echo foo")
	s.keys("C-x", "C-e")
	s.waitFor("$ echo bar\nbar\n$")
	s.typ("junk")
	s.keys("C-x", "p") // a macro with editing keys and Enter
	s.waitFor("\nok$")
}

func TestOperateAndGetNext(t *testing.T) {
	s := start(t, opts{})
	s.run("echo one")
	s.run("echo two")
	s.run("echo three")
	s.keys("Up", "Up")
	s.waitLast("$ echo two")
	s.keys("C-o")
	s.waitFor("$ echo two\ntwo\n$ echo three")
	s.keys("Enter")
	s.waitFor("$ echo three\nthree\n$")
}

func TestHistoryExpandLine(t *testing.T) {
	s := start(t, opts{})
	s.run("echo hi")
	s.typ("echo !!")
	s.keys("M-^")
	s.waitLast("$ echo echo hi")
	s.keys("C-u")
	s.run("history 2")
	s.waitFor("echo hi\n") // still in bash's history
}

func TestUserBindingOfTakenOverKey(t *testing.T) {
	s := start(t, opts{before: "bind Space:magic-space"})
	s.run("echo hi")
	s.typ("echo !! x")
	s.waitLast("$ echo echo hi x")
}

func TestWidgetBoundAfterInit(t *testing.T) {
	s := start(t, opts{after: `bind -x '"\C-t": READLINE_LINE+=" late"; READLINE_POINT=${#READLINE_LINE}'`})
	s.typ("echo")
	s.keys("C-t")
	s.waitLast("$ echo late")
	s.keys("C-u")
	s.run(`bind -x '"\C-g": READLINE_LINE+=" later"; READLINE_POINT=${#READLINE_LINE}'`)
	s.typ("echo")
	s.keys("C-g")
	s.waitLast("$ echo later")
}

func TestDebugTrapNotRunForEditing(t *testing.T) {
	// the usual prompt timer: started by the DEBUG trap, stopped in
	// PROMPT_COMMAND; typing must not count
	s := start(t, opts{
		before: `PROMPT_COMMAND='st=$?; t=$((SECONDS - ${t0:-$SECONDS})); unset t0'`,
		after:  `trap 't0=${t0:-$SECONDS}; printf "%s\n" "$BASH_COMMAND" >>"$HOME/debug"' DEBUG`,
	})
	s.run("true")
	s.typ("echo $?")
	time.Sleep(2100 * time.Millisecond)
	s.keys("Enter")
	s.waitLast("$")
	s.run("echo t=$t")
	s.waitFor("t=0\n")
	s.run("false")
	s.run("echo st=$st")
	s.waitFor("st=1\n") // $? as the user's PROMPT_COMMAND sees it
	s.run("cat $HOME/debug")
	if sc := s.screen(); strings.Contains(sc, "__promptus_edit") {
		t.Errorf("DEBUG trap ran for the editor:\n%s", sc)
	}
}

func TestViCommandKeymapFromBash(t *testing.T) {
	// a user binding in the vi-command keymap: x moves left instead of deleting
	s := start(t, opts{before: "set -o vi; bind -m vi-command '\"x\": backward-char'"})
	s.typ("echo abc")
	s.keys("Escape")
	s.typ("xxD")
	s.waitLast("$ echo")
	s.typ("a")
	s.typ("def")
	s.keys("Escape")
	s.typ("0dw.")
	s.waitLast("$")
}

func TestDisplayShellVersion(t *testing.T) {
	s := start(t, opts{})
	s.typ("echo x")
	s.keys("C-x", "C-v")
	s.waitFor("$ echo x\nGNU bash, version ")
	s.keys("Enter")
	s.waitFor("\nx\n$")
}

func TestBackspaceWithCtrlHBinding(t *testing.T) {
	s := start(t, opts{before: `bind '"\C-h": backward-kill-word'`})
	s.typ("echo one two")
	s.keys("BSpace")
	s.waitLast("$ echo one tw")
	s.keys("C-h")
	s.waitLast("$ echo one")
}

func TestPromptCommandAssignedAfterInit(t *testing.T) {
	s := start(t, opts{})
	s.typ("PROMPT_COMMAND=x=1")
	s.keys("Enter")
	s.typ(`echo "${PROMPT_COMMAND[0]##*; }" ${PROMPT_COMMAND[@]: -1}`)
	s.keys("Enter")
	s.waitFor("\nx=1 __promptus_precmd\n$")
}

func TestBindAfterInit(t *testing.T) {
	s := start(t, opts{})
	s.typ(`bind '"\C-t": beginning-of-line'; bind '"\C-g": "hello"'`)
	s.keys("Enter")
	s.typ("cho x")
	s.keys("C-t")
	s.typ("e")
	s.keys("Enter")
	s.waitFor("\nx\n$")
	s.keys("C-g") // macro at an empty prompt
	s.waitLast("$ hello")
	s.keys("C-t")
	s.typ("echo ")
	s.keys("Enter")
	s.waitFor("\nhello\n$")
}

func TestDebugTrapKeptAfterCtrlC(t *testing.T) {
	s := start(t, opts{after: `trap '[[ $BASH_COMMAND == echo* ]] && printf "dbg %s\n" "$BASH_COMMAND"' DEBUG`})
	s.typ("abc")
	s.keys("C-c")
	s.typ("echo x")
	s.keys("Enter")
	s.waitFor("\ndbg echo x\nx\n$")
}

func TestReReadInitFile(t *testing.T) {
	s := start(t, opts{before: `export INPUTRC=$HOME/rc; : >"$INPUTRC"`})
	s.typ(`echo '"\C-t": beginning-of-line' >"$INPUTRC"`)
	s.keys("Enter")
	s.typ("cho x")
	s.keys("C-x", "C-r", "C-t")
	s.typ("e")
	s.keys("Enter")
	s.waitFor("\nx\n$")
	s.typ("cho y") // bash read it too
	s.keys("C-t")
	s.typ("e")
	s.keys("Enter")
	s.waitFor("\ny\n$")
}

func TestProgcompAlias(t *testing.T) {
	s := start(t, opts{before: `PROMPTUS_BASH_COMPLETION=0; shopt -s progcomp_alias; complete -W "alpha beta" mycmd; alias m='mycmd -x'; complete -r -D`})
	s.typ("m al")
	s.keys("Tab")
	s.waitLast("$ m alpha")
}

func TestDoctor(t *testing.T) {
	s := start(t, opts{})
	s.typ("promptus doctor; echo status=$?")
	s.keys("Enter")
	s.waitFor("status=0\n$")
	if sc := s.screen(); strings.Contains(sc, "FAIL") || !strings.Contains(sc, "ok    keys start the editor") {
		t.Errorf("screen:\n%s", sc)
	}
}

func TestViSearch(t *testing.T) {
	s := start(t, opts{before: "set -o vi", history: "echo one\necho two\n"})
	s.keys("Escape")
	s.typ("/echo")
	s.waitLast("$ /echo")
	s.waitCursor(7, -1)
	s.keys("Enter")
	s.waitLast("$ echo two")
	s.waitCursor(2, -1)
	s.typ("n")
	s.waitLast("$ echo one")
	s.keys("Enter")
	s.waitFor("\none\n$")
}

func TestPathSuggestion(t *testing.T) {
	s := start(t, opts{})
	os.WriteFile(filepath.Join(s.Dir, "unique-name.txt"), []byte("contents\n"), 0o644)
	s.typ("cat uni")
	s.waitLast("$ cat unique-name.txt") // the rest in grey
	s.waitCursor(9, -1)
	s.keys("Right", "Enter")
	s.waitFor("\ncontents\n$")
}

func TestPasteHistory(t *testing.T) {
	s := start(t, opts{})
	s.clear()
	s.tmux("set-buffer", "echo pasted")
	s.tmux("paste-buffer", "-p", "-d")
	s.waitLast("$ echo pasted")
	if sc := s.tmux("capture-pane", "-p", "-e"); !strings.Contains(sc, "\x1b[32mecho") {
		t.Errorf("pasted line not highlighted:\n%q", sc)
	}
	s.keys("Enter")
	s.waitFor("\npasted\n$")
	want := regexp.MustCompile(`#\d+ st=000 cwd=[^\n]*\necho pasted\n`)
	var b []byte
	for range 100 {
		if b, _ = os.ReadFile(s.histfile()); want.Match(b) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !want.Match(b) {
		t.Errorf("history file:\n%s", b)
	}

	s.clear()
	s.tmux("set-buffer", "echo one\necho two")
	s.tmux("paste-buffer", "-p", "-d")
	s.waitFor("$ echo one\necho two")
	if strings.Contains(s.screen(), "\none\n") {
		t.Fatal("pasted lines ran before Enter")
	}
	s.keys("Enter")
	s.waitFor("$ echo one\necho two\none\ntwo\n$") // repainted once
	if sc := s.tmux("capture-pane", "-p", "-e"); !strings.Contains(sc, "\x1b[32mecho") {
		t.Errorf("accepted lines not highlighted:\n%q", sc)
	}
	want = regexp.MustCompile(`#\d+ cwd=[^\n]*\necho one\n#\d+ st=000 cwd=[^\n]*\necho two\n`)
	for range 100 {
		if b, _ = os.ReadFile(s.histfile()); want.Match(b) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !want.Match(b) {
		t.Errorf("history file:\n%s", b)
	}
}
