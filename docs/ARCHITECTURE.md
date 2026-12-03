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
internal/process/      /proc process listing and safe kill
internal/github/       GitHub SSH accounts (pre-v1 implementation, replaced in M7)
internal/doctor/       environment checks (replaced by the check engine in M5)
```

## Exit codes

| Code | Meaning |
|---|---|
| 0 | success |
| 1 | error, or the user declined a confirmation |
| 2 | `doctor` found drift (reserved; used from M5) |

## References

- http://www.catb.org/esr/writings/taoup/html/ (UNIX philosophy)
- https://docs.kernel.org/filesystems/proc.html (/proc)
