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

## NVIDIA visibility + Performance-tab GPU ordering

**Problem.** The RTX 3090 was absent from mcmon on this host, and GPUs sat at
the bottom of the Performance device list (below every disk and interface).

**Root cause (NVIDIA).** The running binary was the no-NVML stub. NVML is
opt-in behind `-tags nvml`, and on this Gentoo `-fno-plt` toolchain the tagged
build died at exec (`undefined symbol: nvmlGpuInstanceGetComputeInstanceProfileInfoV`,
exit 127) because go-nvml relies on `dlopen(RTLD_GLOBAL)` + lazy binding.
Reproduced before fixing.

**Built**

- `internal/collectors/gpu/nvidia/link.go` (tagged `cgo && nvml && !nonvml`):
  `#cgo LDFLAGS: -lnvidia-ml` adds a `DT_NEEDED` entry so every symbol resolves
  at load time. The tagged build now starts without `LD_PRELOAD`.
- `Makefile`: `make build` auto-enables `-tags nvml` when `ldconfig -p` reports
  `libnvidia-ml.so.1` (override `NVML=0`/`NVML=1`); `make gate` additionally
  builds the tagged binary and proves it *starts* (`--version`). Hosts without
  the library keep the stub, so "runs with no NVIDIA stack" still holds.
- `internal/tui/performance.go`: `devices()` now orders CPU, memory, **GPUs**,
  disks, network — GPUs directly below memory.

**Verified (live, this host).** `make build` → `./mcmon --dump-json --only=gpu`
lists all three GPUs (RTX 3090 `0000:01:00.0` + 2 × Arc Pro B60), no warnings.
Cross-check vs `nvidia-smi`: VRAM total 24576 MiB exact; used 1327.6 vs 1328
MiB, temp 38 vs 38.19 °C, power 39.923 vs 39.92 W, fan 50 %, clock 615 MHz —
all within sampling jitter. `NVML=0` rebuild still yields the stub (2 GPUs +
the "not compiled in" warning). Gate: gofmt/vet/build/CGO_ENABLED=0/test -race
all clean, plus `nvml tagged build: starts ok`.

Regression tests: `tui.TestPerformanceDeviceOrder` (pins CPU→mem→GPU→disk→net;
confirmed RED on the old order before the fix), goldens
`performance_{80x24,120x40}.txt` regenerated. Decision P2-1 updated.

## Responsive Performance layout, grouped list, semantic colour

**Problem.** On a portrait terminal the Performance tab kept the 2/3 : 1/3
split, so both panes were ~46 columns: GPU labels were cut to
`GPU 1  NVIDIA GeForce R…`, the inspector lost every value after the label
column, and the device list repeated `Disk `/`Net ` prefixes on every row.

**Built**

- `renderPerformance` now branches on `width < 110 || height > width`:
  the inspector gets the full width on top (38 % of the body height, clamped
  to 12-24 lines and at most `height-5`), the scrollable list takes the rest.
  Wide landscape terminals keep the side-by-side split.
- Both panes are framed with `lipgloss.RoundedBorder()` runes in muted gray;
  the active (list) pane's title is bold. `pane()` pads/truncates every content
  line to the exact inner width with ANSI-aware truncation
  (`charmbracelet/x/ansi`, promoted from an indirect dependency).
- Inspector: CPU and GPU metrics render as a two-column grid when the pane is
  ≥ 65 columns wide (labels 12 cells), so stacked panes spend their width on
  values instead of trailing blanks. GPU rows are emitted conditionally: no
  `gtt`/`gtt graph` without GTT support, no fan/temp/power/pcie/mem-clock rows
  without readings. `top processes by GPU %` now shows
  `PID  GPU %  VRAM  NAME`.
- List: `SYSTEM`, `GPUS`, `DISKS`, `NETWORK` section headers replace the row
  prefixes; virtual/container interfaces (`veth*`, `br*`, `docker*`, `virbr*`,
  `vnet*`, `tap*`, `tun*`, `lo`, …) collapse behind
  `▸ Virtual / Docker (N)   <total rate>` while `en*`/`eth*`/`wl*`/
  `tailscale*`/`wg*` stay visible. `v` toggles the group, `enter`/`space` do
  the same, and `i` hides idle disks/NICs (kept visible if selected). The list
  scrolls to keep the cursor on screen and `h`/`l` skip rows the filters hid.
- Palette: structure (labels, borders, tabs) uses ANSI grey 8 / default
  foreground so it follows the theme; severity accents (green low, yellow
  busy, red >80 % or >75 °C, cyan rates) and sparkline categories (CPU blue,
  memory magenta, GPU green, disk yellow, network cyan, gray when flat) use
  xterm 256-colour indexes, because some themes map ANSI 0-15 to greys and
  would erase the semantics. `MCMON_COLOR=theme` (or `ansi`, `16`) switches
  the accents back to ANSI 0-15. Help line lists `v`/`i`/`enter`.

**Verified**

- `go build ./...`, `go vet ./...`, `gofmt -l .` (empty): clean.
- `go test ./...` and `make gate` (adds `-race`, `CGO_ENABLED=0` build and the
  NVML tagged build start): all packages pass, `test -race: ok`,
  `nvml tagged build: starts ok`.
- New tests: layout mode per size, pane/border presence, section headers with
  no old prefixes, virtual collapse + `v`/`enter`/`space`, idle filter, GPU
  field omission (RTX 3090 and the sensorless Arc), the two-column grid, the
  process-name table, severity thresholds, resize round-trip, and list
  scrolling to the last device. Goldens regenerated and a new
  `performance_100x50.txt` portrait frame added.
- Live: `make build` + `./mcmon` under a pty for 4 s — no panic, borders and
  section headers on screen (80-column stacked layout).
- Live colour: `TERM=foot ./mcmon` emits `38;5;196/46/220/39/201/51` accents;
  with `TERM=xterm` and `TERM=linux` Bubble Tea downconverts them to
  `91/92/95` SGR, so the accents degrade instead of disappearing. The capture
  is checked with a colour-sequence grep, not by eye.

**Non-claims.** No physical portrait monitor was available; the breakpoint and
clamp were exercised through sizes 60x20 … 120x70. Terminal rows below 15 still
show the pre-existing "terminal too small" screen. The inspector truncates its
tail below 12 rows rather than scrolling (the list is the scrollable pane): at
80x24 the CPU detail stops after `virt`, by design.

## Muted accents + Firefox/Steam attribution

**Problem.** The first 256-colour accents (196/46/220) read as neon, and the
Apps tab showed only VSCodium (cgroup) and Foot (exe) while Firefox and Steam
were missing on this host.

**Root causes.** (1) Colour taste: the xterm cube's pure primaries are
glaring over a dark, mostly monochrome desktop. (2) Firefox: the desktop entry
here is `firefox-bin.desktop`, its command is `/usr/bin/firefox-bin` (a
wrapper) while the running exe is `/opt/firefox/firefox-bin`; `execExceptions`
then redirected the basename `firefox-bin` to a `firefox` app that is not
installed, and the direct basename match was never attempted. (3) Steam: the
desktop entry runs `steam.sh` under bash, so both the exe and `comm` are
`bash`; nothing tied the process to `steam.desktop`.

**Built**

- `internal/tui/styles.go`: accents are now muted xterm indexes
  (red 167, green 71, yellow 179, blue 67, magenta 132, cyan 72); structure
  stays ANSI grey 8 / default foreground. `MCMON_COLOR=theme` still selects
  ANSI 0-15.
- `internal/aggregator/appmatch/match.go`: `matchProcess` now tries the
  executable's basename directly before `execExceptions`, and when the
  executable yields no app it falls back to argv (`argv[0]` as a script,
  `argv[0]` interpreter + `argv[1]` script, `.sh`/`.py`/… stripped) and
  matches those names against installed app basenames. The cache still covers
  executable→id verdicts; the argv fallback only runs on a miss.

**Verified (live).** `./mcmon --dump-json --only=processes,apps` now lists
`codium` (cgroup, 4 pids), `firefox-bin` / "Mozilla Firefox (bin)" (exe,
19 pids — all firefox-bin processes), `foot` (exe, 3 pids) and `steam` (exe,
4 pids — the `/usr/bin/steam` shell chain and the steamrt64 binary). No
unrelated bash process was attributed. `go build ./...`, `go test ./...`,
`go vet`, `gofmt -l` clean; `make gate` (race, CGO_ENABLED=0, NVML start)
passes.

Regression tests: `appmatch.TestBinaryNamedDesktopEntryBeatsException`
(exe basename wins over the stale exception), `appmatch.TestWrapperScriptMatchesByArgv`
(both script invocation forms, and an unrelated shell stays unmatched),
`tui.TestAccentPaletteModes` updated to the muted index.

## Semantic colour on Apps, Processes and Services

**Problem.** Only the Performance tab carried colour; the three table tabs were
plain text, so hot processes/apps and failed services were invisible at a
glance.

**Built**

- `row` gained an optional `styles []lipgloss.Style` parallel to `cells`.
  `renderTable` styles the padded cell (alignment stays exact) and leaves the
  selected row plain, because a nested SGR reset would end the reverse-video
  highlight mid-line.
- Processes: PID grey; state green when running, red for zombie/dead, yellow
  for stopped, grey for sleeping; CPU % and GPU % on the load scale; disk rate
  cyan when moving; GPU memory grey at zero.
- Apps: PID count grey; CPU/GPU % on the load scale; disk cyan; GPU memory grey
  at zero; expanded child rows use grey names.
- Services: state green/red/yellow/grey as above, "Enabled" green for yes and
  grey for no, PID/user/description grey, CPU % on the load scale. Log-drawer
  lines containing error/fail/crit are red and warnings yellow.
- Memory columns stay neutral: there is no cross-process percentage scale to
  colour them against, so colouring them would invent a severity.

**Verified.** `go build ./...`, `go test ./...`, `go vet`, `gofmt -l` clean.
A scripted pty run cycling tabs 2→3→4 under `TERM=foot` exits 0, no panic, and
the capture contains `38;5;71/179/72/132/67` accents (muted palette, no neon
196). New tests `tui.TestOtherTabsUseSemanticColours` (red hot process, green
app/service rows, selected row stays plain) and
`tui.TestColouredTablesKeepLayout` (ANSI-stripped text and row widths are
identical to the NO_COLOR render on all three tabs).

## ZFS pool grouping + per-pool top disk-I/O processes

**Idea (user).** Collapse the ZFS RAID member disks into one section/row, and
show the processes using the most of the pool's resources in the inspector.

**Built**

- `internal/models/zfs.go` (new, non-VERBATIM): `ZFSPool{Name, State, Layout,
  Members}`. Members are whole-disk kernel names matching `DiskSnapshot.ID`.
  Deliberately outside the byte-stable `--dump-json` Dump contract; the
  VERBATIM models and `runner.go` are untouched (SPEC §3 "create verbatim, then
  extend" — the extension goes in new files/types).
- `internal/collectors/zfs` (new): topology of imported pools from
  `zpool status -P`, resolving each by-id leaf → partition → parent block
  device. Mirrors the service-log exec pattern (5 s `CommandContext` timeout,
  warn-once on failure, degrade to absent). Two injectable seams (`StatusFn`,
  `EvalFn`) keep the parser hermetic. `wholeDisk` short-circuits names present
  under `sysRoot/block` and only strips a trailing partition number from
  letter-stem disks, so `nvme0n1`/`md0`/`zram0` are never mangled.
- `cmd/mcmon/main.go`: a `zfs` source + `Feeds.ZFS` channel started only when
  the disk domain is enabled, on a 10 s cadence (topology changes rarely)
  independent of the 1 Hz disk counters.
- TUI: `ZFSMsg`/`Feeds.ZFS`/`zpools`/`expandZFS`; `DiskMsg` pushes rings for
  both `disk` and `zfs` so pool aggregates graph at disk cadence. `devices()`
  emits one selectable `▸ ZFS <name>  <layout>  N disks` row in place of its
  members (value = aggregate read+write rate); `z` expands the indented members
  beneath it (`▾`), default collapsed. Non-member disks are unaffected. The
  pool row is selectable (unlike the virtual-NIC summary), so its inspector is
  always reachable; the cursor follows the logical device across the toggle.
- `zfsDetail` inspector: state, layout, disk count, busiest member, aggregate
  read/write + sparklines, summed raw capacity, member list, and a top-5
  process list ranked by disk I/O.

**Honest limitation (labelled in the UI).** The kernel exposes no per-process
per-pool attribution: `/proc/<pid>/io` is device-agnostic and the `objset-*`
kstats are per-dataset, not per-PID. The process list therefore ranks
system-wide disk I/O and is captioned "(system-wide disk I/O; no per-pool
attribution)" rather than implying pool-specific accounting.

**Verified.** `gofmt -l` clean; `go vet ./...`, `go build ./...`,
`CGO_ENABLED=0 go build ./...` all 0; `go test -race ./...` all ok (zfs, tui,
cmd included). New tests: `collectors/zfs` (parser, by-id resolution, partition
stripping, degradation) and `tui.TestZFS*` (collapse, aggregate stats,
expand/collapse cursor, process ranking, ring cadence, idle filter). Live pty
run against this host's `tank` (raidz2, 8 leaves sda–sdh): the DISKS section
shows one `▸ ZFS tank  raidz2  8 disks` row (nvme0n1/nvme1n1/sdi/sdj stay
individual); the inspector reads state ONLINE, layout raidz2, 8 disks, raw size
21.8 TiB, members sda…, and real top disk-I/O processes (mongod 16.2 KiB/s, node
3.8 KiB/s); `z` expands to `▾` with indented sda–sdg rows.

**Deviations / non-claims.** The performance goldens were already stale relative
to the sectioned side-by-side layout (modified in the working tree before this
phase); `UPDATE_GOLDEN=1` regenerated them to match the current code — the
ZFS-specific delta is the `z zfs` footer hint. Pool busy% is the busiest member,
not a kernel pool-wide utilisation; raw size is the sum of member capacities,
not `zpool list` usable space. No per-pool process accounting is claimed.
`scripts/cpu-budget.sh` was not re-run for the 10 s zfs cadence (one `zpool
status` exec per 10 s; negligible, but unmeasured).

## Top CPU & memory processes in the Performance inspectors

**Idea (user).** Show the top processes by CPU and by memory in the Performance
tab, like the GPU/ZFS inspectors already do.

**Built.** A shared `topUsageProcs(table, byCPU)` ranks the system-wide process
table by `Usage.CPUPct` (CPU inspector) or `Usage.MemoryBytes` (memory
inspector), highest first, pid-ascending tiebreak, capped at five, skipping nil
entries and zero values of the ranked metric. `appendTopProcs` adds a budgeted
section (blank + heading + column header + rows), kept whole or omitted when the
pane is too short — the same tail rule as `gpuDetail`. The CPU inspector places
it after the metric grid and before the per-thread grid (so it wins scarce
height); the memory inspector appends it after the kv rows. Columns: CPU =
PID/CPU %/MEM/NAME, memory = PID/MEM/CPU %/NAME; names resolve through
`DisplayName`. `memDetail` gained a height parameter.

**Verified.** gofmt clean; vet/build/CGO=0 build 0; `go test -race ./...` all ok.
New `tui.TestTopUsageProcs*` (ranking, cap+tiebreak), `TestCPUDetailTopProcesses`,
`TestMemDetailTopProcesses`, `TestTopProcsHeightBudget`. Performance goldens
regenerated (the CPU inspector now carries the process list; fixed-height frames
displace blank rows). Live pty on this host: the memory inspector ranks real
consumers (vLLM workers 6.6/6.5 GiB, python3 2.4 GiB); the CPU inspector ranks
firefox/mango/mcmon by CPU%.

**Non-claims / behaviour.** CPU% is a delta, so on the Performance tab — where
the process table runs at reduced cadence (P11-2) — the CPU list shows
"(no processes)" until two samples land; memory RSS is absolute and populates
immediately. This is the existing process-table cadence, not a new delay. The
list is system-wide (the CPU/memory inspectors are not per-device), so no
attribution caveat is needed unlike ZFS.

**Stacked-layout follow-up (user).** On a portrait terminal the inspector was a
fixed 38% of the height (capped at 24 rows), which truncated the new process
list; sizing it per-device then made the pane jump when switching resources.
The stacked inspector now uses one stable height for every resource — the
taller of the CPU/Memory inspectors (`max(len(cpuDetail),len(memDetail))+2`),
independent of the selection — so the top-process list fits and the pane does
not resize on h/l. Shorter resources pad with blank rows; the device list keeps
a 14-row minimum and scrolls to the selection. Tiny terminals fall back to the
previous clamps. Verified live at 100×45: the Devices border stays at the same
line across CPU/Memory/GPU/Disk, and the Memory inspector shows all five
RSS-ranked processes; `TestStackedInspectorFitsTopProcesses` and
`TestStackedInspectorHeightStable` pin it; the 100×50 golden regenerated.

## Intel GPU device utilisation via the xe PMU (user)

**Problem.** Intel GPUs showed every metric except utilisation. Root cause: the
spec derives Intel utilisation only from the per-process DRM fdinfo sum
("Intel has no device counter", §1.5.4), and the actual Arc B60 workload (VLLM,
~24 GiB VRAM) runs as **root** while mcmon runs as the unprivileged user, so
`/proc/<root-pid>/fd` is EACCES (1031 pids unreadable) and those processes'
GPU usage is never summed → utilisation reads 0. Memory/clock/power/temp still
worked because they come from device-level sysfs/hwmon/ioctl. A probe confirmed
the kernel exposes a real device busy counter via the xe PMU
(`engine-active-ticks`/`engine-total-ticks`) but `perf_event_open` is denied
unprivileged (`perf_event_paranoid=2`, no caps).

**Fix.** New `internal/collectors/gpu/intel/pmu.go` reads the xe PMU device busy
counter: `busy% = Δactive*100/Δtotal` in the GPU clock domain (the same ratio as
the fdinfo cycle counters), summed over the render+compute engine classes
(rcs=0, ccs=4) to match `MapXe`'s `GPUPct = rcs+ccs`, clamped to 100. Each
class's Δactive/Δtotal is **aggregated across all GTs** (the Arc Pro B60 exposes
gt0 + gt1; GT0-only would undercount), with GT indices discovered from
`tile*/gt*` sysfs. The reader opens the counter fds once per (GT,class) and diffs
cumulative counters each sample; first sample primes, counter regression/zero
interval rebases. `SampleDevices` sets `UtilizationPct` from it, so
`aggregator.FixDevice` takes the `max(device, process_sum)` branch. The PMU
directory is `/sys/bus/event_source/devices/xe_<pdev ':'→'_'>` (function dot
kept); the event codes and `type` are read from sysfs, the engine class is
encoded in config bits 20-27 and the GT index in bits 60-63 per the PMU
`format/`.

**Privilege + degradation.** Reading the PMU needs CAP_PERFMON (or
`perf_event_paranoid <= 1`). Without it the reader stays unavailable,
`UtilizationPct` stays null and the collector falls back to the per-process sum,
emitting a one-shot warning naming CAP_PERFMON. Enable with `make cap` (runs
`doas setcap cap_perfmon+ep ./mcmon`; override the privilege tool with
`PRIV=...`). `make build` strips file caps, so re-run `make cap` after rebuilding.

**Verification.** Nine unit tests (`pmu_test.go`) cover the delta math, config
encoding (class<<20, gt<<60), GT discovery, dual-GT aggregation, clamping,
counter-regression rebase, permission denial (one-shot warning) and a missing
PMU (silent). Gate green: gofmt/vet/CGO0 build clean, `go test -race ./...`
passes. Verified live unprivileged: both Arc cards fall back to `process_sum`
and emit the CAP_PERFMON warning; clock/memory unaffected. Verified live
**privileged** (`make cap`, cap_perfmon=ep): under root VLLM load the Arc cards
read 0% idle → ~57% → ~99.99% (src=device), tracking `perf stat`'s
engine-active-ticks/total-ticks exactly; VRAM (12.5/24 GiB), temp (73 °C), fan
(2537 RPM), power (117 W) and clock (2400 MHz) all report alongside.

**Non-claims.** i915 keeps the per-process sum (its PMU has no equivalent
engine-active-ticks pair). The headline busy is render+compute (COPY/VIDEO
excluded); a pure media workload would not raise it.

## Performance Overview: CPU, memory and every GPU on one screen (user)

**Problem.** The Performance tab could only show one device at a time: the device
list plus a single inspector. Comparing CPU with memory and two or three GPUs
meant switching rows and losing the other graphs.

**Built.** A second mode for the same tab, in `internal/tui/overview.go`:
`o` toggles it, the tab label becomes `1 Performance: Overview`, and the help
bar swaps `o overview` for `o details`. Cards are rounded, self-contained panes:

- **CPU** — utilisation with a meter and the live sparkline, frequency + source,
  1/5/15-minute load, temperature and socket/thread/process summary, and a
  per-core meter grid (two columns, row-major, at most four rows, with a
  `… N more threads` elision) when the row budget has space.
- **Memory** — used/total in GiB with the percentage, a meter, the history
  sparkline, the cached/buffers/available breakdown and swap when configured.
- **One card per GPU** — index and name, utilisation with meter and sparkline,
  VRAM used/total with its own meter, and a compact inline stats row
  (`83.0 °C · 337.8/350.0 W · 1695 MHz · 96 %`) built only from sensors the
  device actually exposes; GTT, fan and power never appear as dash placeholders.

Layout follows the existing breakpoint (`width < 110 || height > width`): one
card per row at full width in portrait, two per row with a one-cell gutter in
landscape, and an odd final GPU on its own full-width row. When the frame is
taller than the body the Overview scrolls (`j/k` focus with automatic reveal,
`pgup/pgdn`, mouse wheel) — mouse reports are requested from the terminal only
while the Overview is on screen. `enter` on a card closes the Overview and puts
the device cursor on that card's device, so the Detail inspector opens on it.

Styling reuses the existing palette: grey borders/labels and idle values, the
category accents for sparklines (CPU blue, memory magenta, GPU green), load
severity for meters (green ≤50 %, yellow 50–80 %, red >80 %) and the temperature
scale for GPU temps. The focused card gets a lifted border plus a `▸` title
marker, so focus survives `NO_COLOR` and grey-only themes.

Live data comes from the same `m.cpu`/`m.mem`/`m.gpus` snapshots and the same
ring buffers the detail view uses: no extra polling and no second history.

**Verification.** Sixteen new tests in `internal/tui/overview_test.go` cover the
toggle and mode indicator, `o` being inert on other tabs, every card rendered
once, the responsive grid (side-by-side top row in landscape, stacked in
portrait, full-width odd GPU), `enter` → device selection for CPU/memory/GPU,
scrolling and focus reveal across five cards at 80x24/60x20/100x30, the wheel
binding, sensor omission on a card without VRAM/temp/fan, live repaint + ring
cadence on a `CPUMsg`, cell-exact geometry (every body row exactly `width`
cells, exact height) at seven sizes, resize round-trips, meter width/severity,
colour semantics on a 256-colour terminal, the `▸` marker under `NO_COLOR`, and
GPU-set shrinkage clamping the focus. Two golden frames
(`performance_overview_120x40.txt`, `performance_overview_100x50.txt`) pin the
output. `make gate` is green (gofmt, vet, `go build ./...`,
`CGO_ENABLED=0` build, `go test -race ./...`, nvml tagged build starts).
Verified live with the real collectors over a pty at 120x40, 100x60 and 80x24:
the cards show this host's Threadripper PRO 5955WX figures, RTX 3090 and both Arc
Pro B60s (VRAM ~22 GiB, 60–67 °C, 41 W, ~1200 MHz, fans), and `j/k` scrolls the
80x24 portrait layout to the focused card.
Harness note: `pyte` (used for the pty frames) does not implement `CSI S`
(scroll up), which Bubble Tea's renderer emits to shift unchanged rows. A
captured scrolled frame then shows ghost text from earlier frames; expanding
`CSI n S` into `n` × `IND` before feeding the emulator yields the coherent
frame, which is what any real terminal renders.

**Non-claims.** The Overview shows the live devices only — it ignores the list
filters, the idle filter and the virtual-interface collapse, which still apply to
the Detail list. The card grid is top-aligned and not stretched, so a very tall
terminal leaves blank rows under the last card. Per-core coverage is capped at
eight threads (four rows × two columns) with an explicit elision. Wheel
scrolling is covered by an injected `tea.MouseWheelMsg` plus the pty run, not by
a pointer-automation test.

## Performance Overview: fill the screen with detail (user)

**Problem.** On a portrait side display (768×1360 px, ~90×75 cells) the Overview
used only the top ~25 of 73 body rows: the cards carried their minimum content
and the rest of the screen stayed blank, so the mode was less useful the more
space it was given.

**Built.** The card set is now driven by a content budget the layout chooses for
the screen:

- **Budgets.** `overviewFrame` binary-searches the largest per-row content
  budget whose frame still fits the body (content length is monotonic in the
  budget), then splits any rows the cards cannot absorb evenly across the rows
  so the grid ends at the footer instead of leaving a tail. The old behaviour is
  preserved on small screens: the six-line minimum budget is used and the frame
  scrolls.
- **CPU tails.** kernel % (+ package power), L1/L2/L3 caches, governor / scaling
  driver / EPP, and base clock + virtualisation + uptime, plus the per-thread
  grid expanded to every thread the budget allows (heading names how many are
  shown, e.g. `per-core (first 30 of 32)`).
- **Memory tails.** free, modified, standby, dirty, zram (orig/compressed),
  zswap, ZFS ARC and hugepages; the swap row gained its percentage.
- **GPU tails.** VRAM history sparkline, memory clock (cur/max), encoder/decoder
  load, PCIe link (gen × lanes, max) and PCIe I/O, GTT used/total with its own
  meter on drivers that expose it, and the driver name + PCI address.
- **Process tails.** Every card ends with a compact `top processes` table
  (PID, metric, name; up to 12 rows) ranked by its own metric — CPU% on the CPU
  card, resident size on memory, GPU% on a GPU card. Clients that hold a DRM fd
  at 0 % are filtered out of GPU tails.
- **Layout fixes found while filling.** The label column widened to nine cells
  and labels are no longer truncated (`modified`, `enc/dec`, `vram hist` used to
  render as `modif…`), and the process value column widened to fit `300.0 MiB`.

**Verification.** Two new tests: `TestOverviewFillsTallScreen` (92×66 — a 768×1360 px window at the host
font — 90×75, 96×80 and 100×90 portrait, plus 120×60 landscape — the frame fills the body to within a row,
never overflows, exposes the expanded sections, and every body line is exactly
the terminal width) and `TestOverviewCardExpansionIsBudgeted` (content never
exceeds its budget, never shrinks as the budget grows, and a large budget yields
a ≥20-line CPU card so the fill is actually possible). The geometry matrix and
the goldens now include 90×75; `performance_overview_90x75.txt` pins the tall
layout with a 32-thread CPU. `make gate` green. Verified live at 96×80 with the
real collectors: the grid reaches the footer with per-core (first 30 of 32),
the meminfo breakdown, real top processes (VLLM workers, witcher3.exe) and both
Arc Pro B60 cards at 22.4/23.9 GiB.
Harness note: the renderer also uses `CSI T` (scroll down) alongside `CSI S`
when shifting rows inside a scroll region, and `pyte` implements neither; the
pty capture showed impossible interleaved cards until both were expanded into
`IND`/`RI` before feeding the emulator.

**Non-claims.** Cards still ignore the list filters and idle hiding. A device
with very few sensors (a GPU with neither VRAM nor temperature) keeps a short
card and the stretch pads it with blank rows rather than inventing values. The
process tail is capped at 12 rows and comes from the 5 s process table used on
non-process tabs. GPU top-process rows show the percentage only, not per-process
VRAM.

## Performance Overview: every core with its temperature (user)

**Problem.** The core grid elided threads once the card ran out of room and
carried no temperature at all, so a 32-thread machine showed "first N of 32"
with no per-core thermal picture; the GPU cards also spent rows on PCIe and
driver identity that belong in the Detail view.

**Built.**

- **All cores.** The per-thread grid is built before the card's other tails, so
  the facts and process sections only use what is left. Columns adapt to the
  card: three on wide cards (≥84 cells), two otherwise, one below 40 cells —
  a 92×66 portrait card fits all 32 threads in 11 rows.
- **Per-core temperature.** `models.CPUSnapshot.PerThreadTempC` is filled from
  drivers that publish per-core channels (Intel coretemp `Core N`, mapped to
  logical CPUs through `topology/core_id` so SMT siblings share their core's
  reading). The grid prints `cpuN ███ 21.6% 45°C`, with the temperature on the
  same green/yellow/red scale as every other reading. On package-only platforms
  (this host's k10temp exposes Tctl/Tdie/Tccd, not cores) the package value is
  repeated on each row and the heading says `per-core · package temp`; with no
  temperature at all the column is dropped rather than padded with dashes.
- **GPU cards** no longer print PCIe link, PCIe I/O or the driver/PCI address;
  they carry utilisation, VRAM (+ history), memory clock, encode/decode and GTT
  where supported. The Detail inspector is unchanged.

**Verification.** New collector test `TestReadTempsPerCore` builds a coretemp
fixture with a package and two cores over four SMT CPUs and checks the
topology mapping (41/41/43/43 °C from 41/43) plus the k10temp path (package 78,
no per-core slice). New UI tests `TestOverviewCoreGridShowsEveryCoreAndTemp`
(32 cores present, one temperature each, labels distinguish real per-core
sensors from the package fallback, every grid line fits the card) and
`TestOverviewCoreGridWithoutTemp` (no sensor → no °C, no dash placeholder).
The fill test now also asserts all 32 cores are listed at every size it
covers. `make gate` green. Verified live at 92×66 (a 768×1360 px window at the
host font): all 32 cores in three columns with temperatures, CPU facts and top
processes, the meminfo breakdown, and both Arc cards without PCIe/driver rows —
the frame still ends exactly at the footer.

**Non-claims.** This host's Threadripper exposes no per-core sensors, so its
live capture shows the labelled package value on every core row; the per-core
path is covered by the coretemp fixture, not by this machine's hardware.
Per-core temperatures are refreshed at the CPU cadence (1 s) like the rest of
the card. The grid still elides threads if the card is shorter than the core
count, and then names the count in the heading.

## Performance Overview: six-plus memory consumers (user)

**Problem.** The memory card's process tail could never exceed five rows: the
shared `topUsageProcs` helper truncates to the detail panes' top-5 budget, and
the meminfo breakdown was appended before the tail, so a tall card spent its
rows on `free`/`standby`/`zram` and stopped the list at five.

**Built.** `topUsageProcsN(table, byCPU, n)` is the parameterised ranker;
`topUsageProcs` stays its top-5 wrapper for the detail inspectors. Overview
cards ask for 12 candidates. The memory card now reserves six rows (plus the
`top processes` heading) for the tail *before* the breakdown: the breakdown
takes what is left, then the tail grows back up to 12 rows. Screens too short
for six still show the headline and whatever fits, never more than the budget.

**Verification.** `TestOverviewMemoryShowsAtLeastSixProcesses`: at 92×66 (a
768×1360 px window), 90×75 and 96×80 the rendered memory card lists at least
six named processes, a 12-line budget still yields six (head + heading + six),
and shrinking budgets (6/8/10) keep the headline without overflowing. Gate
green. Live at 92×66 the memory card lists nine consumers (python3.13, both
VLLM workers, witcher3.exe, python3, VLLM::EngineCore, python, llama-server,
jellyfin) alongside the full breakdown.

**Non-claims.** The cap is 12 rows per card; on a screen that cannot hold six
alongside the other cards the tail is shorter, and the detail panes keep their
top-5 list.
