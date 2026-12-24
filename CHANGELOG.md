# Changelog

All notable changes to `mcmon` are documented in this file.

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and
this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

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

[1.0.0]: https://github.com/sk3y04/mcmon/compare/v0.1.0...v1.0.0
[0.1.0]: https://github.com/sk3y04/mcmon/releases/tag/v0.1.0
