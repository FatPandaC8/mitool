# mitool

A lightweight, fast CLI for developer system setup and process management on Linux (Fedora/Debian).

## Install

```sh
go install github.com/FatPandaC8/mitool/cmd/mitool@latest
```

## Usage

```
mitool <command> [subcommand] [options]
```

### Commands

| Command | Description |
|---|---|
| `mitool init` | Bootstrap config directory and default config file |
| `mitool github <sub>` | Manage GitHub SSH accounts |
| `mitool process <sub>` | Inspect, monitor, and control processes |
| `mitool doctor` | Run system and environment diagnostics |

### `mitool github`

```
mitool github add <name>       Add a new GitHub SSH account
mitool github remove <name>    Remove an account
mitool github list             List all accounts
mitool github test <name>      Test SSH connection for an account
mitool github use <name>       Set git user.name/email and update remote for an account
```

### `mitool process`

```
mitool process list            List processes (PID, name, user, CPU%, memory, state, elapsed)
mitool process top             Live-refreshing process monitor (Ctrl+C to exit)
mitool process kill <pid>      Terminate a process (SIGTERM; use --force for SIGKILL)
mitool process run <exe> [args]  Start an executable and report its PID
```

**Flags for `list`:**
- `--sort cpu|mem|pid` — sort order (default: `pid`)
- `--name <filter>` — filter by process name substring
- `--pid <pid>` — show only the given PID
- `--no-cpu` — skip CPU sampling (faster, omits CPU% column)

**Flags for `top`:**
- `--interval <seconds>` — refresh interval (default: `2`)

**Flags for `kill`:**
- `--force` — send SIGKILL after SIGTERM timeout

### `mitool doctor`

Runs environment checks: git, SSH agent, config directory, Go toolchain, `/proc` access.

## Notes on CPU%

`process list` takes two time-separated samples from `/proc/[pid]/stat` (~200ms apart) to compute CPU percentage. Use `--no-cpu` for an immediate one-shot listing without the delay. CPU% may read 0% for very short-lived processes.

## MVP Scope

1. Bootstrap and configuration (`init`)
2. Git/SSH setup (`github`)
3. Doctor / system diagnostics (`doctor`)
4. Process inspection, monitoring, termination, and launching (`process`)

Package management and dev environment management are planned for future milestones. The `projects` and `dotfiles` modules are not part of the MVP.