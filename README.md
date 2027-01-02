# Lumberjack

Lumberjack tracks a GitHub repository's open pull requests and automatically
creates, syncs, and cleans up a git **worktree** for each PR branch. Point it at
a repository once and a background daemon keeps a working tree on disk for every
open PR — created when the PR opens, removed when it closes — so you can jump
between branches without stashing, re-checking-out, or clobbering your main
checkout.

It runs as two pieces:

- a **daemon** — a background service that owns the state, runs an hourly sync,
  and performs every git worktree operation;
- a **CLI** (`lumberjack`) — the command you use, a thin client that talks to the
  daemon.

---

## Prerequisites

Lumberjack shells out to two host tools rather than reimplementing them, so both
must be installed and on your `PATH`:

| Tool                                                                | Why                                                  | Check            |
| ------------------------------------------------------------------- | ---------------------------------------------------- | ---------------- |
| **[git](https://git-scm.com)**                                      | all worktree operations                              | `git --version`  |
| **[GitHub CLI (`gh`)](https://cli.github.com)** — **authenticated** | GitHub API access; Lumberjack reuses your `gh` login | `gh auth status` |

Authenticate `gh` before using Lumberjack:

```sh
gh auth login
```

**Platform:** macOS is the only tested platform today. The daemon installs as a
per-user LaunchAgent (no `sudo`). Other operating systems may work but are
unsupported for now.

**To build from source** you also need [Go](https://go.dev) 1.26+. The repo uses
[mise](https://mise.jdx.dev) to pin the toolchain and provide tasks; installing
mise is optional but recommended.

Verify your prerequisites at any time with:

```sh
lumberjack doctor
```

It reports where `git` and `gh` are, their versions, and whether `gh` is
authenticated — and exits non-zero if anything is missing, so it's safe to use
in scripts. `doctor` does **not** need the daemon running.

---

## Installation

### With Homebrew (recommended)

```sh
brew tap ceilingfish/lumberjack https://github.com/ceilingfish/lumberjack
brew install ceilingfish/lumberjack/lumberjack
```

The tap lives in this repo, under [`HomebrewFormula/`](HomebrewFormula/) — hence
the repository URL on the `tap` line; without it Homebrew would look for a
separate `homebrew-lumberjack` repo.

The formula **builds from source** (it pulls in Homebrew's `go` as a build-only
dependency, and `gh` as a runtime one). That is deliberate: a binary you compile
locally never carries the `com.apple.quarantine` attribute, so Gatekeeper has
nothing to block — no _"cannot be opened because the developer cannot be
verified"_, no `xattr -d` dance, no `spctl` override. It costs about half a
minute of build time on first install.

Homebrew installs the CLI only. Register the daemon — a per-user LaunchAgent, no
`sudo` — yourself:

```sh
lumberjack install --daemon-only
lumberjack daemon start
```

The daemon is registered against the binary path it sees at that moment, and
Homebrew moves that path on every version bump, so re-register after upgrading:

```sh
brew upgrade lumberjack
lumberjack install --daemon-only --force
```

Shell completion is installed by the formula into Homebrew's completions
directory, so `lumberjack install`'s own completion-wiring step is unnecessary
here.

### With Go

```sh
go install github.com/ceilingfish/lumberjack@latest
```

This puts a `lumberjack` binary in `$(go env GOPATH)/bin` — make sure that's on
your `PATH`.

### From source (with mise)

```sh
git clone https://github.com/ceilingfish/lumberjack.git
cd lumberjack
mise run cli:build      # produces ./bin/lumberjack
./bin/lumberjack install # installs the CLI to ~/.local/bin and the daemon
```

`install` copies `./bin/lumberjack` to `~/.local/bin` (override with
`--bin-dir`) and registers the daemon against that installed copy — see
[Running from source](#running-from-source) for the full `install` reference,
including why it must be run from a built binary rather than `go run`.

---

## Running from source

For day-to-day development, `mise run cli:build` builds `./bin/lumberjack` and
`mise run cli:run` runs that build with your arguments appended, so any command
works:

```sh
mise run cli:build
mise run cli:run doctor          # = `./bin/lumberjack doctor`
mise run cli:run daemon run      # run the daemon in the foreground (Ctrl-C to stop)
mise run cli:run status          # any CLI command, against the latest build
```

Running the daemon this way (`daemon run`) ties it to your terminal with logs on
stdout and registers nothing with launchd — handy for iterating. To register it
as a login service, that is a separate step, and it matters how you do it.

**Installed CLI + daemon:** `install` copies the CLI to `~/.local/bin` and
registers the daemon pointing at that installed copy, in one step — but it
must be run from a **built binary**, never from `go run`, so build one first:

```sh
mise run cli:build
./bin/lumberjack install
lumberjack daemon start
```

> **Why not `go run . install`?** `go run` links the program to a
> **transient, content-addressed path** under a `go-build` directory — the hash
> changes every time you rebuild, and Go prunes the build cache over time. So the
> path is not a stable install target: register the service against it and the
> next build leaves launchd pointing at a binary that has moved or been pruned.
> The daemon then fails to launch and, under `KeepAlive`, crash-loops; a later
> `daemon start` fails with `launchctl … Load failed: 5`. `install`
> refuses to run from a `go run` build for exactly this reason and points you
> back here.

After rebuilding, upgrade the install in place with `--force`, which
stops and removes the old daemon registration then reinstalls with the new
binary path and environment (and overwrites the installed CLI copy):

```sh
mise run cli:build
./bin/lumberjack install --force
lumberjack daemon start
```

`install --cli-only` installs just the CLI binary; `install --daemon-only`
registers just the daemon (against the installed CLI copy if present,
otherwise the current durable binary). `uninstall` reverses `install`,
scoped by the same `--cli-only` / `--daemon-only` flags.

---

## Setup

### 1. Install and start the daemon

```sh
lumberjack install          # install the CLI (~/.local/bin) and register the daemon
lumberjack daemon start     # start it now
lumberjack daemon status    # confirm it's running
```

`install` writes a per-user LaunchAgent (`~/Library/LaunchAgents` on macOS) that
starts at login and restarts if it exits. You only do this once. (Run from a
built binary, not `go run` — see [Running from source](#running-from-source).)

### 2. Track a repository

From inside a GitHub repository checkout:

```sh
cd ~/code/my-project
lumberjack init
```

`init` registers the repository at the current directory (pass a path to point
elsewhere: `lumberjack init ~/code/other`). The daemon then tracks its open PRs
and, on each sync, reconciles worktrees for their branches. It prints where the
worktrees will be created.

### 3. Let it run — or sync on demand

The daemon syncs automatically every hour. To reconcile immediately:

```sh
lumberjack sync             # sync the repo in the current directory
lumberjack status           # show its last-sync detail and worktrees
```

That's the whole setup. New PRs get worktrees; closed PRs get theirs cleaned up.

---

## Everyday commands

Run `lumberjack <command> --help` for full details on any of these.

| Command                                                                                                      | Does                                                                                                                                                                                                                                                                                                                                                                                                 |
| ------------------------------------------------------------------------------------------------------------ | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `lumberjack doctor`                                                                                          | Check `git`/`gh` prerequisites (no daemon needed).                                                                                                                                                                                                                                                                                                                                                   |
| `lumberjack init [path]`                                                                                     | Start tracking the repository at `path` (default: current dir).                                                                                                                                                                                                                                                                                                                                      |
| `lumberjack delete NAME`                                                                                     | Stop tracking a repository — removes it and its worktrees from the database only (nothing on disk or GitHub).                                                                                                                                                                                                                                                                                        |
| `lumberjack list`                                                                                            | List every tracked repository.                                                                                                                                                                                                                                                                                                                                                                       |
| `lumberjack status [--repository NAME]`                                                                      | Last-sync detail for the repo in the current dir, or the named one.                                                                                                                                                                                                                                                                                                                                  |
| `lumberjack sync [--repository NAME]`                                                                        | Reconcile worktrees for the repo in the current dir, or the named one, now. Runs the repo's [setup command](#setting-up-new-worktrees) in every worktree still waiting for it, asking first if the command differs from the main branch's.                                                                                                                                                           |
| `lumberjack sync-all`                                                                                        | Sync **all** tracked repositories.                                                                                                                                                                                                                                                                                                                                                                   |
| `lumberjack tidy [--repository NAME] [--worktree BRANCH_OR_DIR] [--dry-run] [--lock-strategy STRATEGY]`      | Move worktrees that aren't in their idiomatic location (`<worktrees dir>/<name>-<branch slug>`) back into it. `--worktree` narrows it to one; `--dry-run` reports without moving. A locked worktree is prompted about — unlock it for the move and lock it again (default), skip it, delete the lock, or abort — and `--lock-strategy skip\|unlock\|delete\|abort` answers for all of them up front. |
| `lumberjack worktrees [--repository NAME]`                                                                   | List worktrees for the repo in the current dir, or the named one.                                                                                                                                                                                                                                                                                                                                    |
| `lumberjack worktree add BRANCH [--repository NAME]`                                                         | Create a worktree for `BRANCH` in the conventional location and run the repo's [setup command](#setting-up-new-worktrees) in it. Creates the branch off the default branch if it doesn't exist yet.                                                                                                                                                                                                  |
| `lumberjack worktree delete BRANCH_OR_DIR [--repository NAME]`                                               | Delete a worktree (prompts if it would lose commits; `--force` to skip).                                                                                                                                                                                                                                                                                                                             |
| `lumberjack set-login [LOGIN] [--repository NAME]`                                                           | Set the `gh` account for the repo in the current dir, or the named one.                                                                                                                                                                                                                                                                                                                              |
| `lumberjack set-authorship mine\|theirs\|auto [--worktree BRANCH_OR_DIR] [--repository NAME]`                | Mark a worktree as yours or someone else's, overriding the derived authorship; `auto` clears the override. Defaults to the worktree containing the current dir.                                                                                                                                                                                                                                      |
| `lumberjack setup-steps run`                                                                                 | Run the current worktree's setup command now, including again after a failure. Asks first if the command isn't trusted.                                                                                                                                                                                                                                                                              |
| `lumberjack setup-steps trust`                                                                               | Trust this worktree's `.lumberjack.yml` without running it, so Lumberjack stops asking about it. Every trusted version stays trusted.                                                                                                                                                                                                                                                                |
| `lumberjack install [--cli-only\|--daemon-only] [--force] [--autocomplete-shell <shell>\|--no-autocomplete]` | Install the CLI and/or daemon (see [Installation](#installation)).                                                                                                                                                                                                                                                                                                                                   |
| `lumberjack uninstall [--cli-only\|--daemon-only]`                                                           | Reverse `install`.                                                                                                                                                                                                                                                                                                                                                                                   |
| `lumberjack daemon start/stop/status`                                                                        | Manage the daemon's lifecycle once installed.                                                                                                                                                                                                                                                                                                                                                        |

`--repository NAME` resolves against a repository's name or its local path; omit it to target the tracked repository at the current working directory.

### Setting up new worktrees

Add a `.lumberjack.yml` to your repository to run a command in each new worktree:

```yaml
setup: |
  mise install --yes
  npm ci
```

To treat your own worktrees differently from the ones created for pull requests,
use `local` and `remote` instead:

```yaml
setup:
  local: |
    test -e .env.local || cp "$LUMBERJACK_REPOSITORY_PATH/.env.local" .
    mise install --yes
  remote: mise install --yes
```

- `remote` runs in worktrees a sync created for an open pull request, including
  your own. `local` runs in all others: those made by `worktree add`, and those you
  made by hand that Lumberjack picked up later.
- Leave a key out and that kind of worktree gets no setup.
- The command runs with `sh` from the worktree's root and stops at the first line
  that fails.

Two variables are added to the command's environment:

| Variable                     | Value                                     |
| ---------------------------- | ----------------------------------------- |
| `LUMBERJACK_REPOSITORY_PATH` | Full path to the repository's main checkout |
| `LUMBERJACK_WORKTREE_PATH`   | Full path to the worktree being set up    |

Setup runs once per worktree. If it fails, the worktree is kept and flagged; fix the
problem, then run `lumberjack setup-steps run` in it.

> [!WARNING]
> Setup also runs in worktrees you made yourself, so a command that overwrites files
> will overwrite yours. Use `cp -n`, or check first as in the example above. Some
> versions of `cp -n`, including the one in macOS, report a failure when the file
> exists, which stops setup; `test -e FILE || cp ...` doesn't.

#### When Lumberjack asks before running setup

Lumberjack uses the worktree's own `.lumberjack.yml`, then the main checkout's, then
the default branch's: the first one it finds. It runs the command without asking if:

- it's the same as the default branch's command for that kind of worktree;
- it's a `local` command and is the same as your main checkout's; or
- you've already trusted that exact file.

Otherwise `sync`, `sync-all`, `worktree add` and `setup-steps run` show you the command
and how it differs from the main branch's, and ask. If you say no, the worktree is still
created but nothing runs in it. The daemon's hourly sync never asks; it flags the
worktree so you can review it with `lumberjack sync`.

> [!WARNING]
> Only the setup command itself is compared. A pull request can change what an
> unchanged command does: `npm ci` runs install scripts from the pull request's
> `package.json`, and `make setup` runs its `Makefile`. If you don't trust everyone who
> can open pull requests, keep `remote` to commands that don't run code from the
> branch, or leave it out.

#### Upgrading from `steps`

The older `steps` list (`run-command` and `copy-file`) is no longer supported. A file
that still has it is reported as a setup failure and nothing runs. Move your commands
into `setup`, and replace each `copy-file` with a `cp`.

After you upgrade, the first sync runs setup in **every existing worktree**, which can
overwrite files in ones you're already using. This includes the daemon's hourly sync, so
check your command is safe to run in them first. Worktrees flagged as failed because of
an old `steps` file aren't retried; run `lumberjack setup-steps run` in each once you've
updated it.

### Using a specific GitHub account

If you're signed in to `gh` with more than one account, tell Lumberjack which one
a repository should operate under:

```sh
lumberjack set-login                 # pick interactively from your gh accounts
lumberjack set-login my-work-login   # or name one directly
```

---

## Shell completion

Lumberjack ships completion for common shells, with live suggestions for
repository names and `gh` logins.

`lumberjack install` sets this up for you: it detects the shell you ran it from
and offers to append one line to that shell's rc file. Say yes and open a new
shell. Steer it with flags:

```sh
lumberjack install --autocomplete-shell fish  # name the shell, skip the prompt
lumberjack install --no-autocomplete          # leave rc files alone
```

Off a terminal — in a script or CI — the step is skipped silently. If it fails,
the install still succeeds and prints the line to add by hand.
`lumberjack uninstall` offers to take the line back out.

To wire it up by hand, add the line for your shell:

| shell      | rc file                          | line                                                                  |
| ---------- | -------------------------------- | --------------------------------------------------------------------- |
| zsh        | `~/.zshrc`                       | `eval "$(lumberjack completion zsh)"`                                 |
| bash       | `~/.bash_profile` or `~/.bashrc` | `eval "$(lumberjack completion bash)"`                                |
| fish       | `~/.config/fish/config.fish`     | `lumberjack completion fish \| source`                                |
| powershell | `$PROFILE`                       | `lumberjack completion powershell \| Out-String \| Invoke-Expression` |

From a source checkout with no installed binary, the `shell-completion` mise
task prints the same script via `go run`:

```sh
eval "$(mise run shell-completion zsh)"
```

For a faster shell startup, generate the script once instead of on every launch:

```sh
lumberjack completion zsh > "${fpath[1]}/_lumberjack"
```

---

## Where Lumberjack keeps things

- **State & socket:** `~/.lumberjack/` (SQLite database, the daemon's Unix
  socket, and its PID file). Override the socket path with the
  `LUMBERJACK_SOCKET_PATH` environment variable.
- **Worktrees:** created under a per-repository parent directory that `init`
  reports; each is named from the repo and branch.

---

## Managing the daemon

```sh
lumberjack daemon status    # is it running? shows version and live PID
lumberjack daemon stop      # stop it
lumberjack daemon start     # start it again
```

If the daemon isn't running, CLI commands that need it will say so clearly rather
than fall back to touching your repositories directly.

---

## macOS menu-bar app (optional)

A native menu-bar companion app is available under [`macos/`](macos/README.md):
a live view of tracked repositories and their worktrees, with a native
notification when a worktree is cloned or deleted. It's a separate, opt-in
install — it doesn't affect the CLI/daemon install above — built with Xcode
from a Swift package that talks to the same daemon over its Unix socket. See
`macos/README.md` for building, installing, and running it.

**Partial/interim delivery:** the app updates by polling the daemon every
few seconds rather than consuming a real-time push stream, because the
daemon-side `Watch` RPC it's meant to consume (issue #13) has not landed
yet. Once #13 ships, the app's refresh loop should be switched over to
subscribe to that stream instead — see `macos/README.md` for detail.

---

## Building

The repository uses mise to manage tasks

### Building

You can build the OSX or CLI tool using the mise build commands:

```
mise run cli:build
mise run osx:build
mise run build # Builds the OSX widget and CLI
```

### Formatting

To check that the build meets all requirements you can use the `format` command:

```
mise run cli:format [ --check ]
mise run osx:format [ --check ]
mise run format # Checks the formatting of both OSX and CLI
```

### Testing

Runs the unit tests for CLI or OSX with

```
mise run cli:test
mise run osx:test
mise run test # Run all the OSX and CLI tests
```
