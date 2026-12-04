# mitool

A personal CLI that keeps a **Debian-based** machine reproducible, plus a few
everyday tools. It runs offline, needs no daemon, and never requires root
for itself (it calls `sudo` only for the commands that need it).

> Status: under active development towards v1.0. This README only documents
> what works today; see [Roadmap](#roadmap) for what is coming.

## Install

Linux amd64 or arm64. No root needed; installs to `~/.local/bin`:

```sh
curl -fsSL https://raw.githubusercontent.com/FatPandaC8/mitool/main/scripts/install.sh | sh
# or, on a minimal Debian without curl:
wget -qO- https://raw.githubusercontent.com/FatPandaC8/mitool/main/scripts/install.sh | sh
```

The installer verifies the sha256 checksum (and GitHub build provenance when a
logged-in `gh` is available), installs bash/zsh completion, and never touches
your config or state repo. Pin a version with `MITOOL_VERSION=v0.1.0`.

| Task | Command |
|---|---|
| Upgrade | `mitool upgrade` (asks first), or re-run the installer |
| Uninstall | `mitool uninstall` (keeps `~/mitool-state`, config and `~/.local/state/mitool`) |
| From source | `go install github.com/FatPandaC8/mitool/cmd/mitool@latest` |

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
mitool github add <name>       Create an SSH key + ssh config entry for a GitHub account
mitool github rm <name>        Forget an account (asks; key files are kept)
mitool github ls               List accounts
mitool github test <name>      Check that GitHub accepts the account's key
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

## The state repo

`~/mitool-state` is a git repository that describes this machine; push it to
a **private** remote. See [docs/manifest.md](docs/manifest.md) for its format
and [docs/commands.md](docs/commands.md) for the workflow:

```
mitool init --remote git@github.com:you/mitool-state.git
mitool dotfiles add ~/.bashrc ~/.gitconfig ~/.config/fcitx5
mitool capture                      # apt repos/packages, other programs, dotfiles
git -C ~/mitool-state add -A && git -C ~/mitool-state commit -m dotfiles && git -C ~/mitool-state push -u origin main
mitool doctor                       # later: what drifted, what is not pushed

# after reinstalling:
mitool bootstrap git@github.com:you/mitool-state.git
```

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
| `~/.config/mitool/accounts.yaml` | GitHub accounts |
| `~/mitool-state/` | the state repo (mode 0700) |
| `~/.local/state/mitool/backup/<time>/` | everything apply or `dotfiles` replaced |
| `~/.local/state/mitool/journal.log` | every change mitool made |

## Roadmap

Towards v1.0 (the goal: move this machine from Kubuntu to Debian in one sitting):

- GitHub identities (N accounts) as a state resource
- an end-to-end restore test in CI

See [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) for how the code is organised.
