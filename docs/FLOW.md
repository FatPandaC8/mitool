# mitool Architecture

## Command Entry Points

```
mitool <command> [subcommand] [options]
```

Dispatch is handled by `internal/cli.Registry` — a zero-dependency command map
that holds all top-level commands. Each command implements the `cli.Command`
interface (`Name`, `Help`, `Run`).

## Package Structure

```
mitool/
├── cmd/mitool/
│   └── main.go                    # Builds registry, registers all commands, calls Run(os.Args[1:])
│
├── internal/
│   ├── cli/
│   │   ├── command.go             # Command interface
│   │   └── registry.go            # Registry: dispatch, usage, sorted listing
│   │
│   ├── commands/
│   │   ├── init.go                # mitool init — bootstrap config dir
│   │   ├── github.go              # mitool github {add,remove,list,test,use}
│   │   ├── process.go             # mitool process {list,top,kill,run}
│   │   └── doctor.go              # mitool doctor
│   │
│   ├── config/
│   │   ├── config.go              # Config struct + YAML marshal/unmarshal
│   │   └── paths.go               # HomeDir, ConfigDir, AccountsFile, SSHConfigFile
│   │
│   ├── doctor/
│   │   └── checks.go              # Check interface, DefaultChecks, RunAll
│   │
│   ├── github/
│   │   ├── models.go              # Account, AccountStore
│   │   ├── repository.go          # LoadAccounts, SaveAccounts, RemoveAccount, GetAccount
│   │   ├── ssh.go                 # GenerateKey, TestSSH, TestSSHAccount
│   │   └── ssh_config.go          # AddSSHConfig, RemoveSSHConfig
│   │
│   └── process/
│       ├── proc_linux.go          # /proc/[pid]/stat parser (linux only)
│       ├── proc_stub.go           # Non-Linux stub returning ErrUnsupportedPlatform
│       ├── memory_linux.go        # ReadMemInfo (/proc/meminfo), readProcessRSS
│       ├── cpu_linux.go           # clkTck, CPUSample, SampleCPU, CPUPercent
│       ├── list.go                # ListProcesses, GetProcess, expandState
│       ├── filter.go              # ProcessInfo model, filterProcesses, sortProcesses
│       ├── kill.go                # KillProcess (SIGTERM→wait→optional SIGKILL)
│       ├── run.go                 # RunProcess (no shell, LookPath, detached)
│       └── format.go              # FormatTable, humanBytes, humanDuration, truncate
│
├── templates/go/basic.yaml        # Embedded Go project scaffolding template
├── embed.go                       # //go:embed directive
├── go.mod                         # Module: github.com/FatPandaC8/mitool
│                                  # Deps: go.yaml.in/yaml/v4 only
└── README.md
```

## Data Flow: `mitool process list`

```
main.go
  └─ registry.Run(os.Args[1:])
       └─ ProcessCmd.Run(["list", "--sort", "cpu"])
            └─ runProcessList()
                 ├─ flag.FlagSet.Parse()
                 ├─ process.ListProcesses(opts)
                 │    ├─ os.ReadDir("/proc")           → list PIDs
                 │    ├─ sampleAllCPU(pids)            → first CPU snapshot (map[pid]CPUSample)
                 │    ├─ time.Sleep(200ms)
                 │    ├─ for each pid:
                 │    │    ├─ parseStat(pid)           → rawStat from /proc/pid/stat
                 │    │    ├─ readProcessRSS(pid)      → VmRSS from /proc/pid/status
                 │    │    ├─ SampleCPU(pid) + CPUPercent(s1, s2)
                 │    │    └─ processOwner(pid)        → username from /proc/pid/status
                 │    ├─ filterProcesses(results, opts)
                 │    └─ sortProcesses(results, "cpu")
                 └─ process.FormatTable(os.Stdout, procs, showCPU=true)
```

## CPU% Calculation

```
delta_ticks = (utime₂ + stime₂) - (utime₁ + stime₁)   [from /proc/pid/stat fields 14,15]
delta_secs  = wall₂ - wall₁                              [time.Duration.Seconds()]
cpu%        = (delta_ticks / SC_CLK_TCK / delta_secs) / numCPU × 100

SC_CLK_TCK: read once via `getconf CLK_TCK`, cached with sync.Once; fallback 100.
Interval:   200ms for one-shot list; configurable (--interval) for top mode.
```

## Design Principles

- **Zero new dependencies** — process module uses stdlib + `/proc` only.
- **No daemon** — all commands are one-shot or explicitly refreshing (`top`).
- **No shell interpolation** — `RunProcess` uses `exec.LookPath` + direct `cmd.Start`.
- **Safety first** — `KillProcess` refuses PID 1 and self; prefers SIGTERM; SIGKILL only on `--force`.
- **Platform stub** — non-Linux builds compile cleanly via `proc_stub.go`.
- **Testable internals** — `parseStatBytes` takes `[]byte`, `signalSender` is injectable.

## References

- http://www.catb.org/esr/writings/taoup/html/ — UNIX philosophy
- https://aosabook.org/en/index.html — Architecture of Open Source Applications
- https://docs.kernel.org/filesystems/proc.html — /proc filesystem reference