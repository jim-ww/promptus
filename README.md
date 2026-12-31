# promptus

Fish-like interactive editing for bash: syntax highlighting, autosuggestions
from history, a completion menu, and fuzzy history search, with no
configuration needed.

Bash still parses and runs every command, so scripts, aliases, traps and
`bind` keep working as in plain bash. promptus only replaces line editing.
Completion uses bash's own completion scripts (bash-completion is loaded if
installed), and key bindings come from your inputrc and `bind` commands.

Requires bash 5.1 or later on Linux (tested with 5.2 and 5.3).

## Install

```sh
go install github.com/jim-ww/promptus@latest
```

Or use the Nix flake (`packages.default`, `homeManagerModules.default`):

```nix
programs.promptus = {
  enable = true;
  settings.HL_COMMAND = "1;32"; # PROMPTUS_HL_COMMAND
};
```

## Setup

Add this as the **last** line of `~/.bashrc`:

```sh
eval "$(promptus init bash)"
```

Bindings and `PROMPT_COMMAND` changed later, in `.bashrc` or at the prompt,
are picked up at the next prompt.

## Usage

- **Suggestions**: as you type, a matching history entry appears in grey,
  preferring commands run in the current directory and after the command
  you just ran, and skipping those that never succeeded
  (`PROMPTUS_SUGGEST_FAILED`); with no match in history,
  the only file or directory that completes the word. Right arrow or End
  accepts it; Alt-f accepts one word.
- **Tab**: completes, or opens a menu when there are several matches.
  Files are listed for any command; if no name starts with the word, those
  containing it are.
- **Up/Down**: search history for entries containing what you typed.
- **History** is bash's own `HISTFILE`. promptus adds the exit status and
  directory to its `#timestamp` lines; `HISTCONTROL`, `HISTIGNORE` and
  `set +o history` work as in bash. Each command takes two lines (more if
  multi-line), so `HISTFILESIZE` keeps about half as many commands as before:
  the default 500 holds about 250. To keep 10,000 commands, set
  `HISTFILESIZE=20000` and `HISTSIZE=10000`. Without a `HISTFILE`, commands
  are remembered for the session only.
- **Ctrl-R**: fuzzy history search.
- **Ctrl-Backspace**: deletes a word.
- **autocd**: type a directory name to `cd` into it.

vi mode (`set -o vi`) uses bash's vi keymaps.

## Configuration

Settings are shell variables. They take effect at the next prompt.

| Variable | Default | |
|---|---|---|
| `PROMPTUS_AUTOSUGGEST` | `1` | `0` turns off suggestions |
| `PROMPTUS_SUGGEST_FAILED` | `worked` | Suggest commands whose last run failed: `worked` if they succeeded before, `1` always, `0` never |
| `PROMPTUS_AUTOCD` | `1` | `0` leaves bash's `autocd` setting alone |
| `PROMPTUS_BASH_COMPLETION` | `1` | `0` skips loading bash-completion (set it before `init`) |
| `PROMPTUS_HL_COMMAND` | `32` | Colors, as SGR parameters (`1;32` is bold green) |
| `PROMPTUS_HL_ERROR` | `31` | |
| `PROMPTUS_HL_OPERATOR` | `36` | |
| `PROMPTUS_HL_STRING` | `33` | |
| `PROMPTUS_HL_VARIABLE` | `35` | |
| `PROMPTUS_HL_COMMENT` | `90` | |
| `PROMPTUS_HL_PATH` | `4` | |
| `PROMPTUS_HL_OPTION` | `34` | |
| `PROMPTUS_HL_SUGGESTION` | `90` | |
| `PROMPTUS_HL_UNSET_VARIABLE` | `31` | |
| `PROMPTUS_MENU_SELECTED` | `7` | |
| `PROMPTUS_MENU_DIR` | `34` | |
| `PROMPTUS_SEARCH_MATCH` | `1;36` | |
| `PROMPTUS_SEARCH_ACCENT` | `35` | |

If `NO_COLOR` is set, colors are turned off.

To bind keys only for promptus, put them in an `$if promptus` block in
inputrc. promptus adds two functions you can bind: `accept-suggestion` and
`accept-suggestion-word`.

```
$if promptus
"\C-e": accept-suggestion
$endif
```

## Troubleshooting

`promptus doctor` checks the running shell: the editor process, the hooks
and the key bindings.

## Limitations

- `shell-expand-line`, `alias-expand-line` and `spell-correct-word` do
  nothing.
- If the editor process dies, the shell falls back to plain readline.

## License

GPL-3.0-only
