# mcmon

A Linux system monitor for the terminal: one Bubble Tea TUI for CPU, memory,
disks, network, GPUs, processes, apps and services, plus a stable JSON mode for
scripts and dashboards.

[![CI](https://github.com/sk3y04/mcmon/actions/workflows/ci.yml/badge.svg)](https://github.com/sk3y04/mcmon/actions/workflows/ci.yml)
[![License: GPL-3.0-or-later](https://img.shields.io/badge/license-GPL--3.0--or--later-blue.svg)](LICENSE)
[![Go 1.27+](https://img.shields.io/badge/go-1.27%2B-00ADD8.svg)](go.mod)

```
 [1 Performance: Overview]  2 Apps  3 Processes  4 Services                                  testhost · up 3d 4h 5m · 1s 
╭─ ▸ CPU  AMD Ryzen 9 7950X ───────────────────────────────╮ ╭─ Memory ────────────────────────────────────────────────╮
│util       37.5 %  ███████████████░░░░░░░░░░░░░░░░░░░░░░░░│ │used      24.0 GiB / 64.0 GiB  37.5 %                    │
│spark                       ▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄│ │█████████████████████░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░│
│freq      4200.0 MHz (cpufreq) · load 0.5 0.6 0.7         │ │spark                      ▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄│
│temp      61.5 °C · 1 socket · 4 threads · 120 procs      │ │cache     12.0 GiB · buffers 1.0 MiB · avail 40.0 GiB    │
│                                                          │ │swap      1.0 GiB / 8.0 GiB  12.5 %                      │
│per-core · package temp                                   │ │free      20.0 GiB                                       │
│cpu0  █░░░░░░░  10.0%   62°C cpu1  ██░░░░░░  20.0%   62°C │ │modified  1.0 MiB                                        │
│cpu2  ██░░░░░░  30.0%   62°C cpu3  ███████░  90.0%   62°C │ │standby   15.0 GiB                                       │
│kernel    12.5 %                                          │ │dirty     1.0 MiB                                        │
│caches    L1 64.0 KiB · L2 1.0 MiB · L3 64.0 MiB          │ │zram      orig 100.0 MiB · compr 40.0 MiB                │
│tuning    governor powersave · driver amd-pstate-epp · ep…│ │arc       2.0 GiB                                        │
│system    base 4500.0 MHz · AMD-V · up 3d 4h 5m           │ │top processes                                            │
│top processes                                             │ │     10  300.0 MiB  gnome-shell                          │
│     10       3.5%  gnome-shell                           │ │     12   80.0 MiB  foot                                 │
│     11       1.5%  gnome-helper                          │ │     11   50.0 MiB  gnome-helper                         │
│     12       0.5%  foot                                  │ │      1   10.0 MiB  systemd                              │
│      1       0.1%  systemd                               │ │                                                         │
│                                                          │ │                                                         │
│                                                          │ │                                                         │
╰──────────────────────────────────────────────────────────╯ ╰─────────────────────────────────────────────────────────╯
╭─ GPU 1: NVIDIA GeForce RTX 3090 ─────────────────────────╮ ╭─ GPU 2: Battlemage G21 [Arc Pro B60] ───────────────────╮
│util       22.0 %  █████████░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░│ │util        0.0 %  ░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░│
│spark                       ▃▃▃▃▃▃▃▃▃▃▃▃▃▃▃▃▃▃▃▃▃▃▃▃▃▃▃▃▃▃│ │spark                      ▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁│
│vram      2.0 GiB / 24.0 GiB  8.3 %                       │ │vram      30.0 MiB / 24.0 GiB  0.1 %                     │
│█████░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░│ │░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░│
│sensors   40.0 °C · 36.0/350.0 W · 210 MHz                │ │sensors   62.0 °C · 39.6/200.0 W · 1200 MHz · 988 rpm    │
│vram hist                   ▂▂▂▂▂▂▂▂▂▂▂▂▂▂▂▂▂▂▂▂▂▂▂▂▂▂▂▂▂▂│ │vram hist                  ▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁│
│enc/dec   0.0 / 0.0 %                                     │ │                                                         │
│top processes                                             │ │                                                         │
│      7      22.0%                                        │ │                                                         │
│                                                          │ │                                                         │
╰──────────────────────────────────────────────────────────╯ ╰─────────────────────────────────────────────────────────╯
```

The frame above is the `performance_overview_120x40` golden test fixture,
rendered from a synthetic snapshot; the live TUI is the same layout with your
own numbers.

## What it reports

- **CPU** — utilization split user/kernel, per-logical-CPU history, frequency
  (cpufreq, with `/proc/cpuinfo` and BogoMIPS fallbacks and the source named),
  governor/scaling driver/EPP, cache sizes per NUMA node, package power from
  RAPL with wrap handling, per-core temperatures where the driver exposes them
  (Intel `coretemp`) and a labelled package fallback otherwise, load average,
  uptime, process/thread/file-handle counts and virtualisation flags.
- **Memory** — full `/proc/meminfo` parsing with procps-compatible
  used/modified/standby composition, zram and zswap accounting, and the ZFS ARC
  adjustment for `used`/`available`.
- **Disks** — per-block-device busy %, throughput, response time, model,
  capacity and mount points; device kind from prefix and `queue/rotational`;
  ZFS pools collapse their member disks into one row (`zpool status -P`).
- **Network** — per-interface rx/tx rates with counter-reset detection, link
  speed, addresses and wired/wireless/virtual classification.
- **GPUs** — AMD (sysfs/hwmon), Intel i915 and xe (hwmon, `gt_cur_freq_mhz`,
  and the xe PMU device counter when `CAP_PERFMON` is available), and NVIDIA via
  NVML (opt-in build). Utilization, VRAM/GTT, clocks, temperature, power, fans,
  PCIe link and enc/dec engines, mixed vendors on one machine.
- **Processes and apps** — a `/proc` process table with per-process CPU, memory,
  disk and GPU attribution from DRM fdinfo, a tree/flat view, and an app view
  that groups processes using desktop entries, cgroup scopes and resolved
  `Exec=` command lines.
- **Services** — systemd over D-Bus with signal-driven updates, per-unit logs
  and start/stop/restart/enable/disable; an OpenRC fallback reads runlevel
  symlinks and `/run/openrc` state when systemd is absent.

Every non-obvious number in the UI is defined in [docs/SPEC.md](docs/SPEC.md),
and [docs/VERIFY_ON_HARDWARE.md](docs/VERIFY_ON_HARDWARE.md) records what was
checked against real hardware and what was not.

## Requirements

- **Linux.** mcmon reads `/proc`, `/sys`, DRM fdinfo, hwmon, `perf_event_open`
  and D-Bus directly; there is no macOS or Windows build.
- **Go 1.27 or newer** to build.
- Optional at runtime:
  - systemd (system and user bus) or OpenRC for the Services tab;
  - `libnvidia-ml.so.1` for NVIDIA GPUs (see the build note below);
  - `CAP_PERFMON` for Intel xe device utilisation without root;
  - `zpool` on `PATH` for ZFS pool rows.

## Build and install

```sh
git clone https://github.com/sk3y04/mcmon
cd mcmon
make build          # -> ./mcmon
make check          # gofmt -s, goimports, vet, golangci-lint, both builds, test -race, optional NVML start
```

Or install the command directly:

```sh
go install github.com/sk3y04/mcmon/cmd/mcmon@latest
```

**NVIDIA support.** The NVML collector is opt-in at the source level: the
default build uses a stub and runs anywhere. `make build` enables `-tags nvml`
automatically when `libnvidia-ml.so.1` is present, and the tagged binary links
the library explicitly (it needs it at run time). Force either way:

```sh
NVML=1 make build    # require libnvidia-ml at build and run time
NVML=0 make build    # stub, no NVIDIA data
CGO_ENABLED=0 go build ./cmd/mcmon   # pure-Go stub build
```

**Intel GPU utilisation.** The xe PMU counter needs `CAP_PERFMON` on the binary.
`make build` strips file capabilities, so grant them after each rebuild:

```sh
sudo setcap cap_perfmon+ep ./mcmon   # or: make cap  (uses doas by default, PRIV=sudo to override)
```

Without the capability mcmon still reports Intel GPUs, degrading to the
unprivileged fdinfo sum. When another user owns a DRM client (for example a
root-run model server), a persistent banner marks per-process attribution as
limited: that work cannot be read from `/proc`, so utilisation derived from it
under-reports.

## Usage

```sh
./mcmon                          # full TUI
./mcmon --only=cpu,memory        # start with selected domains only
./mcmon --interval=500ms         # sampling interval (default 1s)
./mcmon --version
```

Tabs are `1` Performance, `2` Apps, `3` Processes, `4` Services.

| Key | Action |
|---|---|
| `1`–`4`, `tab`, `shift+tab` | switch tab |
| `j`/`k`, `up`/`down` | move selection |
| `h`/`l`, `left`/`right` | previous/next device (Performance) |
| `g`/`G`, `pgup`/`pgdn` | first/last, page |
| `/` | filter by name (or PID on Processes); `esc` clears |
| `s` / `S` | cycle sort column / reverse |
| `o` | Performance ↔ Overview dashboard |
| `enter` | expand app, open service logs, open a card's Detail view |
| `t` / `m` | Processes: tree/flat, merged app stats |
| `v` or `space` | toggle the virtual/container summary row |
| `z` / `i` | toggle ZFS rows / hide idle devices |
| `x` / `X` | SIGTERM / SIGKILL the selected process or app (confirmation; PID reuse is guarded) |
| `u` `d` `r` `e` `D` | service start/stop/restart/enable/disable |
| `p` | pause / resume live updates |
| `?` | toggle the keybindings help overlay |
| `q`, `ctrl+c` | quit |

Flags:

| Flag | Default | Meaning |
|---|---|---|
| `--dump-json` | off | sample twice, print the second sample as JSON, exit |
| `--only` | all | comma-separated domains: `cpu,memory,disk,network,gpu,processes,apps,services` |
| `--interval` | `1s` | sampling interval |
| `--proc-root` | `/proc` | proc filesystem root (fixtures, containers) |
| `--sys-root` | `/sys` | sys filesystem root |
| `--cpu-scale` | `machine` | per-process CPU normalisation: `machine` or `core` |
| `--gpu-proc-every` | `1` | run the DRM fdinfo sweep every N ticks |
| `--gpu-rescan-idle` | `3` | rescan PIDs without DRM fds every N sweeps |
| `--version` | | print version and exit |

## JSON mode

`--dump-json` takes one sample to prime the deltas, sleeps `--interval`, and
prints the second sample. Absent data is `null`, not zero — the distinction is
part of the schema contract (`schema_version: 1`).

```sh
./mcmon --dump-json --only=cpu,memory --interval=500ms | jq .cpu.utilization_pct
```

```json
{
  "schema_version": 1,
  "at": "2026-12-03T17:41:50.228195359+01:00",
  "hostname": "testhost",
  "kernel": "6.18.65-gentoo-dist-bin",
  "cpu": {
    "name": "AMD Ryzen Threadripper PRO 5955WX 16-Cores",
    "sockets": 1,
    "logical_cpus": 32,
    "utilization_pct": 7.16,
    "kernel_pct": 4.32,
    "freq_mhz": 3146.0,
    "temp_c": 39.25,
    "processes": 924,
    "threads": 3393
  },
  "memory": {
    "total": 67218698240,
    "used": 14251327488,
    "available": 52967370752,
    "swap_total": 68719468544,
    "swap_used": 0
  }
}
```

(Abridged and rounded; the real document carries every field described in the
row structs under `internal/models`.)

## How it is built

| Path | Role |
|---|---|
| `cmd/mcmon` | flags, source wiring, JSON dump, TUI entry point |
| `internal/collectors/{cpu,memory,disk,network,gpu,process,service,zfs}` | one collector per domain, each reading a configurable root so tests run against fixtures |
| `internal/collectors/gpu/{amd,intel,nvidia,drmfd}` | vendor collectors, DRM fdinfo sweeper and per-process tracker |
| `internal/aggregator` | merges snapshots into one process/app table; desktop-entry, cgroup and `Exec=` matching |
| `internal/models` | the snapshot structs shared by collectors and UI, including the JSON contract |
| `internal/tui` | Bubble Tea model, views, layout and golden frames |
| `internal/fsutil` | small filesystem helpers shared by collectors |

Collectors run in their own goroutines behind a runner that contains panics and
publishes immutable snapshots; the UI is a pure function of the latest
snapshot, which is what makes the golden-frame tests possible.

## Testing

```sh
make check                                  # the full verification suite (alias: make gate)
go test -race ./...                         # tests only
UPDATE_GOLDEN=1 go test ./internal/tui      # regenerate golden frames
./scripts/cpu-budget.sh                     # measure mcmon's own CPU cost
```

The suite is fixture-driven: `/proc` and `/sys` trees under `internal/testdata`
and golden frames under `internal/tui/testdata/golden`. Tests that need real
hardware (systemd, a live `/proc`, a usable xe card) skip when it is absent, and
CI runs on a stock Ubuntu runner.

## Documentation

- [docs/SPEC.md](docs/SPEC.md) — the implementation specification, with the
  normative behaviour and the edge cases it pins.
- [docs/DECISIONS.md](docs/DECISIONS.md) — every deviation from that spec and
  the reason for it.
- [docs/VERIFY_ON_HARDWARE.md](docs/VERIFY_ON_HARDWARE.md) — what was checked
  on real hardware, with the commands and observed values.
- [NOTICE](NOTICE) and [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md) —
  provenance and dependency licences.

## Status and limitations

Pre-1.0 (`0.1.0`). The TUI is developed against an AMD Threadripper host with
two Intel Arc Pro B60s and an RTX 3090; AMD GPUs, other Intel generations and
the OpenRC backend are covered by unit tests and fixtures rather than live
hardware. Kernel interfaces change: a metric that a kernel stops exposing
degrades to `null` with a warning rather than an estimate.

## License

GPL-3.0-or-later. See [LICENSE](LICENSE). mcmon is a new implementation of the
telemetry model described in [docs/SPEC.md](docs/SPEC.md); [NOTICE](NOTICE)
records the upstream projects it was specified from and their licences.
