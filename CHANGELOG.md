# Changelog

All notable changes to `mcmon` are documented in this file.

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and
this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [1.2.0] - 2026-12-25

### Added

- **Runtime Overview customization (`c` Customize overlay)**:
  - Added a live-preview bordered modal overlay on Performance Overview organized into `Cards`, `Metrics`, and `Layout` sections (`Tab`/`Shift+Tab` or `h`/`l` between sections, `j`/`k`/arrows between items, `space`/`enter` to toggle or cycle, `r` to reset, `esc`/`c`/`q` to close).
  - Explicit per-card visibility and reordering (`K`/`J` or `Shift+Up`/`Shift+Down`) keyed by stable card IDs (`cpu`, `mem`, `gpu:<pci>`) with normalized GPU names shown next to each GPU index.
  - Dynamic grid column overrides (`Auto`, `1`, `2`, `3`) with clean reflow across any visible card count and a centered fallback message (`No overview cards visible — press c to customize`) when all cards are hidden.
  - Live telemetry polling cadence switching (`500ms`, `1s`, `2s`, `5s`) backed by `collectors.Cadence` / `RunWithCadence`, resetting collector tickers immediately without restarting `mcmon`.
  - Granular section toggles: sparklines (`spark`, `vram hist`), `top processes` row count (`0`/`3`/`5`/`8`, skipping process scanning and Overview ranking when `0`), static CPU metadata (`caches`, `tuning`, `system`), CPU `per-core` modes (`Full`, `Compact`, `Off`), CPU `kernel %`, Memory page states (`modified`, `standby`, `dirty`), Memory `swap`/`zram`, GPU `sensors`, and GPU extra rows (`enc/dec`, `mem clock`, `gtt`).
- **Built-in Overview presets (`v`) & In-Place Edit Mode (`e`)**:
  - Added 4 presets (`Full`, `Clean`, `Compact`, `Vertical`) selectable via `v` on Overview or `Layout -> Layout preset` in the `c` overlay, preserving explicitly hidden cards, custom card order, and refresh interval while tracking `Custom` state in the Overview header when manually modified.
  - Added in-place Overview edit mode (`e`) with a distinct accent border, `[EDIT]` header/title cues, dedicated footer hints, grid-aware `H/J/K/L` card swaps, `x` hide, `p` top-process cycling, `[`/`]` column cycling, `c` overlay jump, `r` reset, and automatic exit on tab switches (`1`–`4`/`tab`/`shift+tab`).
- **Persistent Overview config (`~/.config/mcmon/overview.json`)**:
  - Persisted Overview layout customizations and active Overview mode across `mcmon` restarts and reboots in `$XDG_CONFIG_HOME/mcmon/overview.json` (fallback `~/.config/mcmon/overview.json`) using non-blocking atomic sequence-ordered writes; explicit `--interval` flags override the saved interval for that run, `r` resets saved state to defaults, and `--dump-json` never reads or writes it.

### Changed

- **Performance Detail polish**:
  - Left-aligned Detail inspector sparklines (`palette.sparkLeft`) so graphs start flush beside their labels on wide monitors instead of leaving a large blank gap while history warms up.
  - Formatted `Devices` GPU rows progressively (`GPU N  <name>`, appending driver and PCI address only when each fits) to eliminate chopped `RTX 309…`, `xe …`, and partial PCI suffixes while keeping `/` filter search on driver and PCI intact.
  - Suppressed routine unprivileged Linux permission notices (`cpu: RAPL energy_uj unreadable`, `process: disk io unreadable (EACCES)`, `drmfd` EACCES, and optional Intel `CAP_PERFMON` notices) from hijacking the interactive TUI footer while keeping every warning intact in `--dump-json`.

### Fixed

- Fixed 12-character colored transfer rates (such as `1000.5 KiB/s` on ZFS pools) truncating into `1…` in the `Devices` list by widening the value column from `11` to `12` cells, padding values before applying styles, and making `PadLeft`/`PadRight` ANSI-aware via `ansi.Truncate`.

## [1.1.0] - 2026-12-25

### Added

- **Deterministic primary-GPU ranking**:
  - Ordered detected GPUs so the primary display-driving GPU is placed at `GPU 0` using connected DRM outputs (`/sys/class/drm/card*-*/status == "connected"`), discrete-over-integrated preference, `boot_vga == 1`, and stable PCI BDF / DRM card tie-breaking.
  - Matched NVIDIA NVML devices to DRM card nodes by PCI BDF so modesetting NVIDIA GPUs participate in display-output ranking.
- **Clean GPU display names**:
  - Added `NormalizeGPUName` to render concise GPU titles in Overview card headers, the Performance device list, and Inspector titles (stripping verbose `pci.ids` architecture codenames like `Navi 24 [...]` and server prefixes like `Xeon E3-1200 v3/...`) while preserving the raw device name in `--dump-json` and in the GPU detail inspector's `device` row.
- **Overview top-processes toggle (`t`)**:
  - Added `t` on Performance Overview to hide/show per-card `top processes` sections, allowing background `/proc` scanning and unnecessary per-process GPU work to pause while hidden.
- **Collector & TUI benchmarks**:
  - Added reproducible Go benchmarks (`-benchmem`) covering CPU, memory, disk, process, GPU (`amd`, `intel`, `drmfd`, `Registry`), and Bubble Tea `View()` rendering paths.

### Changed

- **0-based GPU indexing**:
  - Switched all UI GPU labels and Overview card headers from 1-based (`GPU 1`, `GPU 2`) to 0-based (`GPU 0`, `GPU 1`) to align with Linux DRM (`/dev/dri/card0`) and standard GPU monitors, while preserving device selection and Overview focus by PCI address across updates.
- **Baseline CPU & memory efficiency**:
  - Cached hardware-immutable metadata, sensor/hwmon paths, PCIe ancestor bridge paths (`PCIeResolve`/`PCIeCurrentLink`), RAPL domains, absent optional subsystems (`zram`, ZFS `arcstats`, failed Intel memory ioctls), `mountinfo` (5 s), and multi-GPU ranking metadata instead of re-globbing and re-walking sysfs at 1 Hz.
  - Replaced small-file `os.ReadFile` calls in `fsutil` with stack-buffered `unix.Open`/`Read`/`Close` and byte-level parsers across CPU, memory, disk, process, and `drmfd` collectors.
  - Optimized `/proc` process scanning with per-worker scratch buffers, in-place static cache updates, byte-level `maps` parsing with path interning, per-`(pid, startTicks)` EACCES caching on `io`/`maps`, and gated `appmatch.Matcher` to run only when the Apps tab is visible.
  - Skipped DRM `fdinfo` sweeps completely when no DRM backend is active (NVIDIA-only/headless hosts) or when per-process GPU attribution is unneeded and every active DRM GPU exposes a device-level utilization counter; skipped `/proc` readdir on non-full `fdinfo` sweeps.
  - Fixed Bubble Tea value-receiver cache eviction via a pointer-backed `renderCache`, added full-frame `View()` caching for paused and off-tab updates, and replaced Overview's multi-build binary search with exact height calculation and a single card render pass.

## [1.0.0] - 2026-12-24

First stable release of `mcmon`.

### Added

- **Linux installation & packaging**:
  - One-line release installer (`scripts/install.sh`) with mandatory SHA-256 verification against `SHA256SUMS`.
  - `make install` / `make uninstall` targets supporting `PREFIX` and `DESTDIR`, plus auto-detected `doas`/`sudo` in `make cap`.
  - Unix man page (`docs/mcmon.1`), installed alongside the binary and bundled in release archives.
  - Versioned release archives (`mcmon-<version>-linux-{amd64,arm64}.tar.gz`) in GitHub Releases alongside standalone static binaries and `SHA256SUMS`.
  - `SECURITY.md`, `CHANGELOG.md`, `AGENTS.md`, and `.golangci.yml` (strict v2 lint gate via `make check`).
- **TUI features & polish**:
  - Pause/resume mode (`p`) with a `PAUSED` header badge.
  - Centered bordered keybindings help overlay (`?`).
  - Table context bars with item/filter counts, view-mode badges (`tree`/`flat`, `own`/`merged`, `running`/`failed`), scroll range, and `▲`/`▼` sort indicators across all sortable columns.
  - `[N Name]` active tab markers (legible in both color and `NO_COLOR`), `▸`/`▾` app expansion markers, status message TTL, and an Overview scroll indicator.
  - Automatic version resolution from Go module build info (`go install ...@v1.0.0`) and structured `--help` output documenting environment variables.

### Changed

- **Apps tab discovery & matching**:
  - Fixed `$XDG_DATA_HOME` (`~/.local/share/applications`) being dropped whenever `$XDG_DATA_DIRS` was set; added Flatpak and Snap export directories and recursive `applications/` scanning per the XDG Desktop Entry spec.
  - Keyed process static metadata cache on `(startTicks, comm)` so `execve()` refreshes wrapper executables instead of freezing on `/bin/bash`.
  - Added fallback matching for `#!` wrapper scripts, `StartupWMClass`, `TryExec`, AppImage `-AM` aliases, `(deleted)` binaries, bundled parent directories, versioned/modern interpreters (`python3.*`, `electron*`, `java -jar`, `app.asar`, `bwrap`/`FLATPAK_ID`), and nested systemd `app.slice` scopes.
- **Filter & signal ergonomics**:
  - Fixed `/` filter input to accept spaces (`"space"`), Unicode input, `ctrl+u`, `ctrl+w`, and rune-safe backspace.
  - Enabled `enter` collapse and `x`/`X` PID-targeted signaling on expanded Apps child rows with `StartTicks` reuse guards; repeated `enter` toggles the Services log drawer.
- **Layout stability**:
  - Unified `bodyHeight()` calculation so bottom pane/card borders stay flush and unclipped across terminal sizes.
  - Omitted empty `()` when CPU `FreqSource` is unset, aligned Overview GPU `sensors` rows, and stripped `" (deleted)"` suffixes in process display names.

### Fixed

- **GPU staleness & attribution**:
  - Separated `GPUVisible` from process-table visibility so Intel GPUs without `CAP_PERFMON` update every tick on the Performance tab.
  - Reported `0%` instead of carrying stale utilization when `drm-total-cycles` freezes (`ΔT == 0`), and rebased after counter regressions (GPU reset/wrap) instead of sticking.
  - Preserved Intel `xe` PMU/energy file descriptors across 30 s re-discovery, closed disappeared device fds, and reopened perf readers after read errors.
  - Gated `GPUSnapshot.AttributionLimited` (`attribution_limited` in `--dump-json`) on the device counter when available, and kept the TUI free of a persistent top attribution banner.
- Resolved all static analysis findings across the codebase with zero `//nolint` directives.

## [0.1.0] - 2026-12-03

Initial public pre-release.

### Added

- Bubble Tea v2 terminal UI with Performance (Detail + Overview), Apps, Processes, and Services tabs.
- Collectors for CPU, Memory (including zram/zswap and ZFS ARC), Disks (including ZFS pools via `zpool`), Network, GPUs (AMD sysfs/hwmon, Intel i915/xe + PMU, opt-in NVIDIA NVML), `/proc` processes with DRM fdinfo GPU attribution, desktop/cgroup app matching, and systemd/OpenRC services.
- Stable `--dump-json` output (`schema_version: 1`) preserving the absent (`null`) vs zero (`0`) contract.
- Fixture-driven test suite, golden-frame TUI tests, and CI/release workflows.

[1.2.0]: https://github.com/sk3y04/mcmon/compare/v1.1.0...v1.2.0
[1.1.0]: https://github.com/sk3y04/mcmon/compare/v1.0.0...v1.1.0
[1.0.0]: https://github.com/sk3y04/mcmon/compare/v0.1.0...v1.0.0
[0.1.0]: https://github.com/sk3y04/mcmon/releases/tag/v0.1.0
