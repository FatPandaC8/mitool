# Architecture

## Principles

- **One static binary**, built with `CGO_ENABLED=0` for linux/amd64 and linux/arm64.
- **Offline, no daemon, hardware-independent.** Features that depend on the
  machine detect it at runtime and skip themselves when they do not apply.
- **Every external program goes through `internal/sys`.** Tests swap in
  `sys.Fake`, `plan` provably changes nothing, and `sudo` is used in one place.
- **Every question goes through `internal/ui`.** Destructive actions always ask;
  without a terminal they are refused.
- **No abstraction without a second consumer.** No database, plugin system,
  provider layer or workflow engine.

## Layout

```
cmd/mitool/            main: builds the App and runs cobra
internal/cli/          one file per command group; thin: parse args, call domain code, render
internal/ui/           output, tables, prompts and confirmations
internal/sys/          Runner interface, real Exec, test Fake
internal/config/       config file, XDG paths, strict YAML helpers, atomic writes
internal/version/      build metadata injected by -ldflags
internal/selfupdate/   upgrade (GitHub release + sha256 verify + atomic replace) and uninstall
internal/procfs/       /proc readers: stat, status, PSS, cgroup owner, sockets, fixtures for tests
internal/port/         listening sockets → processes, services, containers (via docker/podman ps)
internal/process/      process listing, safe kill, group kill (on top of procfs)
internal/note/         vault path rules (inside-only, never overwrite), Obsidian vault detection, search (rg or scan)
internal/top/          system summary + processes grouped into apps (container > service > exe), PSS
internal/github/       GitHub SSH accounts (pre-v1 implementation, replaced in M7)
internal/doctor/       environment checks (replaced by the check engine in M5)
scripts/install.sh     POSIX installer (curl or wget, checksum, ~/.local/bin, completions)
test/e2e/              container tests against a clean debian:stable
```

## Exit codes

| Code | Meaning |
|---|---|
| 0 | success |
| 1 | error, or the user declined a confirmation |
| 2 | `doctor` found drift (reserved; used from M5) |

## Releases

Pushing a `v*` tag runs `.github/workflows/release.yaml`: tests, GoReleaser
(linux amd64/arm64 static binaries as `mitool_linux_<arch>.tar.gz`, plus
`checksums.txt`) and a GitHub build-provenance attestation. Asset names carry
no version so `releases/latest/download/<asset>` always resolves to the newest
release. CI runs `test/e2e/install.sh` against a snapshot build.

## References

- http://www.catb.org/esr/writings/taoup/html/ (UNIX philosophy)
- https://docs.kernel.org/filesystems/proc.html (/proc)
