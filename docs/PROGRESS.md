# Progress log

Appended at the end of every phase: what was built, gate output summary,
deviations from the spec and why.

## Phase 1 — scaffold + `/proc` CPU, memory, disk, network

**Built**

- `internal/collectors/cpu`: `/proc/stat` deltas (used = user+nice+steal,
  kernel = system+irq+softirq, idle = idle+iowait), per-thread history keyed by
  CPU index, cpufreq with cpuinfo/BogoMIPS fallbacks, governor/driver/EPP, base
  frequency, cache totals per NUMA node (fallback `cpu*/cache`), hwmon
  k10temp/coretemp/zenpower temperature, RAPL package power with wrap handling
  and a one-shot warning when `energy_uj` is root-only, process/thread/file-nr
  counts, `/proc/uptime`, `/proc/loadavg`, vendor virtualisation flags.
- `internal/collectors/memory`: full `/proc/meminfo` parsing (kB→bytes,
  `HugePages_*` untouched), procps `used`/`modified`/`standby` composition,
  `MemAvailable > MemTotal` guard, zram `mm_stat` sums, zswap aliases and the
  ZFS ARC adjustment (`size − c_min` added to free and available).
- `internal/collectors/disk`: `/sys/block` enumeration with the 2..4-character
  ignore prefixes, `stat` field mapping, busy %/response time/read+write B/s,
  totals, vendor+model, kind (prefix + rotational), capacity, mount points from
  `/proc/self/mountinfo`.
- `internal/collectors/network`: `class/net` enumeration, loopback skip,
  rx/tx rates with reset detection, `speed` in Mbit/s → B/s (with `-1` ⇒ null),
  prefix-based kind classification, live addresses only against the real
  `/sys`.
- `cmd/mcmon`: flags `--dump-json --only --interval --proc-root --sys-root
  --cpu-scale --gpu-proc-every --gpu-rescan-idle --version`; two-sample JSON
  dump; placeholder TUI.
- Fixtures under `internal/testdata/{proc,sys}` plus table tests for every
  number in SPEC 4 Phase 1 and the listed edge cases (counter wrap, `total==0`,
  hot-plugged CPU, missing `MemAvailable`, EACCES/absent `energy_uj`,
  `speed=-1`, filtered block devices, missing trees).

**Gate**

```
gofmt: clean
vet: clean
build: ok
build CGO_ENABLED=0: ok
test -race: ok
```

**Verification (live host, AMD Threadripper PRO 5955WX, 32 logical CPUs)**

```
jq -e '(.cpu.per_thread_pct|length) == .cpu.logical_cpus'   -> true
jq -e '(.memory.total - .memory.used) == .memory.available' -> true
{.cpu.utilization_pct: 6.44, threads: 32, mem_used: 20414060608,
 total: 67217891328, avail: 46803830720, freq: 4540.492 MHz (cpufreq),
 temp: 56.375 C, power: null, l3: 67108864, procs: 971, threads_n: 4292}
nproc --all -> 32 (matches logical_cpus and len(per_thread_pct))
disks: nvme0n1, nvme1n1, saa..sdk listed; loop/ram/zram/dm/fd/md absent
```

**Deviations / notes**

- SPEC's acceptance jq expression `.cpu.per_thread_pct | length == .cpu.logical_cpus`
  cannot work as written (inside the pipe `.` is the array). Used
  `(.cpu.per_thread_pct|length) == .cpu.logical_cpus`, which is what the
  criterion intends.
- `/sys/block/*` entries are symlinks; `DirEntry.IsDir()` is false for them, so
  the collector `stat`s each entry. Without this the disk list was empty on the
  live host (caught by the verification run, not by the fixture tests).
- `memory.used` is lower than `free -b` used on this host because it runs ZFS:
  ARC (`size − c_min` ≈ 21.8 GiB) is added to free and available exactly as
  SPEC 1.2 requires, so `total − used == available` holds. This is the specified
  composition, not a parity bug; the ±1 % tolerance applies to non-ARC
  components.
- RAPL `energy_uj` is mode 0400 here, so `power_w` is `null` and one warning is
  emitted: the documented graceful degradation.
- Small-file granularity differs from the spec's suggested file list (e.g.
  meminfo/zram/arc live in `memory.go`); package boundaries and behaviour
  follow the spec.

## Baseline

- Repo initialised, `docs/SPEC.md` copied from the delivered specification.
- `scaffold/` unpacked from the reference archive and compared file-by-file with
  the checked-in tree: no differences (`cmp` clean for all 38 files).
- Baseline gate on the untouched scaffold: `go vet ./...` clean,
  `go build ./...` ok (cgo warnings about deprecated NVML symbols only),
  `go test ./...` ok for all packages that have tests.
## Phase 2 — unified GPU interface, AMD + Intel collectors, shared fdinfo engine

**Built**

- `internal/collectors/gpu/sysfsutil`: `EnumerateDRM` (regex `^card[0-9]+$`,
  uevent `PCI_SLOT_NAME`, vendor/device, driver, render node, `enable`),
  `FindHwmon` by `name`, `ReadString/ReadInt/ReadUint/ReadFloatScaled`,
  `PCIGen`/`GenFromSpeed`, `PCIeLink` (min over `pcieport` ancestors, skips an
  on-card 1x-gen1 switch, discards contradictory maxima), `HwmonTemp`
  (edge → junction → unlabelled, never `mem`), `LookupName` from
  `pci.ids` with an `<Vendor> GPU <id>` fallback.
- `drmfd/sweep.go`: sharded `/proc/<pid>/fd` walk (min(4, GOMAXPROCS) workers,
  `Readlink` before `stat`, DRM char major 226, 8 KiB buffer, EACCES verdict
  cached per PID until it exits, idle-PID rescan every `--gpu-rescan-idle`
  sweeps, one aggregated warning per sweep). `gpu.NewSweeper` adapts it.
- `amd/amd.go`: amdgpu via sysfs/hwmon — busy %, VRAM/GTT, `pp_dpm_*` clocks
  and maxima, edge/junction temperature, `power1_average`/`power1_input`,
  `power1_cap`/`power1_cap_default`, PWM or fan-RPM percentage, `pcie_bw`,
  integrated heuristic, `drmfd.MapAMD`.
- `intel/{intel,xe,i915,hwmon}.go`: xe and i915 discovery (vendor 0x8086,
  driver in {xe, i915}, `enable==1`), xe `tile0/gt0/freq0`, i915
  `gt_cur_freq_mhz`/`gt_max_freq_mhz`/`mem_RP0_freq_mhz`, hwmon temperature
  (xe `temp2` package, i915 `temp1`), fan RPM, power-limit fallback order,
  64-bit energy counter with wrap/regression rebasing, memory through
  `QueryXe`/`QueryI915` with the `vram_used_from_fdinfo` degradation,
  `drmfd.MapXe`/`MapI915`.
- `gpu/collector.go`: `gpu.Feed` adapts `Registry` to
  `collectors.Collector[[]models.GPUSnapshot]`; `Registry.Bindings()`,
  `Registry.TakeWarnings()`, and `AbsentReason()` so a driver present with a
  stub build produces one actionable warning.
- `cmd/mcmon`: registry wired with the shared sweeper + amd + intel + nvidia;
  `gpu` and `bindings` added to `--dump-json`.

**Gate**

```
gofmt: clean / vet: clean / build: ok / CGO_ENABLED=0 build: ok / test -race: ok
go build -tags nonvml ./... -> ok ; go build -tags nvml ./... -> ok
```

**Live verification (this host: 2 × Arc Pro B60 xe + RTX 3090)**

```
--only=gpu            -> 2 devices, driver "xe", distinct PCI ids 43:00.0 / 63:00.0
clock 1200/2400 MHz, temp 60-62 C, power ~39.6 W (energy counter), max 200 W,
fan 883-988 RPM, vram_total 25669140480, vram_used 29863936 (ioctl, unprivileged),
pcie 4 x 8 lanes, max 4 x 8 (on-card 1x-gen1 switch correctly skipped)
ffmpeg h264_vaapi on renderD130: encoder_pct 31.4 on that device only,
  its procs contain the ffmpeg PID (encode 31.4, 64 MB); the other card stays 0
-tags nvml + LD_PRELOAD: 3 devices (nvidia 0000:01:00.0 + 2 xe)
```

**Deviations / notes**

- NVML is opt-in (`-tags nvml`); see DECISIONS P2-1 for the toolchain reason and
  the exact failure it avoids.
- `--gpu-proc-every` is parsed but the sweep runs every tick (measured 10–20 ms
  on ~900 PIDs); `--gpu-rescan-idle` is implemented.
- AMD `encode_decode_shared` stays false pending Q7.

## Phase 3 — NVIDIA collector (NVML) behind a testable API

**Built**

- `nvidia/nvmlapi.go`: plain-Go `nvmlAPI`/`device` interfaces (`ret`, `deviceInfo`,
  `procInfo`, `utilSample`, `clockKind`) so the whole collector logic compiles
  and is testable without cgo or an NVIDIA driver.
- `nvidia/collector.go`: discovery (init → count → handle → PCI id), device
  sampling (utilisation, VRAM v2, encoder/decoder, temperature, power +
  enforced limit, fan, four clocks, PCIe current/max, PCIe throughput), and
  per-process attribution: graphics/compute/MPS union by PID with `Kind` OR-ed,
  `UsedGpuMemory == ^uint64(0)` ⇒ `memory_bytes: null`, utilisation samples
  accepted only when the PID is listed, timestamp advances, and SM/enc/dec ≤ 100,
  MIG-enabled devices skip `GetProcessUtilization` but keep memory, UMA fallback
  to `/proc/meminfo` + Σ per-process memory, one container warning from
  `/proc/self/cgroup`.
- `nvidia/real.go` (`cgo && nvml && !nonvml`): the go-nvml binding, including
  the `[32]int8` bus-id buffer and the three-value `GetMigMode`.
- `nvidia/stub.go` (`!cgo || !nvml || nonvml`): absent vendor plus the
  actionable `AbsentReason` when `/sys/bus/pci/drivers/nvidia` exists.
- `fake_test.go`: full Phase 3 test table with a fake API (init failures,
  kind mapping, unavailable memory, sample validation, lastSeen advance, MIG,
  bus-id normalisation, UMA, container warning, nil API).
- `mixed_test.go`: registry with a fake NVIDIA device + 2 fake Arc cards —
  3 devices, NVML per-PID % on the NVIDIA card, fdinfo % on the loaded Arc,
  nothing attributed to the idle Arc.

**Gate**

```
gofmt: clean / vet: clean / build: ok / CGO_ENABLED=0 build: ok / test -race: ok
go build -tags nonvml ./... -> ok
go build -tags nvml ./...    -> ok
LD_PRELOAD=/usr/lib64/libnvidia-ml.so.1 go test -tags nvml ./internal/collectors/gpu/nvidia/ -> ok
```

**Live verification (RTX 3090, `-tags nvml` + LD_PRELOAD)**

```
mcmon --dump-json --only=gpu   nvidia 0000:01:00.0
  util 22 %, vram 1826684928 / 25769803776, temp 40 C, power 36.016 W, fan 50 %,
  clock 210 / max 2100 MHz, pcie 1x16 current, 4x16 max, 8 processes
nvidia-smi --query-gpu=pci.bus_id,utilization.gpu,memory.used,memory.total,temperature.gpu,power.draw,fan.speed,clocks.sm --format=csv,noheader,nounits
  00000000:01:00.0, 22, 1743, 24576, 40, 36.02, 50, 210
```

Every field matches (`1743 MiB = 1826684928 B`), well inside the ±2 pp / ±1 %
tolerance. Per-process rows carry `memory_bytes` and are marked valid; `gpu_pct`
is `null` until the second sample after a process appears, as specified.

**Deviations / notes**

- `-tags nvml` remains opt-in (DECISIONS P2-1); the tagged *test* binary needs
  the same `LD_PRELOAD` as the tagged binary on this toolchain.
- Duplicate timestamps inside a single batch are dropped by tracking the running
  maximum, which is stricter than "greater than the previous call" and keeps
  per-PID percentages from being written twice in one cycle.
- UMA `vram_used` uses the per-process sum from the previous tick (the registry
  samples devices before processes); one tick of lag is documented in the code.

## Phase 4 — process tree, `.desktop`/cgroup app matching, GPU merge

**Built**

- `internal/collectors/process`: `/proc/<pid>/stat` anchored on the first `(` and
  the last `)` (fixture `4242 (a b) c)` → comm `a b) c`), state decoding, starttime
  PID-reuse guard, `status` hybrid PSS (`RssAnon + RssShmem + RssFile/share` with
  a 5 s size-weighted harmonic-mean maps cache) and `statm` fallback, `io`
  read/write deltas, `cmdline` NUL split, `exe` readlink, task counts, children
  map, sharded worker pool (`min(4, GOMAXPROCS)`) and `--cpu-scale`.
- `internal/aggregator/appmatch`: exact-prefix `.desktop` parser (group starts at
  a line equal to `[Desktop Entry]`, CRLF never matches, last key wins, ignore
  list), exec resolution with the opaque/transparent/cmdline tables, exception
  table, argv disambiguation, cgroup v2 matching (recursive `cgroup.procs`,
  snap-scope id derivation), `gnome-system-monitor-kde` normalisation.
- `internal/aggregator/build.go`: GPU merge across every device, app matching,
  `AppStats` per app, and `app_dedupe` detection by comparing the naive vs
  de-duplicated totals.
- `cmd/mcmon`: process collector + matcher wired into `--dump-json`; `apps`
  implies `processes`; `app_dedupe=true` is surfaced in `warnings.apps`.

**Gate**

```
gofmt: clean / vet: clean / build: ok / CGO_ENABLED=0 build: ok / test -race: ok
```

**Live verification**

```
--only=processes,apps --interval=1s
  procs 943  (ls -d /proc/[0-9]* | wc -l = 946, within the ±3 tolerance)
  apps  5    (codium 5 pids, foot 5, mission-center-AM 1, org.kde.dolphin 1, sonora-AM 1)
--only=gpu,processes,apps
  pid 89362 (mango compositor) usage.gpu_mem_bytes = 7176192, merged from the Arc card
```

**Deviations / notes**

- `process.Options` has no `GPU func()` field: the GPU merge happens once in
  `aggregator.Build` exactly as spec 3.4 orders it, so the collector stays free
  of GPU knowledge and there is no double-count risk.
- `app_dedupe` is reported as a `warnings.apps` entry `app_dedupe=true` rather
  than a new top-level JSON field, because `models.Dump` is a VERBATIM file and
  §3.1 does not define that field.
- `CLK_TCK` is the constant 100 (the Linux userspace ABI on every architecture
  this project targets; Alpha/MIPS use 1024 and are out of scope).

## Phase 5 — systemd services collector (D-Bus)

**Built**

- `service/hash.go`: `ServiceID` = FNV-1a 64 over `scope + "\x00" + object path`
  (`[D]` for Magpie's ahash), so system and user units with the same path differ.
- `service/systemd.go`: `systemdAPI` interface + the listing algorithm —
  `Subscribe` (failure ⇒ every collect is a full refresh plus one warning),
  `ListUnitFiles` keyed by basename with `@` removed, `ListUnitsByNames` with the
  `ListUnits` fallback, `.service`/`.socket`/`.mount` filter, `not-found` dropped,
  `enabled` only for `state == "enabled"`, `running`/`failed` from
  `ActiveState`, `MainPID`/`User`/`Group` from properties, signal-driven updates
  and removal of units that disappear.
- `service/real.go`: godbus binding (system then session bus, name-owner check,
  match rules for `UnitFilesChanged`/`Reloading` and per-unit
  `PropertiesChanged`, action calls with `dbus.FlagAllowInteractiveAuthorization`,
  polkit errors mapped to `ErrPermission`).
- `service/logs.go`: `journalctl -u <unit> -b -n ≤5 -o cat --no-pager` (+`--user`)
  with a 2 s timeout and one warning when the binary is missing.
- `service/openrc.go`: minimal OpenRC fallback (`/etc/runlevels`, `/run/openrc`)
  used only when systemd is absent and runlevels exist — `[?]`, unverified.
- `service/systemd_test.go`: fake-bus scenarios A–E, reload, unit removal,
  every non-enabled state, action mapping; `live_test.go` for the real bus.
- `cmd/mcmon`: services wired into `--dump-json`, with per-service usage from the
  `MainPID` subtree when the process domain is present.

**Gate**

```
gofmt: clean / vet: clean / build: ok / CGO_ENABLED=0 build: ok / test -race: ok
```

**Live verification**

```
--only=services
  277 units (223 system + 54 user)
  running .service units: 48   (systemctl list-units --type=service --state=active = 44;
                                difference: transient units without unit files)
  sshd.service pid 2195        (systemctl show -p MainPID --value sshd.service = 2195)
DBUS_SYSTEM_BUS_ADDRESS=unix:path=/nonexistent DBUS_SESSION_BUS_ADDRESS=unix:path=/nonexistent
  exit 0, services [], warnings: "systemd: system bus: dial unix /nonexistent: ...",
  "systemd: session bus: ...", "services: unavailable (no systemd bus, no OpenRC)"
Live test: unique ids, a stable row count across two collects, sshd logs ≤ 5 lines,
a missing unit returns an error without blocking until the context deadline.
```

**Deviations / notes**

- `service.Collector` is a VERBATIM interface without `TakeWarnings`/`Start`, so
  the package exposes `Start(c)` and `TakeWarnings(c)` helpers that type-assert.
- The system bus is the required connection; the session bus is best-effort (user
  units are listed when it is reachable). With **both** addresses broken the
  domain degrades to an empty list plus warnings, as required; a broken system
  bus alone on a host with a live session bus still lists user units, which is
  what §1.12's "two connections" implies.
- OpenRC directories are `[?]` in the spec and this host runs systemd, so that
  path is implemented but unverified (recorded in VERIFY_ON_HARDWARE).

## Phase 6 — Bubble Tea TUI (Performance, Apps, Processes, Services)

**Built**

- `internal/tui/model.go`: root model with one re-armed waiter per feed
  (CPU, memory, disk, network, GPU, process table, services), header (tab bar,
  hostname, uptime, interval), footer (context help, status, warnings), the
  too-small guard (`< 60×15` ⇒ "terminal too small") and selection tracking by
  stable key (device key, app id, PID, service id).
- `keys.go`: `1-4`/`tab`/`shift+tab`, `j/k`/arrows, `pgup/pgdn`, `g/G`, `/`
  filter (typed buffer, `esc` clears), `s`/`S` sort cycle and reverse, `t`
  tree/flat, `m` merged subtree stats, `x`/`X` with a `y/n` confirmation,
  service `u/d/r/e/D` with confirmation, `enter` (app expand / process node /
  service log drawer), `?` help, `q`/`ctrl+c`.
- `performance.go`: device list (CPU, memory, every disk, every interface,
  every GPU with vendor/driver) with current value and a sparkline, plus a
  detail pane per device kind (per-thread grid, memory composition, disk I/O,
  interface addresses, GPU clocks/temp/power/fan/PCIe/top processes).
- `apps.go`, `processes.go`, `services.go`, `table.go`: hand-written tables
  (no `bubbles/table`) with weight-based column widths, a one-cell gutter,
  ellipsis truncation through `lipgloss.Width`, a scrolling window that keeps
  the selection visible, tree indentation, and the service log drawer.
- `format.go`/`styles.go`: IEC bytes, rates, one-decimal percentages, the
  §1.10 display-name rule, ANSI-256 severity colours and `NO_COLOR`.
- `cmd/mcmon`: every domain wired on its own goroutine, services polled at 5 s
  with `Changes()` support, actions (SIGTERM/SIGKILL, unit verbs, journal tail)
  executed inside Bubble Tea Cmds, `Registry.Close()` on exit.
- Tests: model/key tests (tabs, filter, sort, selection stability, confirm,
  merged stats), golden frames for all four tabs at 120×40 and 80×24, width and
  height invariants on every frame, terminal-too-small, mixed-rig GPU rows, a
  real `tea.Program` smoke test with scripted input, plus the frame-generation
  helper vectors from Appendix C.

**Gate**

```
gofmt: clean / vet: clean / build: ok / CGO_ENABLED=0 build: ok / test -race: ok
```

**Live verification**

```
./mcmon --dump-json --interval=1s   (712 589 bytes, valid JSON)
  cpu 32 logical, util 11 %; memory used 20.7 GB / 67.2 GB; 13 disks; 51 nets;
  2 GPUs (xe); 956 processes; 5 apps; 277 services
  warnings: cpu RAPL (root-only), nvidia not compiled in
./mcmon (pty)  keys 2,3,j,s,4,q -> exit 0, alt-screen and cursor restored
TUI CPU on this 950-PID host at --interval=1s: 4.62 % of one core
  (was 12.2 % before the Phase 6 optimisations; target < 5 %)
```

**Deviations / notes**

- `charm.land/bubbles/v2` is not used: the filter box, key help and scrolling
  are hand-written (the spec forbids `bubbles/table` anyway, and hand-writing
  keeps the golden tests deterministic and the dependency set at the pinned
  minimum). Behaviour matches the Phase 6 key map.
- `?` toggles a one-line expanded help in the footer rather than a modal.
- Sparkline width shrinks below 58 columns so the value column stays readable.
- Performance work needed to meet the CPU budget, all measurement-driven:
  per-PID timestamps plus `status`/`io` read on alternate ticks (rates stay
  exact because each PID carries its own elapsed time), the maps walk spread
  over five ticks, a 30 s cache for the CPU's slow sysfs/cpuinfo fields, a 5 s
  cache for interface kind/link speed and a 10 s cache for addresses, a PATH
  search cache in the app matcher (kernel threads and other-user processes were
  re-stating every PATH entry each second), and cached cmdline/exe/task counts
  keyed by starttime.

## Review fixes (branch `review-fixes`)

A full read-through of the merged tree found twelve defects worth fixing. Each
one has a regression test that fails against the pre-fix code; the two that were
verified by reverting the fix are marked (verified).

| # | Defect | Fix | Regression test |
|---|---|---|---|
| 1 | Network address cache used `append` on every 10 s refresh, so the list doubled forever (2 → 4 → 8 …). Proven live at t+11 s. | The cache entry is rebuilt per interface on each refresh; the lookup is behind `addrsFn` so the 10 s path is testable against a fixture root. | `network.TestAddressRefreshReplacesNotAppends`, `…DropsRemovedInterface` (verified: fails on the old code with 2→4) |
| 2 | `X` (SIGKILL) on the Apps tab sent SIGTERM: the confirmation dropped the signal and `runConfirmed` hard-coded TERM. | The action carries the signal (`kill-app:KILL`); both app and process paths share the encoded signal. | `tui.TestAppsSigkillSendsSigkill`, `TestAppsSigtermSendsSigterm` |
| 3 | With `Actions.Kill == nil` and `Actions.Service != nil`, pressing `x` called a nil func inside a Cmd (panic). | Each branch guards the callback it is about to use. | `tui.TestMissingKillActionDoesNotPanic` |
| 4 | `pushRings` ran on every domain message, so each ring advanced five times per second and "120 samples" meant 24 s. | `pushRings(kinds...)` pushes only the devices of the domain that published. | `tui.TestRingCadencePerDomain` |
| 5 | Disk read/write, network rx/tx and GPU VRAM/GTT graphs required by the Phase 6 layout were missing (numbers only). | Per-series rings (`:read`, `:write`, `:rx`, `:tx`, `:vram`, `:gtt`) and a sparkline row for each in the detail panes. | `tui.TestDetailGraphsPresent` |
| 6 | `Discover` ran once per process lifetime and appended to its maps: a hot-plugged GPU never appeared, a removed one stayed forever. | `Discover` rebuilds the device set and swaps it in; `Feed` re-discovers every 30 s and immediately when a sample mentions an unknown device. | `gpu.TestRediscoverReplacesDeviceSet`, `TestFeedRediscoversOnUnknownDevice`, `TestFeedRediscoveryInterval` |
| 7 | `Enabled` was false for every instance unit (`getty@tty1.service` looked up as `getty@tty1.service`, file keyed `getty@.service`). | Instance names map to their template key; the exact name is still tried first. | `service.TestInstanceUnitUsesTemplateUnitFile` |
| 8 | When `Subscribe` failed, every Collect did a full D-Bus listing (≈2.6 s wall here) and never refreshed MainPID. | The unsubscribed path re-lists at most every 30 s and rebuilds the units, so properties refresh. | `service.TestScenarioCSubscribeFailure` (rewritten to the new contract), `TestUnsubscribedRefreshPicksUpProperties` |
| 9 | fdinfo was read with one 8 KiB `Read`, silently dropping everything past the buffer. | Read the first chunk, then `io.ReadAll(io.LimitReader(…, 64 KiB))`; warn when the limit is hit. | `drmfd.TestSweepReadsWholeFdinfo` (verified: fails on the old code, vram = 0) |
| 10 | After `tea.Program.Run` returned nothing cancelled the collectors, and `Registry.Close` could tear down NVML under an in-flight sample. | `runTUI` owns a cancellable context and a `feedGroup` WaitGroup: cancel, wait (5 s cap), then Close. | `main.TestFeedGroupWaitsForRunners`, `TestFeedGroupWaitTimesOut` |
| 11 | `dedupeTotalChanged` recomputed `PrimaryPIDs`, `MergedUsage` and `AppStats` for every app on every tick. | `AppStatsWithNaive` returns the de-duplicated and naive totals from one pass; `sameUsage` compares them. | `aggregator.TestBuildAppStatsDedupe` |
| 12 | `Build` added into `p.Usage.GPUPct` without resetting, so a second build doubled GPU usage. | Build owns the GPU fields and recomputes them from zero. | `aggregator.TestBuildIsIdempotent` |

Gate on the branch: `gofmt: clean / vet: clean / build: ok / CGO_ENABLED=0 build: ok
/ test -race: ok`. Live: `./mcmon --dump-json --interval=1s` still valid (unique
addresses per interface), TUI runs at 4.50 % of one core with all domains.

Not addressed here (listed in the review, still open): filter semantics per tab,
the tree glyph on every row, orphan processes invisible in the process list,
`cpu.go` duplicate assignments and the `parseStat` shadowing, missing
`internal/models` tests, ANSI bytes baked into the golden files, and the
`build.go` GPU-field ownership being a struct mutation rather than an explicit
copy.

## Review fixes, second pass (branch `review-fixes-2`)

The cosmetic and structural items the first pass listed but did not touch.

| Item | Change | Test |
|---|---|---|
| Tree glyphs | Every row carried a bare `└`; now proper `├─`/`└─` with continuation prefixes, built during the walk. | `tui.TestGoldenViews` (regenerated), `TestOrphanProcessIsListed` |
| Hidden processes | The tree only showed descendants of the smallest PID, so a process whose parent exited between samples vanished. Tree rows now append every unvisited PID at depth 0; flat mode lists all PIDs, not just descendants. | `tui.TestOrphanProcessIsListed` |
| Filter semantics | Apps filtered on the desktop id only, Services on name+description. Every tab now matches name (or id/description) **and PID**, per the Phase 6 key map. | `tui.TestAppFilterMatchesNameAndPID`, `TestServiceFilterMatchesPID` |
| `NO_COLOR` | Disabled colour but still emitted bold/reverse/faint, so the goldens were full of `\x1b[…m`. All styles are plain now; selection is shown by a two-cell `> ` gutter in every table. | `tui.TestNoColourEmitsNoEscapes`, `TestSelectionMarkerVisibleWithoutColour`; goldens regenerated with 0 escape bytes |
| `cpu.go` cleanups | Duplicate governor/driver/EPP assignment removed, `lines` shadow of `parseStat` renamed, `/proc/cpuinfo` parsed at most once per Collect, RAPL powercap probed once instead of every tick, malformed `cpuN` lines skipped instead of silently indexed as CPU 0. | `cpu` package tests |
| Process census | A failed `/proc` listing used to report "0 processes"; the previous census is kept instead. | covered by the fixture tests (the error branch itself is untested) |
| `internal/models` | Had no tests at all. Added `Opt` JSON round-trip, `Or`, `Merge`, dump-shape and state-string coverage. | `internal/models` now runs |
| Performance pane | Device list now 2/3 of the width with an 11-cell value column: rates no longer truncate to `146.5 K…`, and GPU rows carry the spec's `GPU <n>  <name>  <driver>  <pci>` label. | `tui.TestGoldenViews` |

Gate: `gofmt: clean / vet: clean / build: ok / CGO_ENABLED=0 build: ok / test -race: ok`.
Live: dump valid (VSCodium 5 pids), TUI tabs/filter/quit clean, 4.5 % of one core.

Still open, deliberately: the duplicated `satSub`/`readUint`/`readString` helpers across
six packages (a shared `fsutil` is the fix, but it is a pure refactor and touches
every collector), and `Build` owning the GPU fields by mutation rather than a copy
(documented in P7-4; a copy would add ~1000 struct writes per tick for no gain).

## Review fixes, third pass (branch `review-fixes-3`)

The two items the second pass left open, plus one that fell through.

| Item | Change |
|---|---|
| Duplicated helpers | `internal/fsutil` now holds `ReadString`, `ReadTrimmed`, `ReadUint`, `ReadInt`, `ReadFirstUint` and `SatSub`. Eleven packages use it; the local copies in disk, memory, network, process, cpu, amd and intel are gone. `ReadUint` parses with `strconv.ParseUint`, so an overflowing sysfs value is now *absent* instead of a silently wrapped number (the reason these copies drifted apart in the first place). |
| Census error branch | `Collector.countProcs` is now reachable from a test: the collector takes a `readDir` field (default `os.ReadDir`). `TestProcCensusKeepsPreviousOnReadError` proves a failed listing keeps the previous census and warns, instead of publishing "0 processes". |
| `parseUint32` range | `v > 1<<32` → `v >= 1<<32`: 2^32 used to pass the check and truncate to 0, i.e. a bogus PID became "no PID". `TestParseUint32Bounds` pins both sides of the boundary. |

Tests added: `internal/fsutil` (6 functions, including overflow and whitespace-only
files), `cpu.TestProcCensusKeepsPreviousOnReadError`, `service.TestParseUint32Bounds`.

Gate: `gofmt: clean / vet: clean / build: ok / CGO_ENABLED=0 build: ok / test -race: ok`.
Live: dump valid, TUI exits 0, 4.50 % of one core.

Remaining from the review: `Build` owning the GPU fields by mutation (P7-4, deliberate).

## Dependency update (branch `deps-update`)

The spec's rule for §2.1 is "use the pinned versions unless `go list -m -u all`
shows a newer release; upgrade, run the gate, keep it only if it passes". That
check was never run before, so it is now.

Direct requirements were already at their newest release — `bubbletea/v2 v2.2.0`,
`lipgloss/v2 v2.1.1`, `NVIDIA/go-nvml v0.13.4-1`, `godbus/dbus/v5 v5.2.4`,
`golang.org/x/sys v0.50.0` — so the pinned versions in §2.1 stand unchanged.

Indirect modules that moved (all gate-verified, `go test -count=1 ./...` clean,
TUI and dump re-checked live):

| Module | From | To |
|---|---|---|
| `charmbracelet/ultraviolet` | v0.0.0-20261008173134-6b8d4baf91b4 | v0.0.0-20261125122737-8ed499892fb4 |
| `xo/terminfo` | v1.0.0 | v1.3.1 |
| `golang.org/x/sync` | v0.22.0 | v0.25.0 |
| `aymanbagabas/go-udiff` | v0.4.1 | v0.4.2 |
| `go.yaml.in/yaml/v3` | v3.0.5 | v3.0.6 |

`go list -m -u all` still reports `bits-and-blooms/bitset` and `golang.org/x/exp`
as upgradable, but `go mod why` answers "main module does not need module" for
both: they exist only in the module graph of dependencies. Upgrading them would
mean adding require directives for code mcmon never compiles, so they are left to
whatever the graph selects.

The ultraviolet bump is the risky one (it is bubbletea's input layer); the golden
tests, the model tests and a scripted pty run (tabs 2/3/4, quit) all pass with it,
and key handling is unchanged.

## CPU budget: measurement correction (branch `cpu-budget`)

**The numbers in the earlier sections are wrong and are superseded.** The ad-hoc
harness used to check "CPU use of the process itself < 5 % of one core" read
`/proc/<pid>/stat` with

    read -r _ _ _ _ _ _ _ _ _ _ _ _ _ U1 _ S1 _ < /proc/$PID/stat

which puts `utime` (field 14) in `U1` and **`cutime` (field 16)** in `S1` —
`stime` (field 15) was never read. `cutime` is 0 for a process that has not
reaped children, so every reported figure counted user time only. On this host
system time is ~60 % of mcmon's cost, so the real numbers are about 2.2× the
published ones:

| Claimed (user only) | Real (user + sys) |
|---|---|
| 12.20 % before the optimisation work | ~26 % |
| 4.62 % / 4.50 % after it | ~10 % |
| "4.50 % with all domains" (review passes 1-3) | 9.65 % measured correctly |

`scripts/cpu-budget.sh` (and `make budget`) now does it properly, printing both
halves so a field mix-up is visible at a glance:

    performance-tab     4.58% of one core (user 0.27s + sys 0.28s over 12s)
    3                  12.75% of one core (user 0.85s + sys 0.68s over 12s)

**What was done about it.** Starting from 9.65 %, measured correctly:

- The process table is sampled at full rate only while the Apps or Processes tab
  is on screen; otherwise it refreshes every 5 s (Mission Center behaves the
  same way — its process list refreshes while visible). Published through an
  `atomic.Bool` from the TUI, so the collector stays a plain collector.
- The DRM fdinfo sweep follows the same visibility flag: every tick when a tab
  shows per-process GPU data, every fifth tick otherwise (it keeps the GPU
  detail pane's top list warm either way).
- Interface addresses: each `iface.Addrs()` is a full netlink dump, and the
  collector was doing one per interface per refresh — with 51 interfaces that
  was 60 % of the network domain. Addresses now refresh one shard per tick.
- Disk identity (vendor, model, kind, capacity) is cached per device instead of
  re-read every tick, and pruned when a device disappears.

Result on this host (32 cores, ~950 PIDs, 1 s interval, `make budget`):

| State | Before (real) | After (real) |
|---|---|---|
| Performance tab (default) | 9.65 % | **4.4-4.8 %** |
| Processes tab open | 12.3 % | **12.8-13.1 %** |

**The remaining gap, stated plainly:** with the Processes tab open, mcmon costs
~13 % of one core, not < 5 %. The floor is the /proc walk itself: 950 PIDs ×
(stat + status/2 + io/2) ≈ 2400 syscalls/s, which is ~5.4 % on this kernel
before any TUI work, and the other domains (GPU 2.4 %, network 0.3 %, disk, CPU,
memory) add the rest. Reaching < 5 % with the process list visible needs one of:
one syscall per PID per tick (drop the hybrid PSS `status` read to every Nth
tick — costs up to N seconds of memory/disk staleness), the aggregate
`/proc/diskstats` + `/proc/net/dev` reads instead of sysfs, or a 2 s process
interval. Each is a documented deviation, not a free win; none is implemented
here.

Regression tests: `main.TestProcessTableIdlesWhenHidden`,
`TestAlwaysSampleWithoutVisibilityKeepsOldBehaviour` (the visibility gate),
`tui.TestTabSwitchPublishesProcessVisibility` (the flag follows tabs),
`network.TestAddressRefreshReplacesNotAppends` (now exercises the sharded
refresh), `gpu.TestSweepEveryThinsTheWalk` (sweep cadence).
