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
mitool doctor                  Check this machine and mitool's setup
mitool init                    Create mitool's config file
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

## Files

| Path | Purpose |
|---|---|
| `~/.config/mitool/config.yaml` | mitool settings (unknown keys are an error) |
| `~/.config/mitool/accounts.yaml` | GitHub accounts |

## Roadmap

Towards v1.0 (the goal: move this machine from Kubuntu to Debian in one sitting):

- `note`: quick capture and search in an Obsidian vault
- State repo (`~/mitool-state`): `init`, `bootstrap`, `capture`, `doctor`,
  `plan`, `apply` for apt packages and repos, dotfiles, scripts and GitHub
  identities

See [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) for how the code is organised.
