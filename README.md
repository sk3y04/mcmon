<div align="center">

# mcmon

**A fast, single-binary Linux system monitor for the terminal — with real multi-vendor GPU attribution, desktop app grouping, ZFS, systemd/OpenRC services, and a stable JSON CLI.**

[![Release](https://img.shields.io/github/v/release/sk3y04/mcmon?display_name=tag&sort=semver)](https://github.com/sk3y04/mcmon/releases/latest)
[![CI](https://github.com/sk3y04/mcmon/actions/workflows/ci.yml/badge.svg)](https://github.com/sk3y04/mcmon/actions/workflows/ci.yml)
[![Go 1.27+](https://img.shields.io/badge/go-1.27%2B-00ADD8.svg)](go.mod)
[![Platform: Linux](https://img.shields.io/badge/platform-Linux-FCC624.svg?logo=linux&logoColor=black)](#requirements)
[![License: GPL-3.0-or-later](https://img.shields.io/badge/license-GPL--3.0--or--later-blue.svg)](LICENSE)

[Screenshots](#screenshots) · [Install](#install) · [Usage](#usage) · [JSON Mode](#json-mode) · [Documentation](#documentation)

![mcmon Performance Overview](docs/screenshots/overview.png)

*Live `mcmon` Overview dashboard on a Linux workstation (AMD Threadripper PRO 5955WX, 62 GiB RAM, NVIDIA RTX 3090 + 2× Intel Arc Pro B60).*

</div>

---

## Highlights

- **All-in-one Linux TUI** — four focused views (`Performance`, `Apps`, `Processes`, `Services`) built with Bubble Tea v2, plus a customizable Overview card dashboard (`o`) with a live-preview Customize overlay (`c`), one-key layout presets (`v`), in-place grid editing (`e`), live refresh-rate switching, pause mode (`p`), live filtering (`/`), and a `?` keybindings overlay.
- **Mixed-vendor GPU telemetry** — monitors AMD (`amdgpu` sysfs/hwmon), Intel (`i915` and `xe` with hwmon + PMU), and NVIDIA (opt-in NVML) side-by-side, with per-process GPU compute, video, and VRAM attribution via DRM `fdinfo`.
- **Desktop Apps tab** — groups processes into real running applications using XDG `.desktop` entries (`~/.local/share`, system, Flatpak, Snap), systemd `app.slice` scopes, wrapper script targets, AppImages, and versioned/Electron/Java interpreters.
- **Storage & ZFS** — per-block-device busy %, I/O rates, latency, and mount points, automatically collapsing ZFS pool members (`zpool status -P`) into expandable pool rows.
- **Services & live logs** — signal-driven systemd unit monitoring over D-Bus with inline `journalctl` log drawers and unit actions (`start`/`stop`/`restart`/`enable`/`disable`), plus an OpenRC fallback.
- **Scriptable JSON mode** — `--dump-json` emits a versioned schema (`schema_version: 1`) that strictly separates absent metrics (`null`) from measured zeroes (`0`).
- **Accessible & lightweight** — honours `NO_COLOR`, `TERM=dumb`, and `MCMON_COLOR=theme`; runs unprivileged without a background daemon.

## Screenshots

| Performance Detail & ZFS | Desktop Apps (Expanded) |
| :---: | :---: |
| ![Performance Detail](docs/screenshots/performance.png) | ![Apps Tab](docs/screenshots/apps.png) |
| **Process Tree** | **Systemd Services & Logs** |
| ![Processes Tab](docs/screenshots/processes.png) | ![Services Tab](docs/screenshots/services.png) |

## Install

### Quick install (Linux `amd64` / `arm64`)

Downloads the latest static release tarball from GitHub Releases, verifies its SHA-256 checksum against `SHA256SUMS`, and installs `mcmon` (plus the man page when writable):

```sh
curl -fsSL https://raw.githubusercontent.com/sk3y04/mcmon/main/scripts/install.sh | sh
```

Install a specific version or custom directory:

```sh
curl -fsSL https://raw.githubusercontent.com/sk3y04/mcmon/main/scripts/install.sh | sh -s -- --version v1.2.0 --dir "$HOME/.local/bin"
```

### Prebuilt archives

Download `mcmon-<version>-linux-amd64.tar.gz` or `mcmon-<version>-linux-arm64.tar.gz` (plus `SHA256SUMS`) from the [GitHub Releases](https://github.com/sk3y04/mcmon/releases/latest) page:

```sh
tar -xzf mcmon-v1.2.0-linux-amd64.tar.gz
sudo install -Dm755 mcmon-v1.2.0-linux-amd64/mcmon /usr/local/bin/mcmon
sudo install -Dm644 mcmon-v1.2.0-linux-amd64/mcmon.1 /usr/local/share/man/man1/mcmon.1
```

### With Go

```sh
go install github.com/sk3y04/mcmon/cmd/mcmon@v1.2.0
```

### Build from source

Requires **Go 1.27+**.

```sh
git clone https://github.com/sk3y04/mcmon.git
cd mcmon
make build            # -> ./mcmon (auto-enables NVML if libnvidia-ml.so.1 is present)
sudo make install     # installs /usr/local/bin/mcmon and man page (`man mcmon`)
```

To uninstall: `sudo make uninstall`.

### Optional GPU setup

- **NVIDIA GPUs (NVML):** Prebuilt release archives and `go install` use pure Go (`CGO_ENABLED=0`) with an NVML stub so they run on any Linux host without driver coupling. To enable NVIDIA telemetry, build locally on a machine with `libnvidia-ml.so.1`:

  ```sh
  NVML=1 make build    # enable NVML (auto-detected by plain `make build`)
  NVML=0 make build    # force pure-Go stub without NVIDIA data
  ```

- **Intel `xe` GPUs (`CAP_PERFMON`):** Device-wide PMU utilisation counters need `CAP_PERFMON` on the binary (`make build` strips file capabilities, so re-grant after rebuilding):

  ```sh
  sudo setcap cap_perfmon+ep "$(command -v mcmon)"
  # or for a local checkout:
  make cap             # auto-detects doas or sudo (override with PRIV=sudo)
  ```

  Without `CAP_PERFMON`, `mcmon` still reports Intel GPUs using unprivileged DRM `fdinfo` sums (recording `attribution_limited: true` in `--dump-json` if unreadable clients owned by other users exist).

## Requirements

- **Linux** — reads `/proc`, `/sys`, DRM `fdinfo`, hwmon, `perf_event_open`, and D-Bus directly (no macOS or Windows build).
- **Optional at runtime:**
  - systemd (system/session D-Bus) or OpenRC for the **Services** tab;
  - `libnvidia-ml.so.1` (with `-tags nvml` local build) for NVIDIA GPUs;
  - `CAP_PERFMON` for unprivileged Intel `xe` PMU device counters;
  - `zpool` on `PATH` for ZFS pool rows.

## Usage

```sh
mcmon                          # interactive TUI
mcmon --only=cpu,memory,gpu    # monitor selected domains only
mcmon --interval=500ms         # faster refresh (default 1s)
mcmon --dump-json | jq .       # one JSON telemetry snapshot
mcmon --version
man mcmon                      # installed man page
```

### Keybindings

| Key | Action |
|---|---|
| `1`–`4`, `tab`, `shift+tab` | Switch tab (`Performance`, `Apps`, `Processes`, `Services`) |
| `j` / `k`, `up` / `down` | Move selection or card row |
| `h` / `l`, `left` / `right` | Previous/next device (Performance) or card column (Overview) |
| `g` / `G`, `pgup` / `pgdn` | Jump to first/last row, or page |
| `o` | Toggle Performance Detail ↔ Overview dashboard |
| `c` | Overview: open live-preview Customize overlay (`Cards`, `Metrics`, `Layout`, `r` reset) |
| `v` | Overview: cycle layout presets (`Full`, `Clean`, `Compact`, `Vertical`); Detail: toggle virtual/container NICs (`space` too) |
| `e` | Overview: toggle in-place edit mode (`H/J/K/L` swap cards, `x` hide, `p` top procs, `[`/`]` columns, `r` reset) |
| `enter` | Expand/collapse app, toggle service logs, or open card Detail |
| `/` | Filter by name (or PID on Processes); `esc` clears, `ctrl+u` / `ctrl+w` edits |
| `s` / `S` | Cycle sort column / reverse sort direction |
| `t` / `m` | Overview: hide/show top processes (`t`); Processes: toggle tree/flat view, own/merged subtree stats |
| `z` / `i` | Toggle ZFS member disks / hide idle devices |
| `x` / `X` | Send `SIGTERM` / `SIGKILL` to selected process or app (confirmation + PID-reuse guard) |
| `u` `d` `r` `e` `D` | Services: start, stop, restart, enable, disable unit (confirmation) |
| `p` | Pause / resume live updates |
| `?` | Toggle keybindings help overlay |
| `q`, `ctrl+c` | Quit |

### CLI flags

| Flag | Default | Description |
|---|---|---|
| `--dump-json` | `false` | Sample twice (`--interval` apart), print the second sample as JSON, exit |
| `--only` | all | Comma-separated domains: `cpu,memory,disk,network,gpu,processes,apps,services` |
| `--interval` | `1s` | Sampling interval |
| `--proc-root` | `/proc` | Proc filesystem root (fixtures, containers) |
| `--sys-root` | `/sys` | Sysfs filesystem root |
| `--cpu-scale` | `machine` | Per-process CPU normalisation: `machine` or `core` |
| `--gpu-proc-every` | `1` | Run the DRM `fdinfo` process sweep every `N` ticks |
| `--gpu-rescan-idle` | `3` | Rescan PIDs without DRM fds every `N` sweeps |
| `--version` | | Print version and exit |

### Environment variables

| Variable | Effect |
|---|---|
| `MCMON_COLOR=theme` | Use terminal ANSI 0–15 colours (`theme`, `ansi`, or `16`) instead of the default muted xterm-256 accents |
| `NO_COLOR=1` | Disable all ANSI colour and styling escape sequences (also enabled when `TERM=dumb`) |

## JSON mode

`--dump-json` takes a priming sample, waits `--interval`, and writes the second sample as indented JSON (`schema_version: 1`). Absent or unavailable metrics are serialized as `null`, never `0`:

```sh
mcmon --dump-json --only=cpu,memory --interval=500ms | jq '{cpu: .cpu.utilization_pct, mem_used: .memory.used}'
```

```json
{
  "schema_version": 1,
  "at": "2026-12-24T17:35:10.228195359+01:00",
  "hostname": "libera",
  "kernel": "6.18.65-gentoo-dist-bin",
  "cpu": {
    "name": "AMD Ryzen Threadripper PRO 5955WX 16-Cores",
    "sockets": 1,
    "logical_cpus": 32,
    "utilization_pct": 7.16,
    "kernel_pct": 4.32,
    "freq_mhz": 3146.0,
    "temp_c": 61.2,
    "processes": 1024,
    "threads": 4382
  },
  "memory": {
    "total": 67218698240,
    "used": 20079001600,
    "available": 47139696640,
    "swap_total": 68719468544,
    "swap_used": 16384
  }
}
```

*(Abridged; the full document mirrors the structs in [`internal/models`](internal/models).)*

## What it reports

- **CPU** — total/user/kernel utilization, per-logical-CPU history, frequency (`cpufreq`, `/proc/cpuinfo`, and BogoMIPS fallbacks with the active source named), governor/driver/EPP, per-NUMA cache sizes, RAPL package power with wrap handling, per-core temperatures (`coretemp`) or labelled package fallback, load average, uptime, process/thread/file-handle counts, and virtualisation flags.
- **Memory** — `/proc/meminfo` with procps-compatible used/modified/standby breakdown, zram and zswap accounting, and ZFS ARC adjustment for `used`/`available`.
- **Disks** — per-block-device busy %, read/write throughput, response time, model, capacity, mount points, rotational/NVMe/SATA classification, and collapsible ZFS pools (`zpool status -P`).
- **Network** — per-interface RX/TX rates with counter-reset detection, link speed, IP addresses, wired/wireless/virtual classification, and collapsible container/virtual interface grouping.
- **GPUs** — AMD (`amdgpu`), Intel (`i915` / `xe` + PMU), and NVIDIA (NVML) utilization, VRAM/GTT, core/memory clocks, temperature, power, fans, PCIe link, encode/decode engines, and per-process DRM `fdinfo` usage.
- **Processes & Apps** — `/proc` process table with per-process CPU, memory, disk I/O, and GPU attribution, tree/flat toggle, own/merged subtree stats, and desktop app grouping.
- **Services** — systemd over D-Bus with signal-driven updates, per-unit journal logs, and lifecycle actions, plus OpenRC fallback.

## Architecture & Testing

| Path | Responsibility |
|---|---|
| `cmd/mcmon` | CLI flags, collector wiring, JSON dump mode, TUI entrypoint |
| `internal/collectors/{cpu,memory,disk,network,gpu,process,service,zfs}` | Pure domain collectors behind configurable `--proc-root` / `--sys-root` roots |
| `internal/collectors/gpu/{amd,intel,nvidia,drmfd}` | Vendor GPU backends, DRM `fdinfo` sweeper, and per-process tracker |
| `internal/aggregator` | Snapshot merging, process/app rollup, desktop/cgroup/`Exec=` app matcher |
| `internal/models` | Shared snapshot structs and `schema_version: 1` JSON contract |
| `internal/tui` | Bubble Tea v2 model, views, layout, palette, and golden-frame tests |
| `internal/fsutil` | Small filesystem helpers shared across collectors |

```sh
make check                                  # gofmt -s, goimports, vet, golangci-lint, cgo & static builds, test -race, NVML start
go test -race ./...                         # unit & race tests
UPDATE_GOLDEN=1 go test ./internal/tui      # regenerate TUI golden frames
./scripts/cpu-budget.sh                     # measure mcmon's own CPU overhead
```

The test suite is fixture-driven (`internal/testdata` and `internal/tui/testdata/golden`). Live-hardware tests skip cleanly when absent, so CI runs on a standard Ubuntu runner.

## Documentation

- [CHANGELOG.md](CHANGELOG.md) — release history and upgrade notes.
- [docs/SPEC.md](docs/SPEC.md) — implementation specification, metric definitions, and edge-case contracts.
- [docs/DECISIONS.md](docs/DECISIONS.md) — documented deviations and extensions beyond the spec.
- [docs/VERIFY_ON_HARDWARE.md](docs/VERIFY_ON_HARDWARE.md) — live hardware verification log and open hardware cross-checks.
- [CONTRIBUTING.md](CONTRIBUTING.md) & [AGENTS.md](AGENTS.md) — contributor workflow, style rules, and verification gate.
- [SECURITY.md](SECURITY.md) — vulnerability disclosure policy and privilege boundaries.
- [NOTICE](NOTICE) & [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md) — provenance and dependency licences.

## Hardware coverage

`v1.2.0` is developed and verified on a Linux workstation with an AMD Threadripper PRO 5955WX, ZFS, two Intel Arc Pro B60s (`xe`), and an NVIDIA RTX 3090 (NVML). Overview layout customizations and active Overview mode are saved automatically to `$XDG_CONFIG_HOME/mcmon/overview.json` (fallback `~/.config/mcmon/overview.json`) and can be reset anytime with `r` in Customize or Edit mode. AMD GPUs, earlier Intel `i915` generations, and OpenRC are covered by unit tests and fixtures rather than live hardware. When a kernel interface is unavailable or changes, `mcmon` degrades the affected field to `null` with a warning rather than guessing.

## License

GPL-3.0-or-later. See [LICENSE](LICENSE). `mcmon` is an independent Go implementation of the telemetry model documented in [docs/SPEC.md](docs/SPEC.md); [NOTICE](NOTICE) records upstream provenance and licences.
