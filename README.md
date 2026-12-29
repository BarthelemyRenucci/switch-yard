<p align="center"><img src="docs/banner.svg" alt="switch-yard: three small creatures at work in fenced fields: one digs, one calls you, one milks a cow" width="100%"></p>

# switch-yard

Many [Claude Code](https://claude.com/claude-code) sessions, one yard. `sy` shows what each session is doing, tells you which one needs you, and takes you there, without leaving the terminal.

![Joining a session that waits, archiving another, then finding and resuming an old one](docs/demo.gif)

- **See everything.** One board for all your sessions, across accounts and repositories: running, waiting for you, idle, done, archived.
- **Jump.** `C-x b`, `RET`, and you are in the session that needs you.
- **Close the terminal.** Sessions run in a private `tmux` server, and go on without it.
- **Find old work.** Past sessions are indexed. Search them by prompt, title, repository, branch or pull request, and resume them with their own account and directory.
- **Remember what it was about.** Claude Haiku can write a short summary and keywords for each session, if you ask for it.
- **Use several accounts**, through [claude-swap](https://github.com/realiti4/claude-swap).

## Install

You need Linux, Go 1.26, `tmux` 3.3 or later, Claude Code, and claude-swap with at least one account.

```sh
go install github.com/BarthelemyRenucci/switch-yard/cmd/sy@latest
sy doctor
```

`go install` puts `sy` in `~/go/bin`, which must be in your `PATH`. Without an account in claude-swap yet, log in to Claude Code and run `cswap add` first.

`sy doctor` checks the setup. It also warns when Claude Code deletes transcripts after 30 days, its default: raise `cleanupPeriodDays` in `~/.claude/settings.json` to keep your history.

For completion, add one of these to your shell configuration:

```sh
source <(sy completion zsh)   # after compinit
source <(sy completion bash)
```

## A day with it

1. Run `sy` instead of `claude` in a project. With several accounts, it asks which one to use and can remember it for this directory.
2. Do the same in other projects, or press `C-x C-f`, in a session or on the board: it proposes the same directory, then those of your past sessions.
3. The bar at the bottom says when a session waits for you. Press `C-x b` for the board, then `RET` to join it.
4. Press `C-x k` when the work is done: after a confirmation, the session ends and goes to the archive. Press `C-x C-c`, or close the terminal, to leave it running.
5. Weeks later, press `C-s` on the board: a list shows each session on the whole width, with its summary and keywords, or else a prompt. In summaries, what matters most is in bold, and code in blue; `sy summarize <id>` makes an older one again. Type a few words, then press `RET` to take it up where you left it. `sy find` searches from a shell.

![The board, over a session](docs/board.png)

The bar on the left has the color of the account, and the dot that of the repository; two repositories may share one. The last line of a card says why the session waits, since when, and its pull request. A title too long for its card scrolls when you select it.

## Use

| Command | |
|---|---|
| `sy` | Start a session in this directory |
| `sy -a 2 -- --model opus` | Choose the account, and pass arguments to `claude` |
| `sy board` | Open the board |
| `sy find login redirect` | Search past sessions |
| `sy resume <id>` | Resume a session |
| `sy attach <id>` | Show a background session of Claude Code |
| `sy summarize` | Summarize past sessions, after telling how many calls it takes |
| `sy summarize -auto on` | Summarize sessions some ten minutes after they end, or once they have been idle for four hours, while a board is open |

In a session, every shortcut starts with `C-x`, so that those of your terminal keep working:

| Keys | |
|---|---|
| `C-x b` | Board |
| `C-x Right`, `C-x Left` | Next, previous session |
| `C-x C-f` | New session, in a directory to choose |
| `C-x k` | End the session and archive it |
| `C-x C-c` | Leave, with the session still running |
| `C-x C-x` | Send `C-x` to Claude Code |

When `C-x C-f` asks for the directory, type a few letters of the name to narrow the list, as in [fzf](https://github.com/junegunn/fzf), or a path from `/` or `~/` to go anywhere else:

| Keys | |
|---|---|
| `C-n`, `C-p`, arrows | Move |
| `RET` | Start the session in the selected directory |
| `TAB` | Look inside the selected directory |
| `C-l` | Go to the parent directory |
| `C-u` | Clear what was typed |
| `C-g` | Cancel |

On the board:

| Keys | |
|---|---|
| `C-n`, `C-p`, `C-f`, `C-b`, arrows | Move |
| `RET` | Join a live session, resume an ended one |
| `a` | Archive, or take out of the archive |
| `C-s` | Search, in the archive too |
| `C-x C-f` | New session, in a directory to choose; also during a search |
| `u` | Show or hide, at the bottom right, how much of its 5 hour limit each account has used |
| `C-g`, `q` | Close |

## Good to know

- `sy` never changes or deletes a transcript, and never reads credentials.
- While a board shows the limits, it runs `cswap list` every 3 minutes, which may ask Anthropic for the usage of your accounts. `u` stops it.
- Its index is `switch-yard/index.db` in `$XDG_DATA_HOME`, or else in `~/.local/share`, readable by you only. It holds your prompts. Deleting it loses the archive, the summaries and the settings, and the sessions whose transcript Claude Code has deleted; the rest is rebuilt.
- A session is resumed with the account that opened it. If that account is unknown, `sy` asks.
- Summaries are off until you ask for them. The extract of a session, at most a few pages, is sent with the account of that session. Do not change the default login (`cswap switch`) while summaries are made: a call that starts at that moment may use the new one. `sy` cannot prevent it, but notices it and stops. An account above 80 % of its quota is left alone; change that with `sy summarize -max-usage 50`.
- Sessions started outside `sy` are on the board, but only their own terminal can show them. `sy attach <id>` shows those that run in the background of Claude Code; `RET` gives their ID. A conversation that you move to the background stays on one card as long as its terminal shows it, and `C-x k` ends it there. If you leave that terminal in another way, the conversation goes on in the background until `claude stop <id>`.
- The session registry and the transcripts of Claude Code are not a public interface. An update may break `sy`: run `sy doctor` first.

## Develop

`make check` checks the format, vets, lints and tests. The end-to-end tests drive real `tmux` servers of their own, with a fake `cswap`.

The pictures of this page are generated: `docs/banner.py` draws the first one, and `docs/demo.py` films the real `sy` with made-up sessions.

## License

[MIT](LICENSE). This project is not affiliated with Anthropic.
