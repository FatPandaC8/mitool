# mitool

A personal CLI that keeps a **Debian-based** machine reproducible, plus a few
everyday tools. It records what the machine should look like in a git repo
(`~/mitool-state`), tells you where the machine has drifted from it, and
rebuilds a fresh install from it in one command. It runs as your user, needs
no daemon and no paid service, and calls `sudo` only for the commands that
need it.

What the state repo covers:

| Resource | apply makes sure that… |
|---|---|
| apt repositories | the third-party repository and its signing key are configured |
| apt packages | the packages are installed (never removed) |
| dotfiles | the file or directory in `~` is a symlink into the state repo |
| GitHub accounts | each account has an SSH key known to GitHub, an ssh config entry and its git identity (per directory if you have several) |
| scripts | anything else (`.deb` downloads, install scripts): a `check` decides, an `apply` installs |

## Install

Linux amd64 or arm64. No root needed; installs to `~/.local/bin`:

```sh
curl -fsSL https://raw.githubusercontent.com/FatPandaC8/mitool/main/scripts/install.sh | sh
# or, on a minimal Debian without curl:
wget -qO- https://raw.githubusercontent.com/FatPandaC8/mitool/main/scripts/install.sh | sh
```

The installer verifies the sha256 checksum (and GitHub build provenance when a
logged-in `gh` is available), installs bash/zsh completion, and never touches
your config or state repo. Pin a version with `MITOOL_VERSION=v1.0.0`.

| Task | Command |
|---|---|
| Upgrade | `mitool upgrade` (asks first), or re-run the installer |
| Uninstall | `mitool uninstall` (keeps `~/mitool-state`, config and `~/.local/state/mitool`) |
| From source | `go install github.com/FatPandaC8/mitool/cmd/mitool@latest` |

## Quick start

On the machine you have now:

```sh
mitool init --remote git@github-personal:you/mitool-state.git   # a PRIVATE repo
mitool github add personal --user you --email you@example.org --key ~/.ssh/id_ed25519
mitool apply          # writes the ssh alias github-personal and the git identity
mitool capture        # asks about each installed repo, package, program and dotfile
mitool doctor         # what is not recorded, committed or pushed yet
git -C ~/mitool-state add -A && git -C ~/mitool-state commit -m state && git -C ~/mitool-state push -u origin main
```

After a reinstall (a fresh Debian, Ubuntu or derivative), one command
installs mitool and restores the machine from your state repo:

```sh
curl -fsSL https://raw.githubusercontent.com/FatPandaC8/mitool/main/scripts/install.sh | sh -s -- you/mitool-state
# without curl (a fresh Debian has wget):
wget -qO- https://raw.githubusercontent.com/FatPandaC8/mitool/main/scripts/install.sh | sh -s -- you/mitool-state
```

`you/mitool-state` is short for `https://github.com/you/mitool-state.git`;
any git URL works, including an ssh alias such as
`git@github-personal:you/mitool-state.git`. Nothing needs to be logged in
first: for a private repository mitool creates `~/.ssh/id_ed25519`, shows
the public key, waits while you paste it at
https://github.com/settings/ssh/new, checks it with `ssh -T`, and clones
over SSH. On Debian, if you gave the installer a root password, your user
has no sudo; mitool stops and prints the one command (as root) that fixes
it.

`bootstrap` installs git (after asking), clones the repo and runs `apply`,
which shows the whole plan and asks once. Day to day: `mitool doctor`
(exit 0 fine, 2 drift, 1 broken), `mitool capture` after installing
something, `mitool plan`/`mitool apply` after pulling changes made on another
machine.

See [docs/commands.md](docs/commands.md) for the workflows and
[docs/manifest.md](docs/manifest.md) for the state repo format.

## Commands

```
mitool note [CONTENT...]       Write a note into your Obsidian vault (-d folder, -n name; asks for the rest)
mitool note search <QUERY>     Find notes by name or content
mitool top                     CPU, RAM, swap, disk, and the apps using the most memory
mitool top --watch             Same, refreshed every 2s until Ctrl-C (--interval to change)
mitool top kill <app>          Terminate every process of an app (always asks)
mitool port [PORT]             Who listens on a port (all TCP ports without an argument; --udp adds UDP)
mitool port kill <PORT>        Terminate the process holding a port (always asks)
mitool process list            List processes (PID, name, user, CPU%, memory, state, elapsed)
mitool process kill <pid>      Terminate a process (always asks; --force sends SIGKILL after 5s)
mitool github add <name>       Add a GitHub account to the state repo (apply makes its key, ssh config, identity)
mitool github ls               List GitHub accounts and where each is used
mitool github use <name>       Use an account in the current repo (identity + origin remote)
mitool init                    Start the state repo (~/mitool-state); mitool's config moves into it
mitool bootstrap <git-url>     Fresh install: clone your state repo and apply it
mitool dotfiles add <path>...  Keep files in the state repo, symlinked back (secrets are refused/asked)
mitool dotfiles rm <path>...   Stop managing dotfiles (they become regular files again)
mitool dotfiles ls             Managed dotfiles and whether each is linked
mitool capture                 Record what is installed: apt, other programs, dotfiles (asks per item)
mitool doctor                  Check this machine against the state repo (exit 2 = drift)
mitool plan                    Show what apply would change (changes nothing)
mitool apply                   Make this machine match the state repo (shows the plan, asks once)
mitool version                 Print version information
mitool upgrade                 Replace the binary with the latest release (checksum-verified)
mitool uninstall               Remove the binary and completions; keeps your state repo
mitool completion bash|zsh     Print a shell completion script
```

Global flag: `-v/--verbose` prints every external command mitool runs.

## Everyday tools

### `process list` flags

- `--sort cpu|mem|pid` (default `pid`)
- `--name <text>` only processes whose name contains the text
- `--pid <pid>` only that PID
- `--no-cpu` skip the 200 ms CPU sampling

### `note`

```
mitool note -d Inbox -n "call bank" "before Friday"
mitool note -d Projects/mitool        # asks the name, opens $EDITOR for the content
git log -1 | mitool note -d Dev -n "last commit"
mitool note search docker
```

You choose the folder, the name and the content; whatever is not given as a
flag or argument is asked for (the content in `$VISUAL`/`$EDITOR`, else
nano or vi). Piped input becomes the content, and then `-d` and `-n` are
required.

- A note is never overwritten. If it exists, mitool asks before appending.
- A missing folder is created only after asking.
- Folders stay inside the vault: no `..`, no absolute paths, no hidden
  folders such as `.obsidian`, no symlinks that lead out. Characters
  Obsidian does not allow in names (`* " \ / < > : | ? # ^ [ ]`) are removed
  and mitool says so.
- The vault is `note.vault` in the config. On first use mitool lists the
  vaults Obsidian knows about and asks before saving your choice.

`note search` is case-insensitive and literal, over note names and contents
(hidden folders skipped). It uses ripgrep when installed, a plain scan
otherwise; there is no index to maintain. Shell completion offers the
vault's folders for `-d` and existing notes for `-n`.

### `top`

Processes are grouped into apps: a docker/podman container (shown by name),
a systemd service, or else every process running the same executable, so
VS Code's dozens of helper processes count as one `code`. Kernel threads are
one group.

Memory is PSS: memory shared between processes is split between them, so the
numbers add up instead of counting shared libraries many times. Other users'
processes can only be measured as RSS, which over-counts; they are marked
`~`. Run with `sudo` for exact numbers.

Flags: `--sort mem|cpu`, `-n 15` (rows), `--all`, `--watch`, `--interval 2s`.

`top kill <app>` matches the exact name, or a unique prefix. It sends
SIGTERM to the app's top processes first, then to children still running
after 2s; `--force` sends SIGKILL to anything left after 5s more. It refuses
containers (and prints the `docker stop` command), kernel threads, and the
shell running mitool, and warns that systemd services may restart.

### `port`

`port` shows the process, user and what manages it: a systemd service, a
desktop app scope, or a docker/podman container (ports published by
containers are resolved to the container name even though the listener is a
root-owned proxy). `port kill` refuses container ports and tells you the
`docker stop`/`podman stop` command instead, and warns that systemd services
may restart after a kill. Processes of other users show as `?`; run with
`sudo` to see them.

## Safety rules

- Every destructive action asks for confirmation. There is no `--yes` flag.
- If stdin is not an interactive terminal, destructive actions are refused
  instead of being auto-confirmed.
- `apply` only adds and fixes; it never uninstalls. Anything it replaces is
  moved to a timestamped backup first, never deleted.
- Private keys and credential stores (`~/.ssh/id_*`, `~/.gnupg`,
  `~/.config/gh/hosts.yml`, `.env`, `*.pem`…) are never added to the state
  repo. Other files are scanned for tokens and passwords; a match is shown
  redacted and must be confirmed by typing `yes`.
- mitool runs as your user and calls `sudo` per command when needed; never
  run `sudo mitool apply`.

## Files

| Path | Purpose |
|---|---|
| `~/.config/mitool/config.yaml` | mitool settings (unknown keys are an error), e.g. `note.vault` |
| `~/.config/mitool/git/<account>.gitconfig` | git identity of a GitHub account with `dirs` (written by apply) |
| `~/mitool-state/` | the state repo (mode 0700) |
| `~/.local/state/mitool/backup/<time>/` | everything apply or `dotfiles` replaced |
| `~/.local/state/mitool/journal.log` | every change mitool made |

## Limits

- apt-based systems only (Debian, Ubuntu and their derivatives); flatpak,
  snap and language package managers are covered only through scripts.
- apply never removes anything: dropping a package or dotfile from the state
  repo stops managing it, it does not uninstall it.
- Secrets are not synced: private keys are generated per machine, and files
  that look like credentials are refused or need a typed confirmation.
- SSH keys are added to GitHub by `gh` when it is logged in as that
  account; otherwise apply shows the key and waits while you paste it in
  GitHub's settings.

See [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) for how the code is organised.
