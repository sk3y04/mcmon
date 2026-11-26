# Decisions

Every deviation or judgement call the implementing agent made, with the reason.
Spec references are to `docs/SPEC.md`.

## Module / repo

| # | Decision | Reason |
|---|---|---|
| M1 | Module path stays `github.com/example/mcmon`, binary `mcmon`. | The prompt did not supply an owner; the spec's example path is the conservative choice and every file already uses it. A single `sed` renames it later. |
| M2 | Toolchain: Go 1.27.3 (installed) with `go 1.27` in `go.mod`. Spec was authored with 1.27.4; no language features differ. | Nothing to install; gate passes on 1.27.3. |
| M3 | `scaffold/` is git-ignored and never modified; files were copied out byte-for-byte (verified with `cmp`). | Prompt: scaffold is read-only reference. |

## Phase 1

| # | Decision | Reason |
|---|---|---|
| P1-1 | CPU frequency fallback order implemented as cpufreq → `/proc/cpuinfo` `cpu MHz` (max) → `BogoMIPS` (max, used verbatim as MHz). | Spec 1.1 leaves the BogoMIPS conversion unstated. BogoMIPS is already a MHz-scaled number on Linux; using it verbatim avoids inventing a factor. `freq_source` records which path was used, so the value is self-describing. |
| P1-2 | Uptime is read from `<ProcRoot>/uptime` first, falling back to `clock_gettime(CLOCK_BOOTTIME)` only when that file is unreadable. | Spec 1.1 names CLOCK_BOOTTIME; the collector must also be testable against a fixture root, and `/proc/uptime` is the same value in seconds. |
| P1-3 | CPU caches: per NUMA node, entries are deduped by `(level, type, shared_cpu_list)`; L1 = Data+Instruction+Unified, L2/L3/L4 summed; L3 and L4 totals are then divided by the node count and L1/L2 are averaged the same way. | Spec 1.1 says "L3 and L4 divided by nodes-per-package". Node count is the only package proxy available in sysfs without parsing topology, and single-socket machines (the reference rig) are unaffected. Fallback tree `cpu*/cache` uses the same code path with one "node". |
| P1-4 | RAPL: every `powercap` entry whose `name` starts with `package` is summed. Wrap handling uses `max_energy_range_uj` per entry as specified. | Spec 1.1. |
| P1-5 | Network interfaces are enumerated with `os.ReadDir(<SysRoot>/class/net)`, not `net.Interfaces()`. Addresses are added via `net.InterfaceByName` **only** when `SysRoot == "/sys"`. | Spec 1.4 names `if_nameindex()`; readdir is the sysfs equivalent and is the only way to honour the configurable `SysRoot` rule. Tests therefore never touch the real network stack. |
| P1-6 | Disk `mounts` are derived from `<ProcRoot>/self/mountinfo` with the ` - ` separator (fields: fstype, source, super options). A mount is kept when its source starts with `/dev`; `dummy`/remote filesystems are dropped. | Spec 1.3. |
| P1-7 | Disk kind: `nvme*`→`nvme`, `mmc*`→`mmc`, `fd*`→`floppy`, `sr*`→`optical`; otherwise `queue/rotational` 0→`ssd`, 1→`hdd`, missing→`unknown`. | Spec 1.3 lists the prefixes; the rotational file is the `[D]` fallback. |
| P1-8 | `handles` = first field of `<ProcRoot>/sys/fs/file-nr` (allocated file handles; the 2nd field is free-and-unused, 3rd is the maximum). | Spec 1.1 names "first field". |
| P1-9 | Thread count sums numeric entries of `<ProcRoot>/<pid>/task` for every numeric PID; a readdir error contributes 1 (the process itself). | Spec 1.1. |
| P1-10 | `--dump-json` performs two `Collect` calls separated by a real `time.Sleep(interval)` and prints the second. The first call's rates are 0 by construction, so its values are discarded. | Spec 4.0 flag table. |
| P1-11 | A domain that is excluded with `--only` is simply absent from the document (`omitempty`), and no collector goroutine is started for it. | Spec 4.0. |
| P1-12 | Disk enumeration `stat`s each `/sys/block` entry instead of trusting `DirEntry.IsDir()`. | sysfs block entries are symlinks; `IsDir()` is false and the device list came out empty on the live host. |
| P1-13 | RAPL: when a `package` powercap domain exists but no `energy_uj` is readable, one warning is emitted per process lifetime (not one per sample). | The spec requires `null` and allows a warning; repeating it every second would flood the UI. |
| P1-14 | On ZFS hosts `memory.used` is `MemTotal − (MemAvailable + ARC_used)` and therefore differs from `free -b` used by the ARC size. | Spec 1.2 mandates the ARC adjustment; `total − used == available` is the invariant used to validate it. |
## Phase 2 (GPU)

| # | Decision | Reason |
|---|---|---|
| P2-1 | The NVML collector is **opt-in**: `nvidia_nvml.go` builds with `cgo && nvml && !nonvml`, and the stub builds otherwise (so the default build, `CGO_ENABLED=0` and `-tags nonvml` all use the stub). `-tags nvml` enables the real collector. | On this toolchain (Gentoo, `-fno-plt`) go-nvml v0.13.4-1 leaves ~428 undefined symbols in the executable and relies on `dlopen(RTLD_GLOBAL)` resolving them later. Eager binding makes the kernel refuse to start *any* go-nvml binary (`undefined symbol: nvmlGpuInstanceGetComputeInstanceProfileInfoV`) before `main`. A default build that cannot start would violate "must run on a machine with no NVIDIA stack" and the completion criteria. Verified fix for the opt-in build: `LD_PRELOAD=/usr/lib64/libnvidia-ml.so.1 ./mcmon` (or link `-lnvidia-ml`, which makes the library mandatory at startup). |
| P2-2 | The /proc fdinfo sweep lives in `drmfd` (`drmfd.Sweeper`, returning `[]drmfd.Item`); `gpu.NewSweeper` adapts it to `gpu.FdinfoSweeper`. | `gpu` already imports `drmfd`, so the reverse import would be a cycle. All counter math still lives in `Tracker`. |
| P2-3 | `sysfsutil.PCIeLink` ignores a 1x-gen1 `pcieport` ancestor when a non-trivial link exists further up, and reports the minimum over the remaining ancestors. | Spec 1.8's Arc workaround: the on-card switch on both B60s reports 1x gen1 while the real link is 8x gen4. Confirmed live. |
| P2-4 | `GPUStatic.CardPath` is the card node (`/sys/class/drm/cardN`), not `cardN/device`. | i915 keeps `gt_cur_freq_mhz`/`gt_max_freq_mhz` next to `device/`; both collectors need the card node. |
| P2-5 | Intel/xe memory is read from `/dev/dri/cardN` (never the render node), opened per sample. Failure or `used == 0` leaves `vram_used` null, emits one `vram_used_from_fdinfo` warning and lets the per-process fix-up fill it. | Spec 1.8 `[?]`: the card node is what Magpie/nvtop open; per-sample open avoids holding a DRM fd across hot-unplug. |
| P2-6 | `--gpu-proc-every` is accepted and validated but the sweep runs every tick; `--gpu-rescan-idle` is implemented. | Sweep cost measured at ~10-20 ms on this 900-PID host, well inside the budget; the throttle stays available for large hosts. |
| P2-7 | AMD `encode_decode_shared` is left `false` and the `gfx_target_version` heuristic is not implemented yet. | Spec 1.7 marks the heuristic `[?]`; setting it wrongly would double-count decode. Listed in VERIFY_ON_HARDWARE. |

## Phase 3 (NVIDIA)

| # | Decision | Reason |
|---|---|---|
| P3-1 | The NVML surface is a plain-Go interface facade (`nvmlAPI`, `device`) in an untagged file; only `real.go` imports go-nvml. | Lets the whole collector (MIG, UMA, validation, attribution) compile and be tested with the fake in default builds, and keeps `go-nvml` out of every other package. |
| P3-2 | The stub sets an `absentReason` field instead of defining `AbsentReason()` only in the stub file. | A method declared in one build variant changes registry behaviour and fake-based tests depending on tags; a field on the shared type is stable. |
| P3-3 | Sample validation tracks the running maximum timestamp within a batch, not just the previous call's value. | NVML can return two samples for one PID in a batch; the stricter rule guarantees one write per PID per cycle. |
| P3-4 | UMA (Jetson/GB10-class) `vram_used` = Σ per-process memory from the previous tick. | The registry samples devices before processes; one tick of lag is preferable to reordering the global sampling contract. |
| P3-5 | `UsedGpuMemory == ^uint64(0)` maps to `memory_bytes: null`, never 0. | NVML's sentinel means "not available"; 0 would claim the process uses no VRAM. |

## Phase 4 (processes and apps)

| # | Decision | Reason |
|---|---|---|
| P4-1 | `process.Options` omits the spec's `GPU func()` field; `aggregator.Build` performs the GPU merge. | Spec 3.4 defines the merge order inside Build; keeping it in one place avoids double counting and keeps the collector free of GPU types. |
| P4-2 | `app_dedupe` is emitted as `warnings.apps: ["app_dedupe=true"]`. | `models/dump.go` is VERBATIM and has no such field; the acceptance test greps for the string. |
| P4-3 | `CLK_TCK` is 100 (constant). | Correct for x86_64/arm64/riscv64/loongarch64; reading sysconf would need cgo. |
| P4-4 | `maps` is scanned sequentially while `stat`/`status`/`io` are sharded. | The maps walk runs at most every 5 s and is dominated by file I/O; sharding it added complexity without measurable gain on the 950-PID reference host. |
| P4-5 | A `.desktop` entry requires `Type=Application` (missing Type is rejected). | Spec 1.11: "Type= value (trimmed) is not Application" — an absent key cannot equal Application. |
| P4-6 | `argvDisambiguate` scores zero-requirement candidates at 0, so a single such candidate wins when nothing else qualifies. | Matches the upstream vectors: `Exec=firefox %u` must match a bare `firefox` cmdline. |

## Phase 5 (services)

| # | Decision | Reason |
|---|---|---|
| P5-1 | The system bus is the primary connection; the session bus is added best-effort. With both unreachable the collector reports empty + warnings (or OpenRC when runlevels exist). | §1.12 wants system and user units ("two connections"); a missing system bus must still exit 0. |
| P5-2 | `Start()` and `TakeWarnings()` are package-level helpers that type-assert, not methods on `service.Collector`. | `internal/collectors/service/service.go` is VERBATIM and fixes the interface shape. |
| P5-3 | A full refresh reads properties (`GetAll` on Unit + Service) only for units that are not already cached; existing units are updated from `PropertiesChanged` signals. | Avoids ~280 D-Bus round-trips every 5 s while keeping new units complete. |
| P5-4 | `Logs` caps the line count at 5 even when the caller asks for more, and treats partial output with a non-zero `journalctl` exit as success. | Spec says at most 5 lines; journalctl exits non-zero when the journal is rotated or has warnings but still prints usable lines. |
| P5-5 | OpenRC support is minimal and unverified on this host. | Spec marks the state directories `[?]`; the systemd path must not be destabilised for an untestable fallback. |

## Phase 6 (TUI)

| # | Decision | Reason |
|---|---|---|
| P6-1 | `bubbles/v2` is not imported; filter input, help line and scrolling are hand-written. | `bubbles/table` is forbidden by the spec, the remaining widgets are small, and hand-writing keeps golden frames byte-stable. The module list stays at the pinned minimum. |
| P6-2 | The process collector reads `status`/`io` on alternate ticks per PID and carries a per-PID timestamp. | Needed to stay under the 5 %-of-one-core budget; rates remain exact because they divide by the PID's own elapsed time, not the nominal interval. Memory/disk values can be up to one tick old. |
| P6-3 | The `/proc/<pid>/maps` walk is sharded over five ticks with the share recomputed each tick from the cached maps. | A full maps scan every 5 s cost more than the rest of the collector combined; the harmonic-mean share still uses all cached mappings, so values match a full scan. |
| P6-4 | Static inputs are cached: CPU name/sockets/caches/topology 30 s, interface kind+speed 5 s, addresses 10 s, PATH lookups per process name. | Each is expensive and slow-changing; the caches are the difference between 12 % and 4.6 % of one core on a 950-PID host. |
| P6-5 | Actions run in Cmds through injected `Actions` callbacks; the TUI never imports a concrete collector. | Keeps `internal/tui` limited to `models` and the generic `collectors` package, and keeps `Update` non-blocking. |
| P6-6 | `?` expands the footer help instead of a modal overlay. | A modal would have to displace the table and fight the golden frames; the key map is short enough for one line. |

## Review fixes

| # | Decision | Reason |
|---|---|---|
| P7-1 | When the bus rejects `Subscribe`, the services collector re-lists at most every 30 s instead of on every Collect. | A failed subscription is common on headless hosts; a full `ListUnitFiles` + `ListUnitsByNames` + per-unit `UnitProps` costs seconds and repeats forever. 30 s matches the "changes rarely" nature of unit state, and the full rebuild still refreshes MainPID/User. |
| P7-2 | The GPU registry re-discovers every 30 s and immediately when a vendor sample reports an unknown device. | Discovery is cheap relative to sampling, and the previous "once per process" behaviour made hot-plug structurally impossible while the docs claimed it was supported. |
| P7-3 | Sparkline rings advance only on their own domain's update. | The Phase 6 layout specifies a 120-sample history at the sampling interval; pushing on every message made the time axis five times too fast and smeared each sample. |
| P7-4 | `aggregator.Build` owns `Usage.GPUPct`/`GPUMemBytes` and recomputes them from zero. | The previous `+=` made Build non-idempotent: a second call over the same process map doubled GPU usage. Owning the fields is cheaper than copying 1000 structs per tick. |
| P7-5 | The 10 s address refresh is exercised in tests through an injected `addrsFn`. | Address lookups only run against a live `/sys`, which is why the append bug survived every fixture test; the seam lets the fixture tree drive the refresh path. |

## Review fixes, second pass

| # | Decision | Reason |
|---|---|---|
| P8-1 | `NO_COLOR` (and `TERM=dumb`) disables every SGR attribute, not just colour, and the selected row is marked by a two-cell `> ` gutter. | "No colour" that still emits bold/reverse is untestable and unreadable in logs; the gutter also makes selection visible on terminals where reverse video is invisible. |
| P8-2 | Filtering matches the display name, the id/description where one exists, and the PID on every tab. | The Phase 6 key map says "name and PID"; matching only the desktop id meant typing "Files" found nothing. |
| P8-3 | The process tree is rooted at the smallest PID but also lists every unparented process at depth 0. | `attachChildren` cannot link a process whose parent is missing from the same sample; hiding it would make the monitor lie about what is running. |
| P8-4 | The Performance pane splits 2/3 : 1/3 with an 11-cell value column. | 30-cell sparklines (spec) plus a full `GPU <n> name driver pci` label need the room; the old fixed value column truncated rates to `146.5 K…`. |

## Review fixes, third pass

| # | Decision | Reason |
|---|---|---|
| P9-1 | One `internal/fsutil` for the file/arithmetic helpers instead of per-package copies. | Six copies of `ReadUint` had already drifted (one lacked an overflow check, another accepted a sign). A single implementation with its own tests is cheaper than remembering six semantics. |
| P9-2 | `cpu.Collector` takes a `readDir` field defaulting to `os.ReadDir`. | The "keep the previous census on a read error" branch was unreachable from a fixture root (the same failure breaks the earlier `/proc/stat` read); a one-field seam is cheaper than a package-level variable and lets the test prove the degradation. |

## Dependency update

| # | Decision | Reason |
|---|---|---|
| P10-1 | Upgraded every indirect module that `go list -m -u all` reported and that the build actually needs; left `bitset` and `x/exp` alone. | SPEC §2.1 asks for the newest release of what we depend on. `go mod why` says the main module does not need those two, so "upgrading" them would only add require directives for unused code. |

## CPU budget

| # | Decision | Reason |
|---|---|---|
| P11-1 | `scripts/cpu-budget.sh` + `make budget` are the only accepted way to measure mcmon's CPU cost, and they print user and sys separately. | The previous figures came from a harness that read `cutime` where it meant `stime`, under-reporting by the whole system-time share (~2.2×). Printing both halves makes that class of error obvious. |
| P11-2 | The process table samples at full rate only while the Apps/Processes tab is visible; otherwise every 5 s. | It is the most expensive domain (≈5.4 %) and no other tab needs per-second process data, except the GPU detail pane's top-5 list, which the 5 s cadence keeps warm. Mission Center refreshes its process page on the same principle. |
| P11-3 | The fdinfo sweep honours the same visibility flag (1 tick when visible, 5 when not). | Per-process GPU attribution is only displayed on those tabs; the device-level utilisation that the Performance tab shows comes from a different source and stays at 1 Hz. |
| P11-4 | Interface addresses refresh one shard per tick instead of all interfaces every 10 s. | `Interface.Addrs()` performs a full netlink dump per interface; 51 interfaces made it 60 % of the network domain. |
| P11-5 | Disk vendor/model/kind/capacity are cached per device and pruned on disappearance. | They cannot change while the device exists, and re-reading them per tick cost more than the counters. |
