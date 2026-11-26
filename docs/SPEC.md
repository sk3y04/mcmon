# Mission Center / Magpie Telemetry Core → Go TUI System Monitor: Implementation Specification

Target consumer: autonomous coding agent. Style: normative, deterministic. Every rule marked `[V]` was read directly in source or kernel docs at the pinned revision; every rule marked `[D]` is a deliberate deviation or Go-specific decision made for the port; `[?]` is an open item to verify on real hardware.

Normative keywords: MUST, MUST NOT, SHOULD, MAY.

## Contents and how to use this document

| Section | Content | Use |
|---|---|---|
| 0 | Provenance, pinned revisions, global numeric rules | read first |
| 1 | Source Telemetry Map: metric → Magpie/Mission Center source → Linux interface → formula → edge cases (1.1 CPU … 1.12 Services, 1.13 deviations) | the normative behaviour |
| 2 | Go architecture, dependency pins, repo tree, GPU plugin design, privilege model | decisions |
| 3 | Go structs, interfaces, runner, registry, concurrency model (compile-verified code) | create verbatim |
| 4 | Six phases with files, fixtures, acceptance criteria, edge cases, verification commands, copy-paste agent prompts | execution order |
| 5 | Licensing and clean-room note | constraints |
| App. A–E | Reference code, fdinfo fixtures with expected numbers, extra test vectors, open items, sources | verbatim files and tests |

Order of work: Phase 1 → 6, each gated by `gofmt`, `go vet`, `go build` (with and without CGO), `go test -race`. A companion archive `mcmon_reference_scaffold.tar.gz` contains every Appendix A file in its final path, so the agent can unpack it instead of re-typing code.

Tags: `[V]` verified in source/kernel docs; `[D]` deliberate deviation; `[?]` unverified, see Appendix D.

## 0. Provenance and Conventions

### 0.1 Pinned upstream revisions (analysed)

| Project | URL | Revision | License |
|---|---|---|---|
| Mission Center (GTK client) | https://gitlab.com/mission-center-devs/mission-center | f8f5b394ee65e5197e8d04d88de1748759cf2a02 | GPL-3.0-or-later |
| Magpie (`gng` repo, v1.2.0) | https://gitlab.com/mission-center-devs/gng | b5339d326cd4a6787db2859a26ec5a110faa83b6 | GPL-3.0-or-later (per-file SPDX headers) |
| app-rummage (nested submodule `platform-linux/crates/app-rummage`) | https://gitlab.com/mission-center-devs/app-detection | 26b93b8c6f0de6912f0a17022f7ece76bad87612 | MIT |
| nvtop (vendored, patched by Magpie) | https://github.com/Syllo/nvtop (tarball pinned at 71094a9f7dfbfe7cbe9faebfdf055e580a034283) | 12 Magpie patches in `gng/platform-linux/3rdparty/nvtop/patches/` | GPL-3.0 |

Paths in the tables below are relative to `gng` @ b5339d3 unless prefixed `mc:` (Mission Center), `rummage:` (app-detection) or `nvtop:` (`src/` of the nvtop tarball). Browse base: `https://gitlab.com/mission-center-devs/gng/-/blob/b5339d326cd4a6787db2859a26ec5a110faa83b6/<path>`.

### 0.2 Kernel documentation used for verification

- DRM fdinfo common keys: https://docs.kernel.org/gpu/drm-usage-stats.html
- Xe fdinfo: https://docs.kernel.org/gpu/xe/xe-drm-usage-stats.html and source `drivers/gpu/drm/xe/xe_drm_client.c` (https://github.com/torvalds/linux/blob/master/drivers/gpu/drm/xe/xe_drm_client.c)
- i915 fdinfo: https://docs.kernel.org/gpu/i915.html
- Xe hwmon ABI: https://github.com/torvalds/linux/blob/master/Documentation/ABI/testing/sysfs-driver-intel-xe-hwmon
- amdgpu hwmon / power: https://docs.kernel.org/gpu/amdgpu/thermal.html ; amdgpu misc sysfs: https://docs.kernel.org/gpu/amdgpu/driver-misc.html ; amdgpu fdinfo source: https://github.com/torvalds/linux/blob/master/drivers/gpu/drm/amd/amdgpu/amdgpu_fdinfo.c
- NVML Go bindings: https://github.com/NVIDIA/go-nvml

### 0.3 Architecture of the original (what is being replicated)

1. Magpie is a daemon (root `src/`) serving protobuf (proto2, package `magpie.*`, files in `types/src/*.proto`) over nng IPC. `[V]`
2. Refresh is pull-driven: each IPC request returns the cached snapshot and then triggers an async refresh (guarded by an AtomicBool, 4-thread rayon pool). Therefore all rates are deltas between consecutive requests. Mission Center polls every 1.0 s (`BASE_INTERVAL`=1.0, `INTERVAL_STEP`=0.05; `mc:src/application.rs`, `mc:src/magpie_client/mod.rs`). `[V]`
3. Process refresh order: processes first, then apps (apps are derived from the process list). Per-process GPU merge happens inside process refresh. `[V]`
4. **Go port decision `[D]`:** no IPC. One in-process collector goroutine per domain, each driven by its own ticker, publishing immutable snapshots. Rates use the monotonic time delta between the two samples actually taken (never the nominal interval).

### 0.4 Global numeric rules (apply to every collector)

- All counter deltas MUST be computed with saturating subtraction (`d = cur >= prev ? cur - prev : 0`). `[V]` (Magpie uses `saturating_sub` throughout).
- All divisions by an elapsed time or a total delta MUST guard against zero (return 0, never NaN/Inf). `[D]` (Magpie CPU code can produce NaN when total delta is 0.)
- The first sample after start (or after a counter-key first appears) yields rate 0 / "no data", never a spurious spike. `[V]`
- Time base: `time.Now()` monotonic reading taken immediately before the first read of a domain's sample; store per-domain `lastSampleAt`.
- Percent values are stored as `float64` in range [0,100] unless stated; display layer rounds. `[D]` (nvtop rounds to integers; the tolerance for parity tests is ±1 percentage point.)
- Any unreadable file (EACCES, ENOENT, EIO, parse error) MUST degrade to "field absent" (`nil`/`Valid=false`), MUST NOT abort the snapshot, and SHOULD increment a per-collector `Warnings` counter (surfaced in `--dump-json` under `warnings`).

---

## 1. Source Telemetry Map (Magpie Rust/C → Linux Kernel/OS Interfaces)

### 1.1 CPU

| Metric | Source (file) | Linux interface | Formula / rule | Edge cases |
|---|---|---|---|---|
| Overall + per-thread utilization, kernel % | `platform-linux/src/cpu/ticks.rs` `[V]` | `/proc/stat`: line `cpu ` (total), lines `cpuN` | Fields by index after the label (idx0): 1 user, 2 nice, 3 system, 4 idle, 5 iowait, 6 irq, 7 softirq, 8 steal, 9 guest, 10 guest_nice. IGNORE={0,9,10} (guest times are already inside user/nice). IDLE={4,5}. KERNEL={3,6,7}. USED = remaining = user+nice+steal. Per line, with Δ = saturating delta vs previous sample: `total = Δused+Δkernel+Δidle`; `util% = (Δused+Δkernel)/total×100`; `kernel% = Δkernel/total×100`. | `total==0` → 0 (guard NaN). Logical CPU count = number of `cpuN` lines. Hot-plugged CPUs: key per-thread history by CPU index; new index → first sample 0. iowait counted as idle (deliberate). |
| Frequency (current) | `cpu/cpufreq.rs` `[V]` | max over `/sys/devices/system/cpu/cpufreq/policy*/scaling_cur_freq` (kHz) | `MHz = max(kHz)/1000` | Fallback `/proc/cpuinfo` max `cpu MHz`; then `BogoMIPS` (flag source as `bogomips`). |
| Frequency driver/governor/EPP | `cpu/cpufreq.rs` `[V]` | `cpu0/cpufreq/scaling_driver`, `scaling_governor`, `energy_performance_preference` | Verbatim strings | Absent on VMs. |
| Base frequency | `cpu/cpu.rs` `[V]` | `cpu0/cpufreq/base_frequency`, else `bios_limit`, else `cpu0/acpi_cppc/nominal_freq`×1000 (kHz) | First present, kHz→MHz | Absent → nil. |
| Name | `cpu/cpu.rs` `[V]` | `/proc/cpuinfo` `model name` | Replace `(R)`→`®`, `(TM)`→`™` | |
| Sockets | `cpu/cpu.rs` `[V]` | count of distinct `/sys/devices/system/cpu/cpu*/topology/physical_package_id` | | |
| Virtualization | `cpu/cpu.rs`, `cpu/virt.rs` `[V]` | `/proc/cpuinfo` flags: `vmx`→"Intel VT-x", `svm`→"AMD-V"; `/dev/kvm` exists → prefix "KVM / "; `/proc/xen/capabilities` for Xen; VM detection via systemd-detect-virt D-Bus | `[D]` Go: derive "is VM" from `hypervisor` flag in `/proc/cpuinfo` (no D-Bus). | |
| Caches L1d/L1i/L2/L3/L4 | `cpu/cache.rs` `[V]` | `/sys/devices/system/node/node*/cpu*/cache/index*/{level,type,size,shared_cpu_list}` | Per NUMA node: sum sizes of distinct caches (dedupe by `shared_cpu_list`). L1 total = Data+Instruction; `type` ∈ {Data,Instruction,Unified}. Sizes in KiB → ×1024. L3 and L4 divided by nodes-per-package. | No `node` dir → fall back to `/sys/devices/system/cpu/cpu*/cache`. |
| Temperature | `cpu/cpu.rs` `[V]` | first `/sys/class/hwmon/hwmon*` whose `name` ∈ {k10temp, coretemp, zenpower}; `temp1_input` (milli-°C) | `/1000` | Threadripper PRO (k10temp): `temp1_input` is Tctl; also read `temp*_label` Tccd* optionally `[D]`. |
| Package power (RAPL) | `cpu/power_draw.rs` `[V]` | powercap entry whose `name` starts with `package`: `energy_uj`, `max_energy_range_uj` | `diff = cur>=last ? cur-last : (max-last)+cur`; `W = diff/(elapsed_s×1e6)` | Missing/EACCES (energy_uj is root-only on many kernels) → nil. |
| Process / thread / handle counts, uptime | `cpu/system.rs` `[V]` | numeric dirs in `/proc`; sum of numeric entries in `/proc/<pid>/task`; first field of `/proc/sys/fs/file-nr`; `clock_gettime(CLOCK_BOOTTIME)` | | Thread count: for performance read `Threads:` from `/proc/<pid>/status` is acceptable `[D]` only if already read. |
| Load average | not in Magpie CPU struct `[V]` | `/proc/loadavg` | `[D]` extension, fields 1–3 | |

### 1.2 Memory / Swap

Source: `platform-linux/src/memory.rs` (server) and `mc:src/performance_page/widgets/mem_composition_widget.rs` (client composition formulas). `[V]`

| Metric | Interface | Formula |
|---|---|---|
| Raw fields | `/proc/meminfo` | every value in kB → bytes ×1024. `HugePages_*` are raw page counts (not kB). Aliases: `Zswap`/`ZSwap`, `Zswapped`/`ZSwapTotal`. |
| Used | derived | `avail = MemAvailable; if avail > MemTotal { avail = MemFree }`; `used = MemTotal − avail` (procps logic). |
| Modified | derived | `min(Dirty, MemTotal − used)` |
| Standby/cached | derived | `standby = saturating(MemTotal − MemFree − used − modified)` |
| Free | `/proc/meminfo` | `MemFree` |
| Swap used | derived | `SwapTotal − SwapFree` |
| zram | `/sys/block/zram*/mm_stat` | sum fields 0 (orig), 1 (compr), 2 (mem_used) across devices |
| Compression stats | derived | show only if `(Zswapped + zram_orig) ≥ 1 MiB`; `compressed = Zswap + zram_compr`; `savings = original − compressed` |
| ZFS ARC | `/proc/spl/kstat/zfs/arcstats` fields `size`, `c_min` | `arc_used = size − c_min` (saturating) is ADDED to `MemFree` and `MemAvailable` before the formulas above. |
| DIMM slots/speed (optional) | `udevadm info -q property -p /sys/devices/virtual/dmi/id` | keys `MEMORY_DEVICE_n_*`; speed = `CONFIGURED_SPEED_MTS`, else `SPEED_MTS`. `[D]` Out of scope for v1 (requires udevadm). |

### 1.3 Disk I/O

Source: `platform-linux/src/disks/{mod,stats,manager,disk_wrapper,util}.rs` `[V]`

| Metric | Interface | Formula / rule |
|---|---|---|
| Enumeration | `/sys/block/*` | Ignore a device if its name prefix (first 2..=min(len,4) characters) ∈ {`loop`,`ram`,`zram`,`fd`,`md`,`dm`,`zd`}. |
| Counters | `/sys/block/<id>/stat` (space-separated, 0-based) | idx0 read_ios, 2 read_sectors, 3 read_ticks_ms, 4 write_ios, 6 write_sectors, 7 write_ticks_ms, 9 io_ticks_ms, 11 discard_ios, 14 discard_ticks_ms, 15 flush_ios, 16 flush_ticks_ms. |
| Busy % | derived | `min(100, Δio_ticks_ms / (elapsed_s × 10))` (ms per second /10 = percent). |
| Read/Write B/s | derived | `Δsectors × 512 / elapsed_s` (sector unit is always 512 B in `/sys/block/*/stat`). |
| Response time (ms) | derived | `(Δread_ticks+Δwrite_ticks+Δdiscard_ticks+Δflush_ticks) / (Δread_ios+Δwrite_ios+Δdiscard_ios+Δflush_ios)`; 0 if denominator 0. |
| Totals | derived | `sectors×512` |
| Model | `device/vendor` + `device/model` (trimmed) | NVMe: `/sys/block/nvme0n1/device/model`. |
| Kind | name prefix | `nvme`, `mmc` (`/sys/class/mmc_host/mmc<N>/mmc<N>*/type`), `fd`, `sr`; else rotational → `/sys/block/<id>/queue/rotational` `[D]` (Magpie uses udisks2 D-Bus rotation rate/media). |
| Capacity | `/sys/block/<id>/size` ×512 | `[D]` |
| Mounts | `/proc/self/mountinfo` | Keep sources starting `/dev`; drop dummy and remote fs. |
| SMART / udisks2 | D-Bus | `[D]` out of scope. |
| Summary row (client) | `mc:src/performance_page/disk.rs` | when several disks exist, summary busy % = aggregate of per-disk busy for disks with capacity > 0. |

### 1.4 Network I/O

Source: `platform-linux/src/network/{mod,stats,interface_iter,network_wrapper,network_manager,wireless,ip,device_name,temperature,util}.rs` `[V]`

| Metric | Interface | Formula / rule |
|---|---|---|
| Enumeration | `if_nameindex()` ⇒ Go `net.Interfaces()` | Skip names starting `lo`. |
| Counters | `/sys/class/net/<if>/statistics/{rx_bytes,tx_bytes}` | `rate = (cur − prev)/elapsed_s`; if `prev > cur` (reset/wrap) treat prev=cur → 0. First sample 0. |
| Link speed | `/sys/class/net/<if>/speed` (Mbit/s; may be `-1` or unreadable) | `bytes/s = speed×1_000_000/8`. |
| Kind | NetworkManager D-Bus `DeviceType`, else name prefix | `bn`→Bluetooth; `br`,`virbr`→Bridge; `docker`→Docker; `eth`,`en`→Wired; `ib`→InfiniBand; `mp`→Multipass; `veth`→Virtual; `vpn`,`wg`→VPN; `wl`,`ww`→Wireless; `mlan` with a `wireless` subdir→Wireless; TUN/TAP via `/sys/class/net/<if>/tun_flags`. `[D]` Go: prefix + sysfs only (no NetworkManager dependency; Magpie's network cache requires NetworkManager on the bus, a limitation to avoid). |
| IPv4/IPv6, SSID, signal, device model | `ip.rs`, `wireless.rs`, `device_name.rs` | `[D]` IPs via `net.Interface.Addrs()`; wireless via `/proc/net/wireless` optional. |
| Per-process network | `processes/manager.rs` | Magpie spawns `nethogs -v 2 -C` in a pty and regex-parses it (root only). `[D]` OUT OF SCOPE; column MUST be absent in the Go TUI. |

### 1.5 GPU — common layer (all vendors)

Source: `platform-linux/src/gpus/{mod,drm,util,nvtop}.rs`, `types/src/gpus.proto`, vendored `nvtop:extract_gpuinfo.c`, `nvtop:extract_processinfo_fdinfo.c`. `[V]`

**1.5.1 Magpie control flow**

1. Initialise nvtop vendors: intel, amdgpu, nvidia, v3d, msm, panfrost, panthor (Go port: intel, amd, nvidia only).
2. `GpuCache::refresh()` in this order: (a) refresh dynamic info per device, (b) every 3rd refresh (`proc_refresh_counter` starts at 2, cycles mod 3) run the per-process fdinfo/NVML sweep, (c) compute per-process utilisation, (d) `gpuinfo_fix_dynamic_info_from_process_info` (device-level fix-ups from per-process data).
3. Go port `[D]`: dynamic info every tick (1 s). Per-process sweep every tick by default; MAY be throttled to every Nth tick via `--gpu-proc-every N` (default 1, recommended 2 when more than 400 PIDs are visible). Per-process percentages remain correct under throttling because the baseline timestamp is stored per cache entry.

**1.5.2 Identity & DRM mapping (`gpus/drm.rs`)**

- GPU `id` = PCI address string `DDDD:BB:DD.F` (lower-case). `vendor_id`/`device_id` from `PCI_ID=VVVV:DDDD` line in `/sys/class/drm/card<N>/device/uevent` (hex).
- Enumerate `/sys/class/drm/card<N>` where name matches `^card[0-9]+$` (skip connectors like `card0-DP-1`). `sysfsDevice = EvalSymlinks(card/device)`. Record PCI slot (basename), driver (`basename(readlink(device/driver))`), `dev` (major:minor) and the render node `device/drm/renderD*`.
- A GPU without a DRM card (NVIDIA without `nvidia-drm.modeset`) MUST still be listed; fall back to `/sys/bus/pci/devices/<pdev>`.
- Match nvtop/NVML devices to DRM entries by PCI address case-insensitively.
- Shared memory (GTT): `/sys/class/drm/card<N>/device/mem_info_gtt_total` and `mem_info_gtt_used` (bytes; amdgpu only).
- PCIe link fallback files (under `device/`): `current_link_speed`, `max_link_speed`, `current_link_width`, `max_link_width`. Speed string → gen: "2.5 GT/s"→1, "5.0 GT/s"→2, "8.0 GT/s"→3, "16.0 GT/s"→4, "32.0 GT/s"→5, "64.0 GT/s"→6. If `max_gen < cur_gen` or `max_width < cur_width`, DISCARD BOTH maxima (broken reporting on bridges).
- GL/Vulkan version strings (forked probe processes in `gl_info.rs`, `vulkan_info.rs`): `[D]` omitted.

**1.5.3 Unified GPU fields (proto `magpie.gpus.Gpu`)** `[V]`

`id, device_name, vendor_id, device_id, temperature_c, fan_speed_percent, utilization_percent, power_draw_watts, max_power_draw_watts, clock_speed_mhz, max_clock_speed_mhz, memory_speed_mhz, max_memory_speed_mhz, total_memory, used_memory, total_shared_memory, used_shared_memory, encoder_percent, decoder_percent, pcie_gen, pcie_lanes, max_pcie_gen, max_pcie_lanes, encode_decode_shared, processes: map<pid, GpuProcess{kind(Graphical|Compute|GraphicalCompute), memory_usage_bytes, gpu_usage_percent, encode_usage_percent, decode_usage_percent}>`. Every field except `id` is optional (absent ≠ 0). Encoder/decoder: a reading of 0 counts as valid even when the "valid" bit is unset. `[V]`

**1.5.4 Device-level fix-up from per-process data (`nvtop:extract_gpuinfo.c::gpuinfo_fix_dynamic_info_from_process_info`)** `[V]` — MUST be implemented identically in `internal/aggregator/gpufix.go`:

1. `sumGPU = min(100, Σ proc.gpu_usage_percent)`. Final `utilization = max(sumGPU, reported)` when both exist; whichever exists otherwise. (Intel has no device counter: utilisation = sumGPU only.)
2. If the device does not report encoder/decoder (AMD): `encoder = min(100, Σ proc.encode)`, `decoder = min(100, Σ proc.decode)`.
3. If `used_memory` is missing: `used = Σ proc.memory_usage_bytes`; if `used > total` mark invalid. `free = total − used`.
4. `effective_load = min(100, util × power / power_max)` (internal only).

**1.5.5 Per-process enrichment (`nvtop`)** `[V]`

- `cpu% = round(100 × Δ(utime+stime)_ticks / (Δt_s × CLK_TCK))`, 0 on first sample.
- `gpu_memory_percentage = min(100, round(100 × mem / total_mem))`.

### 1.6 GPU — the shared DRM fdinfo engine (normative algorithm)

Sources: `nvtop:extract_processinfo_fdinfo.c`, `nvtop:extract_gpuinfo.c`; kernel spec https://docs.kernel.org/gpu/drm-usage-stats.html. `[V]`

**1.6.1 Sweep (once per cycle for ALL DRM GPUs combined; NVIDIA does not use it)**

```
for pid in numeric(/proc):
    for fd in readdir(/proc/<pid>/fd):
        st = stat(/proc/<pid>/fd/<fd>)                       # follows symlink
        if !(S_ISCHR(st.mode) && major(st.rdev) == 226): continue   # DRM char devices only
        # intra-PID dedupe of dup()'d fds: kcmp(pid,pid,KCMP_FILE,fdA,fdB)  [nvtop]
        fdinfo = read(/proc/<pid>/fdinfo/<fd>)
        parse -> key/value lines; split at FIRST ':' ; trim leading whitespace of value
        gpu = lookup(drm-pdev)          # every vendor parser returns "not mine" if pdev != its GPU
        client = drm-client-id          # REQUIRED; entry skipped if absent (Intel); see 1.6.3
        accumulate into perPID[pid][gpu]
```

- Per-PID values are SUMMED across the PID's distinct clients; process `kind` flags are OR-ed (Graphical / Compute). `[V]`
- Go dedupe rule `[D]` (replaces `kcmp`, which needs `golang.org/x/sys/unix.SYS_KCMP` and ptrace-like permission): within one PID, dedupe on `(drm-pdev, drm-client-id)`; a client id already seen **in the current cycle for that PID** is skipped. This is equivalent for dup()'d fds because the kernel guarantees `drm-client-id` maps 1:1 to `struct drm_file` (kernel doc: "distinguish duplicated and shared file descriptors"). Across different PIDs the same client MAY legitimately appear (fork-inherited fd) and is attributed to both, as nvtop does (cache key includes pid).
- Performance rules `[D]`: (1) `os.Readlink("/proc/<pid>/fd/<n>")` first; only when the target starts with `/dev/` call `stat` and test `S_ISCHR && major(rdev)==226` (avoids `stat` on sockets/pipes/anon inodes); (2) reuse one 8 KiB read buffer per worker; (3) parse with manual `bytes.IndexByte` + `strconv.ParseUint`, no regexp or `fmt.Sscanf` in the loop; (4) if `/proc/<pid>/fd` returns EACCES cache that verdict until the PID disappears; (5) limit concurrency to `min(4, GOMAXPROCS)` workers sharding by PID.
- Permission: reading another user's `/proc/<pid>/fdinfo` requires same-uid or CAP_SYS_PTRACE `[?]` (standard `/proc` access-mode rule). Without it, only own processes are attributed; the TUI MUST show a banner "GPU attribution limited to current user" when ≥1 PID returned EACCES on `fd/` while a DRM GPU exists.

**1.6.2 Per-client cache and percent math**

Cache key: `{drmClientID, pid, pdev}`. Two generations: `last` and `current`; at the end of each sweep `last ← current; current ← empty`. `[V]`

- First sight of a key (not in `last`): store raw counters + timestamp; emit NO usage (process contributes 0 and `Valid=false` for the cycle). This is what protects utilisation from processes that join mid-interval. `[V]`
- Key present in `last` but absent now: dropped (process/client exited). Its usage vanishes from the device sum; this is inherent (see §1.9 note).
- A client id already present in `current` is skipped (duplicate). `[V]`

**Nanosecond engines** (`drm-engine-<name>: N ns`; amdgpu, i915):
```
Δns = cur - prev            # per engine
Δt  = now - prev.timestamp  # nanoseconds, monotonic
accept sample iff cur >= prev AND Δns <= Δt          # nvtop rule
busy% = ((Δns*100) + Δt/2) / Δt                      # nvtop integer rounding
```
`[D]` Go refinements: (a) if `cur < prev` keep `prev` as baseline (kernel doc: values "required to catch up with the previously reported larger value"; stay with the larger previous value until a monotonic update) and report the previous percent unchanged; (b) divide by engine capacity when `drm-engine-capacity-<name>` is present (capacity N means N identical engines summed into one counter; default 1) and clamp to [0,100]; (c) store `float64` without integer rounding.

**Cycle engines** (`drm-cycles-<cls>`, `drm-total-cycles-<cls>`; xe; panfrost/panthor in nvtop):
```
Δc = cur_cycles - prev_cycles        # unsigned; guard underflow (nvtop has NO guard) [D]
ΔT = cur_total  - prev_total
busy% = (Δc * 100) / ΔT              # 0 when ΔT == 0
```
Per the kernel Xe implementation `show_run_ticks()`: `drm-cycles-<cls>` is `xef->run_ticks[cls]` (accumulated across ALL exec queues of the client for that class), `drm-total-cycles-<cls>` is one GPU timestamp read from a single hardware engine, and `drm-engine-capacity-<cls>` is printed only when capacity > 1. `[V]` (`xe_drm_client.c`). Therefore for classes with capacity N>1 (vcs, vecs, ccs on multi-instance parts) `[D]`: `busy% = Δc*100 / (ΔT * capacity)`, clamped to 100. nvtop omits the capacity division (a known inaccuracy: can exceed 100 on multi-instance classes). Validate with `[?]` `intel_gpu_top` / IGT `gputop` on real Arc hardware.

Because cycle counters are in the GPU clock domain (kernel doc: "engine utilization can be calculated entirely on the GPU clock domain, without considering the CPU sleep time between 2 samples"), the wall-clock Δt MUST NOT be used for xe.

**1.6.3 `drm-client-id` handling**

- Kernel semantics: unique per open DRM file; "either globally unique, or unique within the scope of each device, in which case drm-pdev shall be present as well". Therefore ALWAYS key on the pair `(drm-pdev, drm-client-id)`. `[V]` (kernel doc)
- Client without `drm-client-id` or without `drm-pdev` → skip, increment `fdinfoMissingClient` warning. (nvtop's Intel parsers skip; AMD parser relies on it too.)
- PID reuse: if a PID's `/proc/<pid>/stat` starttime (field 22) differs from the cached value, flush all cache entries for that PID. `[D]` (protects against reuse inside one interval; Magpie/nvtop do not check.)

### 1.7 GPU — AMD (`amdgpu`)

nvtop reference: `nvtop:extract_gpuinfo_amdgpu.c`; Magpie patch `nvtop-dont-add-gtt-amd-integrated.patch`.

**Important deviation `[D]`:** nvtop reads AMD device metrics through libdrm_amdgpu ioctls (`amdgpu_query_sensor_info`: GFX_SCLK, GFX_MCLK, GPU_LOAD, GPU_TEMP, GPU_AVG_POWER; `AMDGPU_INFO_MEMORY`; `amdgpu_query_gpu_info`). The Go port MUST use the equivalent sysfs/hwmon files instead (no libdrm, no CGO). Mapping (kernel docs verified):

| Metric | nvtop (ioctl) | Go (sysfs/hwmon) | Unit conversion | Doc |
|---|---|---|---|---|
| Utilization | `GPU_LOAD` | `<dev>/gpu_busy_percent` | integer % | thermal.html `[V]` |
| Mem controller busy | n/a | `<dev>/mem_busy_percent` | % (optional) | thermal.html `[V]` |
| VRAM total/used | `AMDGPU_INFO_MEMORY` heap | `<dev>/mem_info_vram_total`, `mem_info_vram_used` | bytes | driver-misc.html `[V]` |
| GTT total/used | via `mem_info_gtt_*` (Magpie) | `<dev>/mem_info_gtt_total`, `mem_info_gtt_used` | bytes | driver-misc.html `[V]` |
| Visible VRAM | n/a | `<dev>/mem_info_vis_vram_{total,used}` | bytes (optional) | driver-misc.html `[V]` |
| Core clock | `GFX_SCLK` | `<hwmon>/freq1_input` | Hz → /1e6 = MHz | thermal.html `[V]` |
| Memory clock | `GFX_MCLK` | `<hwmon>/freq2_input` (dGPU only) | Hz → MHz | thermal.html `[V]` |
| Clock fallback | n/a | active level (line ending `*`) in `<dev>/pp_dpm_sclk` / `pp_dpm_mclk`, e.g. `1: 800Mhz *` | MHz | thermal.html `[V]` |
| Max clocks | `max_engine_clk/1000`, `max_memory_clk/1000` | highest level in `pp_dpm_sclk` / `pp_dpm_mclk` | MHz | `[D]` |
| Temperature | `GPU_TEMP` | `<hwmon>/temp*_input` choose by `temp*_label`: prefer `edge`, then `junction`, then `mem` never for headline; else `temp1_input` | milli-°C /1000 | labels edge/junction/mem verified in `amdgpu_pm.c` `[V]`; `temp2/3` exist on SOC15 dGPUs only |
| Power draw | `GPU_AVG_POWER` | `<hwmon>/power1_average`, else `power1_input` | µW /1e6 = W | thermal.html `[V]` |
| Power cap | `power1_cap` (hwmon) | `<hwmon>/power1_cap` if >0, else `power1_cap_default` | µW /1e6 | `[V]` Magpie/nvtop |
| Fan % | hwmon | if `pwm1_enable` > 0: `pwm1 / pwm1_max` (pwm is 0–255); else if `fan1_enable` > 0: `fan1_input / fan1_max` | ratio ×100 | thermal.html (`pwm1` 0–255, `fan1_input` RPM) `[V]` |
| Temp limits (static) | hwmon | `temp1_crit`, `temp1_emergency` | milli-°C | `[V]` |
| PCIe throughput | `pcie_bw` | `<dev>/pcie_bw`: 3 numbers `rx_packets tx_packets max_payload` over the last second; `KiB/s = packets × max_payload / 1024` | | driver-misc.html `[V]` (file exists on dGPUs only) |
| PCIe link | walk parents | min() of `current_link_{speed,width}` over ancestor PCI devices whose driver is `pcieport` (avoids reporting the GPU endpoint's stale link) | | `[V]` |
| Architecture | `/sys/class/kfd/kfd/topology/nodes/*/properties` key `gfx_target_version` | optional | | `[V]` |
| Name | libdrm `amdgpu_get_marketing_name` | `[D]` PCI ids DB: `/usr/share/hwdata/pci.ids` (or `ID_MODEL_FROM_DATABASE` via `/run/udev/data/c226:<minor>`), fallback "AMD GPU <device_id>" | | |

`<dev>` = `/sys/class/drm/card<N>/device`; `<hwmon>` = first directory under `<dev>/hwmon/hwmon*/` (read its `name`; MUST equal `amdgpu`). Every file MAY be missing (e.g. `power1_average` is absent on some APUs/older ASICs where `power1_input` exists); treat each independently.

APU/iGPU detection `[V]`: libdrm FUSION flag; `[D]` Go: VRAM total < 2 GiB while GTT total ≥ 2 GiB, OR PCI class VGA with `/sys/class/drm/card*/device/boot_vga`==1 and no `pp_dpm_mclk` entries (heuristic; fall back to treating as dGPU). For iGPU, Magpie reports VRAM and GTT SEPARATELY (patch removed the VRAM+GTT sum) and counts `drm-memory-gtt` per-process only for integrated GPUs. `[V]`

`encode_decode_shared` = VCN_ENC hw_ip major ≥ 4 (VCN4+ shares one engine for encode/decode). `[V]` Go `[D]`: derive from `gfx_target_version` ≥ 110000 (RDNA3+/VCN4) `[?]`; when true, `decode_usage += encode_usage` as nvtop does.

**fdinfo keys (modern, kernel ≥ 5.19)** — `amdgpu_fdinfo.c` verified `[V]`:

```
drm-driver: amdgpu
drm-pdev: 0000:03:00.0
drm-client-id: 12
drm-memory-vram: 123456 KiB        # legacy alias of drm-resident-vram; KiB
drm-memory-gtt:  1234 KiB
drm-memory-cpu:  0 KiB
drm-engine-gfx: 123456789 ns
drm-engine-compute: 0 ns
drm-engine-dma: 0 ns
drm-engine-dec: 0 ns             # UVD or VCN_DEC
drm-engine-enc: 0 ns             # VCE or VCN_ENC
drm-engine-enc_1: 0 ns           # UVD_ENC
drm-engine-jpeg: 0 ns
drm-engine-vpe: 0 ns
```
Only engines with non-zero usage are printed (`if (!usage[hw_ip]) continue;`) — so an ABSENT engine line means 0, but also means the key must not be used as evidence of "engine unsupported". `[V]`

Per-process mapping `[V]`: `memory_usage = drm-memory-vram (KiB×1024)`; plus `drm-memory-gtt` only when the GPU is an iGPU; `gpu_usage% = gfx% + compute%` (clamp 100 `[D]`); `decode% = dec%`; `encode% = enc%`; `kind` = Graphical if gfx>0, Compute if compute>0 (OR-ed). Legacy fdinfo (kernel < 5.19, percent-valued keys `pdev`, `vram mem`, `gtt mem`, `gfx<N>`, `compute<N>`, `dec<N>`, `enc<N>`): `[D]` unsupported; log "kernel too old" once.

### 1.8 GPU — Intel Arc (`xe`) and legacy (`i915`)

nvtop reference: `nvtop:extract_gpuinfo_intel.c`, `_intel_i915.c`, `_intel_xe.c`.

**Enumeration** `[V]`: udev subsystem `drm`, nodes `/dev/dri/card*`; parent PCI device must have `vendor == 0x8086`, `driver ∈ {i915, xe}` and `enable == 1`. `pdev = PCI_SLOT_NAME`. `0000:00:02.0` ⇒ iGPU. Name from udev `ID_MODEL_FROM_DATABASE`. Go `[D]`: walk `/sys/class/drm/card*` (§1.5.2) and read `device/vendor` (`0x8086`), `device/enable`, `basename(readlink(device/driver))`; name from `pci.ids`.

PCIe link workaround `[V]`: when max link reads 1x gen1, climb up to 2 bridge levels and use the first non-trivial `max_link_speed`/`max_link_width` (Arc cards sit behind an on-card PCIe switch).

**Clocks** `[V]`
- Primary (nvtop): `perf_event_open` on PMU `xe_<pdev with ':'→'_'>` or `i915_<…>`; `type` from `/sys/bus/event_source/devices/<pmu>/type`; event config from `…/events/gt-actual-frequency` (xe) or `…/events/actual-frequency` (i915), `-gt0` suffix fallback; `perf_event_open(attr, pid=-1, cpu, -1, 0)`; a zero reading = invalid. Needs `perf_event_paranoid`/CAP_PERFMON.
- Fallback sysfs (use as PRIMARY in Go v1 `[D]`): xe: `<dev>/tile0/gt0/freq0/cur_freq` and `.../max_freq`; i915: `/sys/class/drm/card<N>/gt_cur_freq_mhz`, `gt_max_freq_mhz`, memory `…/gt/gt0/mem_RP0_freq_mhz`. Units MHz. Optional enhancement (Phase 2 stretch): `unix.PerfEventOpen` PMU path.

**hwmon** (`<hwmon>` = the `hwmon*` dir under `<dev>/hwmon/` whose `name` is `xe` or `i915`) `[V]` nvtop; xe attribute semantics verified against the kernel ABI file (https://github.com/torvalds/linux/blob/master/Documentation/ABI/testing/sysfs-driver-intel-xe-hwmon):

| Metric | i915 | xe | Unit |
|---|---|---|---|
| Fan | `fan1_input` | `fan1_input` (also `fan2_input`, `fan3_input`; DG2 may show a second channel stuck at 0 RPM, "normal, not a bug") | RPM (no % available; show RPM) |
| Temperature (headline) | `temp1_input` | `temp2_input` = package; `temp3_input` = VRAM; `temp4_input` = memory controller; `temp5_input` = PCIe; `temp6..21_input` = VRAM channels (kernel ≥ 7.0 for 4+) | milli-°C |
| Power limit (max) | try in order: `power1_max`, `power2_max`, then `_cap`, then `_crit`, then `_rated_max`; first present and > 0 | same; xe: `power1_*` = CARD, `power2_*` = PACKAGE; `power1_max` = PL1 sustained, `power1_cap` = PL2 burst, `power1_rated_max` = default TDP; value 0 means limit disabled | µW /1e6 = W |
| Energy | `energy1_input` | `energy1_input` = card, `energy2_input` = package | µJ |
| Power draw | derived | derived | W |

Power draw (derived) `[D]`: `W = Δenergy_µJ / (Δt_s × 1e6)` using a 64-bit counter and monotonic Δt; first sample skipped; negative delta (wrap) → skip sample and rebase. nvtop uses a 32-bit counter, which wraps incorrectly; do not copy. On xe prefer `energy1_input` (card) when present, else `energy2_input` (package). `[?]` Battlemage/B60 hwmon layout varies by kernel; the collector MUST probe attribute presence at start and log which files it bound (`--dump-json` field `bindings`).

**Memory** `[V]` (nvtop code + UAPI headers, struct sizes/offsets compiled and verified):

- xe: `ioctl(card_fd, DRM_IOCTL_XE_DEVICE_QUERY = 0xC0286440 (amd64), &drm_xe_device_query)`; struct `drm_xe_device_query { u64 extensions; u32 query; u32 size; u64 data; u64 reserved[2]; }` = 40 bytes. `query = DRM_XE_DEVICE_QUERY_MEM_REGIONS = 1`. Two calls: first with `data=0` to obtain `size`, second with `data=ptr`. Reply `drm_xe_query_mem_regions { u32 num_mem_regions; u32 pad; drm_xe_mem_region regions[] }`, header 8 bytes, each region 88 bytes: `u16 mem_class @0 (0 SYSMEM, 1 VRAM); u16 instance @2; u32 min_page_size @4; u64 total_size @8; u64 used @16; u64 cpu_visible_size @24; u64 cpu_visible_used @32; u64 reserved[6]`. Select the region with `mem_class==1`, or the only region when `num_mem_regions==1` (iGPU). `total = total_size`; `used = used` and **`used == 0` means no CAP_PERFMON/CAP_SYS_ADMIN ⇒ treat used as unknown** (UAPI comment: "Without this the value here will always equal zero"). When unknown, fall back to `Σ per-process drm-total-vram0` (fdinfo fix-up §1.5.4).
- i915: `ioctl(card_fd, DRM_IOCTL_I915_QUERY = 0xC0106479, &drm_i915_query{u32 num_items; u32 flags; u64 items_ptr})` (16 bytes) with one `drm_i915_query_item{u64 query_id; i32 length; u32 flags; u64 data_ptr}` (24 bytes), `query_id = DRM_I915_QUERY_MEMORY_REGIONS = 4`; first call length=0 → size; second call with buffer. Reply `drm_i915_query_memory_regions{u32 num_regions; u32 rsvd[3]; regions[]}` header 16 bytes, each region 88 bytes: `u16 memory_class @0 (1 = DEVICE); u16 memory_instance @2; u32 rsvd0 @4; u64 probed_size @8; u64 unallocated_size @16; …`. Choose class DEVICE or the only region. `total = probed_size`. `unallocated_size == probed_size` ⇒ no CAP_PERFMON ⇒ used unknown; else `used = probed − unallocated`.
- Both ioctls use the DRM **card** node (`/dev/dri/cardN`) opened O_RDWR|O_CLOEXEC, or the render node; `[?]` verify the render node works unprivileged on xe (Magpie/nvtop open the card fd). Use `golang.org/x/sys/unix.Syscall(SYS_IOCTL…)` with `unsafe.Pointer`; compute request numbers at init via `_IOWR('d', 0x40+nr, size)` to avoid hard-coding arch-specific values.
- Device utilisation: none exposed; use the §1.5.4 fix-up (sum of per-client usage).

**i915 fdinfo** (`nvtop:extract_gpuinfo_intel_i915.c`; kernel doc lists `drm-engine-{render,copy,video,video-enhance}` and `drm-engine-capacity-video`) `[V]`:
```
drm-engine-render: ns      -> gfx
drm-engine-copy: ns        -> ignored (nvtop)
drm-engine-video: ns       -> BOTH encode and decode (i915 exposes one VCS class)
drm-engine-video-enhance: ns -> ignored
drm-engine-compute: ns     -> compute (nvtop; not in kernel doc, present on newer i915 DG2)
drm-total-local0: KiB      -> VRAM memory (dGPU)
drm-total-system0: KiB     -> system memory
drm-client-id: N           -> required
```
`gpu% = render% + compute%`; `encode% = decode% = video%`. i915 values are nanoseconds ⇒ §1.6.2 nanosecond formula. nvtop has a cache-slot quirk comparing the encode delta against the video-enhance slot; the Go port MUST keep one prev-slot per key and not replicate this.

**xe fdinfo** (`nvtop:extract_gpuinfo_intel_xe.c`; kernel source `xe_drm_client.c`) `[V]`:
```
drm-driver: xe
drm-client-id: 3
drm-pdev: 0000:03:00.0
drm-total-system: …  drm-total-gtt: …  drm-total-vram0: 23992 KiB  drm-total-stolen: …
drm-resident-vram0: …  drm-shared-vram0: …  drm-active-vram0: …  drm-purgeable-vram0: …
drm-cycles-rcs: N       drm-total-cycles-rcs: T
drm-cycles-bcs …  drm-cycles-vcs …  drm-cycles-vecs …  drm-cycles-ccs …
drm-engine-capacity-vcs: 2     # only when capacity > 1
```
Class names: `rcs` render, `ccs` compute, `bcs` copy, `vcs` video decode (and encode on Arc), `vecs` video enhance, `other`. nvtop maps `gpu% = rcs% + ccs%`, `decode% = vcs%` (encode set to the same since `vcs` is one class `[D]`: set `encode = decode = vcs%`), memory `= drm-total-vram0` (KiB). Memory unit suffixes: bytes by default, with `KiB`/`MiB` markers (kernel doc); parser MUST honour the suffix. `[V]` Per the kernel doc the memory region names for xe are `system`, `gtt`, `vram0`, `stolen` (NOT `system0`; `system0`/`local0` are i915 names).

### 1.9 GPU — NVIDIA (NVML)

nvtop reference: `nvtop:extract_gpuinfo_nvidia.c` `[V]`. nvtop `dlopen`s `libnvidia-ml.so` and resolves versioned symbols. No fdinfo is used.

| Metric | NVML call | Notes |
|---|---|---|
| Enumerate | `nvmlDeviceGetCount_v2`, `nvmlDeviceGetHandleByIndex_v2` | |
| PCI address | `nvmlDeviceGetPciInfo` → `busId` | normalise to lower-case `DDDD:BB:DD.F` (NVML returns `00000000:03:00.0` 8-digit domain: take last 4 hex of domain). |
| Name | `nvmlDeviceGetName` | |
| Utilization | `nvmlDeviceGetUtilizationRates().gpu` | % |
| Encoder/decoder | `nvmlDeviceGetEncoderUtilization`, `nvmlDeviceGetDecoderUtilization` | % (first return value) |
| Clocks | `nvmlDeviceGetClockInfo(GRAPHICS or SM, whichever is larger)`, `nvmlDeviceGetClockInfo(MEM)`; max via `nvmlDeviceGetMaxClockInfo` | MHz |
| Memory | `nvmlDeviceGetMemoryInfo_v2` → total/used/free | UMA (Jetson, GB10-class): returns NOT_SUPPORTED or total==0 ⇒ read `/proc/meminfo` MemTotal/MemAvailable and reconstruct `used = Σ per-process usedGpuMemory`. |
| PCIe | `nvmlDeviceGetCurrPcieLinkGeneration/Width`, `nvmlDeviceGetMaxPcieLinkGeneration/Width`, throughput `nvmlDeviceGetPcieThroughput(TX/RX)` KB/s | only if bus type is PCIe |
| Fan | `nvmlDeviceGetFanSpeed` | % |
| Temperature | `nvmlDeviceGetTemperature(GPU)` | °C |
| Power | `nvmlDeviceGetPowerUsage` (mW), `nvmlDeviceGetEnforcedPowerLimit` (mW) | /1000 = W |
| Per-process memory | `nvmlDeviceGetGraphicsRunningProcesses` + `GetComputeRunningProcesses` + `GetMPSComputeRunningProcesses` | union by PID; kind: in Graphics → Graphical, in Compute → Compute, both → GraphicalCompute; `usedGpuMemory` bytes; retry on `ERROR_INSUFFICIENT_SIZE` (go-nvml's slice-returning wrappers handle sizing). |
| Per-process util | `nvmlDeviceGetProcessUtilization(dev, samples, &count, lastSeenTimeStamp)` | Two calls (size, then fill). Accept a sample only if its PID is in the process list, `smUtil`, `memUtil`, `encUtil`, `decUtil` ≤ 100 and `timeStamp > lastSeen`. Track the newest `timeStamp` as the next `lastSeen`. PIDs with no sample ⇒ 0 %. Skip when MIG mode is enabled. `gpu% = smUtil`; `encode% = encUtil`; `decode% = decUtil`. |
| Containers | NVML reports PIDs in its own PID namespace view; inside containers the PIDs MAY NOT equal host PIDs ⇒ attribution to `/proc` entries is wrong. Document; detect with `/proc/self/cgroup` and warn. |

go-nvml API verified present (signatures from `pkg/nvml/device.go`): `GetProcessUtilization(lastSeenTimestamp uint64) ([]ProcessUtilizationSample, Return)`, `GetGraphicsRunningProcesses() ([]ProcessInfo, Return)`, `GetComputeRunningProcesses()`, `GetMPSComputeRunningProcesses()`, `GetMemoryInfo_v2() (Memory_v2, Return)`, `GetUtilizationRates() (Utilization, Return)`, `GetEncoderUtilization() (uint32, uint32, Return)`, `GetDecoderUtilization()`, `GetPciInfo()`, `GetPowerUsage()`, `GetTemperature(sensor)`, `GetFanSpeed()`, `GetClockInfo(type)`, `GetMaxClockInfo(type)`, `GetCurrPcieLinkGeneration()`, `GetCurrPcieLinkWidth()`. The library is loaded at `nvml.Init()` via dlopen and "a working NVIDIA driver and `libnvidia-ml.so` are not required to compile" (README). `[V]` (https://github.com/NVIDIA/go-nvml)

### 1.10 Processes

Source: `platform-linux/src/processes/{mod,manager,linux_process,stat,statm,io,mem_hybrid,raw_stats}.rs`, `platform/src/processes.rs`, `types/src/processes.proto`. `[V]`

**Enumeration**: numeric directory names of `/proc`. A per-PID previous snapshot `raw_stats{user_jiffies, kernel_jiffies, disk_read_bytes, disk_write_bytes, net_bytes_sent, net_bytes_recv, timestamp}` is kept.

**`/proc/<pid>/stat` parsing**: anchor on the first `(` and the LAST `)` to extract `comm` (it may contain spaces and parentheses). Split the remainder on whitespace. Index with pid=0, comm=1, state=2, ppid=3, utime=13, stime=14 (the standard `proc(5)` fields 1,2,3,4,14,15). State map: R Running, S Sleeping, D SleepingUninterruptible, Z Zombie, T Stopped, t Tracing, X/x Dead, K WakeKill, W Waking, P Parked, other Unknown.

**CPU %** (only for PIDs seen in the previous snapshot; a new PID gets 0):
```
Δjiffies   = saturating(ut+st - prev_ut - prev_st)
Δcpu_ms    = Δjiffies * 1000 / CLK_TCK          # sysconf(_SC_CLK_TCK); default 100
cpu%       = Δcpu_ms / Δt_ms * 100              # per-core scale; cap at ncpu*100
```
Client normalisation `[V]` (`gschema` key `apps-page-core-count-affects-percentages`, default **false**): displayed `cpu% = cpu% / ncpu` (ncpu = number of per-thread CPU entries, ≥1) so the maximum is 100 % of the whole machine. Setting true = "Irix mode" (0..ncpu×100). Go flag: `--cpu-scale=machine|core` default `machine`.

**Disk I/O**: `/proc/<pid>/io`, last whitespace token of each line; `read_bytes` (line index 4) and `write_bytes` (index 5). `disk_usage B/s = (Δread_bytes + Δwrite_bytes)/Δt_s` (saturating). Unreadable (EACCES for other users) → 0 and flagged unavailable.

**Memory (hybrid PSS)** (`mem_hybrid.rs`): read `/proc/<pid>/status`: `RssAnon`, `RssFile`, `RssShmem`, `VmSwap` (kB×1024).
```
memory = RssAnon + RssShmem + RssFile / share
share  = Σ size_i / Σ (size_i / share_count_i)      # size-weighted harmonic mean over this PID's file mappings; clamp share >= 1
swap   = VmSwap
```
where, over ALL PIDs' `/proc/<pid>/maps`, each file-backed mapping with non-empty path not starting with `[` and not ending with `(deleted)` has `size = end − start` and `share_count[path] = number of distinct PIDs mapping that path`. The maps walk is refreshed only every 5 s (`MAPS_REFRESH_INTERVAL`) and cached in between. Fallback when `status` is unreadable: `statm` field 1 (resident pages) × page size, swap 0. This is a deliberate "PSS-like" estimate that avoids reading `smaps_rollup` (which needs ptrace permission and is slow). `[D]` Go MAY expose true PSS via `/proc/<pid>/smaps_rollup` (`Pss:`) only for own-uid processes behind `--exact-pss`; the default MUST follow the hybrid formula so numbers match Mission Center.

**Other fields**: `cmdline` split on NUL, drop empties; `exe` = `readlink(/proc/<pid>/exe)` (empty on failure); `task_count` = numeric entries in `/proc/<pid>/task` (1 on error); `name` = `comm`. Children: map `ppid → []pid`; remove key 0; each existing parent receives its `children`.

**GPU merge** (`platform/src/processes.rs::refresh_async`) `[V]`: after the process refresh, for EVERY process and EVERY GPU: `gpu_usage += gpu_process.gpu_usage_percent.unwrap_or(0)`; `gpu_memory_usage += gpu_process.memory_usage_bytes.unwrap_or(0)`. The GPU map is keyed by host PID. Thus per-process GPU % is a straight sum across all vendors/devices and may exceed 100 on multi-GPU systems. Encode/decode are NOT merged into the process row (they exist only in the per-GPU process list).

**Signals**: `kill(2)` first; on EPERM fall back to `pkexec --disable-internal-agent kill -<SIG> pids…`. Signals: TERM, KILL, INT, USR1, USR2, HUP, CONT, STOP. `[D]` Go: direct `syscall.Kill` only; show EPERM to the user.

**Process row display name (client, `mc:src/table_view/models.rs::update_processes`)** `[V]`: if `exe` empty: first token of `cmd[0]` split on whitespace, take the last `/` component, strip a trailing `:`; else if `cmd` empty → `name`. If `exe` non-empty: basename of `exe`; special case when basename starts with `wine`: use the last component (split on `\` then `/`) of `cmd[0]` (or `name` when no cmd).

### 1.11 Apps (grouping heuristics)

Source: Magpie `platform-linux/src/apps.rs` + MIT crate `rummage:src/{lib,desktop,exec,cgroup,matching,env,cache}.rs`. `[V]` The rules are reproduced exactly so the Go grouping matches. (Rules are re-implemented from this specification; do not copy the Rust code. See §5.)

**Step 0 — Installed applications (`desktop.rs`)**

- Directories, in priority order: `$XDG_DATA_HOME` (default `$HOME/.local/share`; `/` if `$HOME` unset), then each colon-separated entry of `$XDG_DATA_DIRS` (default exactly `/usr/share` — `/usr/local/share` is NOT added implicitly). Scan `<dir>/applications/*.desktop` (non-recursive; subdirectories such as `kde/` are not visited). First occurrence of an app id wins (user dir shadows system dirs).
- App id = filename without `.desktop`.
- Only files whose extension is exactly `.desktop`. Read the file, split on `\n`. The group starts at the line EQUAL to `[Desktop Entry]` (no trimming; CRLF files therefore never match); the group ends at the next line starting with `[`. Within the group, match by exact prefix (`NoDisplay=`, `Hidden=`, `Type=`, `Name=`, `Exec=`, `Icon=`): skip the entry if `NoDisplay=` or `Hidden=` value (trimmed) is `true`, or `Type=` value (trimmed) is not `Application`. Localised keys (`Name[de]=`) do NOT match the `Name=` prefix, so the name is always the unlocalised one. Last occurrence of a key in the group wins. Require both `Name` and `Exec`; `Icon` optional (irrelevant to the TUI).
- Magpie ignore list (`APP_IGNORELIST`): `guake-prefs`, `org.codeberg.dnkl.foot-server`, `org.codeberg.dnkl.footclient` — removed from installed apps before matching.
- Cache with fsnotify/inotify on each `applications/` dir; rescan lazily when any `.desktop` is created/deleted/modified/moved. Go: `github.com/fsnotify/fsnotify`, or a poll of directory mtimes every 5 s `[D]`.

**Step 0b — Exec resolution (`exec.rs`)**

1. Split `Exec=` on ASCII whitespace; trim `"` (double quote only; single quotes are NOT trimmed); drop empty tokens.
2. Walk tokens left to right with index `i`. Skip a token that starts with `-` (options may precede the binary, e.g. `env -i app`; they still belong to the returned argv). Resolve the token: if absolute use it; else the first `<dir>/<token>` that exists for `dir` in `$PATH` (default PATH when unset: `/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin:/snap/bin`). Canonicalise (`filepath.EvalSymlinks` + `Abs`). A token that cannot be resolved (`LANG=C`, `%U`, a subcommand) is skipped.
3. For the first resolved token, take `name = basename(canonical path)` (basename of the SYMLINK-RESOLVED file, e.g. `/usr/bin/python3` → `python3.12`; `/usr/bin/sh` → `bash`) and test IN THIS ORDER:
   1. `name ∈ OPAQUE` → return `exec=none, args=[]`;
   2. `name ∈ TRANSPARENT` → `i++`, continue;
   3. `name ∈ CMDLINE_PROGRAMS` → return `exec=none, args=[]`;
   4. else return `exec = canonical path`, `exec_args = tokens[i:]` (original unresolved tokens from this index onward, including options/field codes).
4. No token resolves → `exec=none`.
5. Entries with `exec=none` can only match through cgroups (step 1).

Verbatim tables from `rummage:src/exec_tables/` (one name per line in the source; blank lines ignored):

```
OPAQUE:      flatpak snap
TRANSPARENT: distrobox distrobox-enter env toolbox toolbox-enter toolbx toolbx-enter
CMDLINE_PROGRAMS (127):
arch ash awk base32 base64 basename basenc bash cat chcon chgrp chmod chown chroot cksum comm cp csplit
cut dash date dd df dircolors dirname dotnet du echo env expand expr factor false fish fmt fold groups
hashsum head hostid hostname id install java join kill link ln logname ls lua md5sum mkdir mkfifo mknod
mktemp more mv nice nl node nodejs nohup nproc numfmt od paste pathchk perl php pinky powershell pr
printenv printf ptx pwd python python2 python2.7 python3 readlink realpath relpath rm rmdir ruby runcon
seq sh sha1sum sha224sum sha256sum sha384sum sha512sum shred shuf sleep sort split stat stdbuf stty sum
sync tac tail tee test timeout touch tr true truncate tsort tty uname unexpand uniq unlink uptime users
wc who whoami yes zsh
```
(Exact-name matching: `python3.12` is NOT in the list; since the name is the canonical basename, a `python3` symlink resolving to `python3.12` is therefore NOT filtered. Reproduce this behaviour; do not "improve" it.)

Test vectors (MUST pass, from upstream unit tests): `flatpak run org.example.App` → none; `snap run firefox` → none; `env LANG=C myapp --foo` with `myapp` on PATH → exec `…/myapp`, args `["myapp","--foo"]`.

**Step 1 — cgroup matching (`cgroup.rs`), current user only**

- Root: `/sys/fs/cgroup/user.slice/user-<uid>.slice/user@<uid>.service/app.slice/`. Scan immediate children whose names end with `.slice`, `.scope` or `.service`.
- Derive the app id from the unit name:
  - names starting `snap.`: `snap.<a>.<b>-<uuid>.scope` → split on `.`, skip the first part, stop at `scope`, strip the trailing UUID (cut at the 5th `-` counted from the end), join remaining parts with `_` (`snap.firefox.firefox.scope` → `firefox_firefox`);
  - else apply regex `^(?:apps|app|flatpak|dbus)-(?:[^-]*-)?(?:([^-]+)-[^-]*\.scope|([^@]+?)(?:@[^@]*)?\.(?:service|slice))$`; id = group 1 (scope form) else group 2; then unescape systemd `\xZZ` escapes (if the result is not valid UTF-8, return the input unchanged).
  - Test vectors (MUST pass): `app-gnome-org.gnome.Evince@12345.service` → `org.gnome.Evince`; `app-org.gnome.Evince-12345.scope` → `org.gnome.Evince`; `dbus-:1.2-org.kde.kdeconnect@0.service` → `org.kde.kdeconnect`; `app-org.foo\x2dbar.service` → `org.foo-bar`; `dbus.service`, `user.slice`, `random-thing.scope` → none.
- PIDs of the app = `cgroup.procs` of that cgroup directory plus all subdirectories, recursively, sorted ascending.
- Accept only if the id exists in the installed-apps map AND the PID list is non-empty.
- The `app.slice` glob only exists for systemd user sessions (cgroup v2). On non-systemd systems (OpenRC/Gentoo without elogind app slices) this step yields nothing and everything falls to step 2. `[V]`

**Step 2 — executable matching (`matching.rs`), for every process not already attributed by step 1 (only apps NOT found by cgroup are considered; an app found by cgroup is never augmented by process matching)** `[V]`

1. `procExec` = process `exe` (canonical). If empty: search each dir of `$PATH` for `<proc name>`; if not present try the exceptions table value; take the first that exists and canonicalise. Still empty → skip process.
2. `appsByExec[exe path] → []App` and `appsByBasename[basename] → []App` built from installed apps with `exec != none`.
3. Direct hit on `appsByExec[procExec]`: if exactly one candidate → attribute; else `argvDisambiguate`. Then stop (no basename fallback even if disambiguation fails).
4. No direct hit: basename of `procExec`; if it is a key of the exceptions table, look up `appsByBasename[replacement]` and apply the same single/disambiguate rule.
5. Executable exceptions table (exact): `firefox-bin→firefox`, `oosplash→libreoffice`, `soffice.bin→libreoffice`, `resources-processes→resources`, `gnome-terminal-server→gnome-terminal`, `chrome→google-chrome-stable`.
6. `argvDisambiguate(candidates, cmdline)`: for each candidate, `required = exec_args[1:]` (skip first = binary) minus field codes (a field code is any token of length 2 starting `%`, e.g. `%U %F %i`); candidate qualifies only if EVERY required token equals some `cmdline` element exactly. Best = qualifying candidate with the most required tokens. If two qualifying candidates share the top score → tie → drop (no attribution). If none qualify → none.
7. Result per app: sorted PID list (attribution appends then sorts).
8. App id normalisation after matching: `gnome-system-monitor-kde` → `org.gnome.SystemMonitor`. If the normalised id already exists from cgroup matching, the process-matched entry is discarded; otherwise inserted. `[V]`

**Step 3 — client aggregation (`mc:src/table_view/models.rs::update_app`, `types/src/processes.rs::merged_usage_stats`)** `[V]`

```
primary(app):
    secondary = { c | p in app.pids, c in children(p), c in app.pids }
    primary   = app.pids \ secondary
    if primary is empty:
        iterate app.pids in order with index i:
            pick first pid whose process has children OR is the last element; primary = {pid}
merged(p)   = p.usage + Σ merged(child)  for child in children(p)      # recursive, whole subtree
app.stats   = Σ merged(p) for p in primary(app)                         # fields summed: cpu, memory, swap, disk, network, gpu, gpu_memory
```
Notes: the merged subtree includes descendants that are NOT in `app.pids` (e.g. helper processes spawned by a launcher). Mission Center's sum can double count when one primary is a grandchild of another primary through a non-app intermediate. `[D]` Go MUST de-duplicate with a visited-PID set (each PID contributes at most once per app) and flag this in `--dump-json` as `app_dedupe=true`. For an app whose `primary` is empty (should never happen) the client logs "Failed to find primary PID". The row's "stoppable pids" = primary PIDs, except a `bwrap` process is replaced by its first non-`bwrap` descendant.

**Processes section** `[V]`: root = smallest PID in the map (`min(pids)`, normally 1). Flat mode: all descendants of the root's children (root itself hidden). Tree mode (default `apps-services-tree-view=true`): the root's direct children, each with nested children. Setting `apps-page-merged-process-stats` (default false; only effective in tree mode) shows each process row with `merged()` stats instead of its own.

### 1.12 Services (systemd)

Source: `platform-linux/src/services/{mod.rs, systemd/{mod,manager,service,systemd_manager}.rs, openrc/*}`, `types/src/services.proto`. `[V]`

**Backend selection**: try systemd first (system bus; then user bus). If the system bus/systemd is unavailable, fall back to OpenRC (`librc.so.1`), else no services.

**Transport**: D-Bus via zbus; interface `org.freedesktop.systemd1.Manager` at `/org/freedesktop/systemd1` (service `org.freedesktop.systemd1`), unit interfaces `org.freedesktop.systemd1.Unit` and `org.freedesktop.systemd1.Service`. Two connections: system bus and user (session) bus (`zbus::Connection::session()`; Go `dbus.SessionBus()` — requires `DBUS_SESSION_BUS_ADDRESS` or `/run/user/$UID/bus`). No CLI (`systemctl`) is used for listing. Logs use `libsystemd.so.0` `sd_journal_*` through dlopen.

**Listing algorithm (`SystemD::list_services`)**
1. `Manager.Subscribe()` once at start; on success, a task listens for `UnitFilesChanged` and `Reloading` signals and sets `full_refresh_required`. If Subscribe fails, EVERY refresh is a full refresh ("significantly more expensive").
2. On full refresh: `ListUnitFiles()` → `a(ss)` (path, state). Build `map[basename(path) with '@' removed] = (path, state == "enabled")`.
3. `ListUnitsByNames(names of unit files)`; if the result is empty, `ListUnits()` filtered to names ending `.service`, `.mount`, `.socket`. Each row: `(name, description, load_state, active_state, sub_state, following, unit_object_path, job_id, job_type, job_object_path)`.
4. Service id = ahash of `(bus_id string "system-bus"|"user-bus", unit_object_path)` ⇒ stable `uint64`; Go: FNV-1a 64 over the same bytes `[D]`.
5. Keep only names ending `.service`, `.socket`, `.mount`. Drop `load_state == "not-found"`.
6. New services: `description` (None when empty), `enabled` from the unit-file map (`state == "enabled"` exactly; `enabled-runtime`, `static`, `alias`, `indirect`, `generated` count as NOT enabled), `running = active_state == "active"`, `failed = active_state == "failed"`.
7. Subscribe to `PropertiesChanged` for each unit's: `Unit.ActiveState`, `Service.MainPID`, `Service.User`, `Service.Group`. On every refresh, drain those streams non-blockingly and update: `running`, `failed`, `pid = MainPID if != 0 else None`, `user`, `group` (empty string → None).
8. Services no longer returned are removed from the cache.

**Service fields (proto)**: `id u64, name, description?, enabled, running, failed, pid?, user?, group?, file_path?` — NO CPU/memory fields. Mission Center displays per-service resource usage by looking up `pid` in the process map and using `merged_usage_stats` (whole subtree) of that MainPID (`update_service`). `[V]` Go `[D]` optional extension: cgroup v2 `memory.current`, `cpu.stat usage_usec` of the unit's `ControlGroup`.

**Active-state enum**: `active, reloading, inactive, failed, activating, deactivating, unknown`. Load-state enum: `loaded, error, masked, not-found, unknown`. Service icon state (client): running → running; else failed → failed; else enabled → stopped; else disabled.

**Actions (D-Bus method calls with `AllowInteractiveAuth` flag set — "polkit prompt through the user's agent")**: `StartUnit(name,"fail")`, `StopUnit(name,"fail")`, `RestartUnit(name,"fail")`, `EnableUnitFiles([name], false(runtime), true(force))`, `DisableUnitFiles([name], false)`. In Go: `conn.Object(...).CallWithContext(ctx, "org.freedesktop.systemd1.Manager.StartUnit", dbus.FlagAllowInteractiveAuthorization, name, "fail")`. `[V]` flag semantics from godbus (`dbus.FlagAllowInteractiveAuthorization`). Privilege model: read-only listing works for any user on the system bus; start/stop/enable on system units require polkit authorisation (an authentication agent must be running; in a bare TTY there is none, so the call fails with `org.freedesktop.DBus.Error.InteractiveAuthorizationRequired` / `AccessDenied` — show message "needs polkit agent or root"). User-bus units need no polkit.

**Logs** `[V]`: `sd_journal_open(SD_JOURNAL_SYSTEM)`; matches `UNIT=<name>` OR (`_PID=<pid>`, when a pid is known) AND `_BOOT_ID=<boot id without dashes>`; seek tail; iterate backwards collecting at most 5 `MESSAGE` fields; reverse; join with `\n`. `[D]` Go: exec `journalctl -u <name> -b -n 5 -o cat --no-pager` (add `--user` for user units) with a 2 s timeout; no CGO.

**OpenRC fallback `[V]` summary** (`openrc/mod.rs`; relevant on Gentoo): load `librc.so.1`; iterate runlevels (`rc_runlevel_list`) and services in each (`rc_services_in_runlevel`); description via `rc_service_description`; state via `rc_service_state(name) & 0xFF`; pid via `rc_service_value_get(name,"pidfile")` then read the file; id = ahash(service name); `enabled = !runlevel.is_empty()`, `running = state==Started`, `failed = state==Failed`, user/group fixed `root`. `[D]` Go OPTIONAL (Phase 5 stretch): no CGO; read `/run/openrc/started/*` and `/etc/runlevels/*/` symlinks. State dirs are not verified here `[?]`.

### 1.13 Summary of intentional deviations (agent checklist)

| # | Deviation | Reason |
|---|---|---|
| D1 | AMD via sysfs/hwmon instead of libdrm ioctls | pure Go, no CGO |
| D2 | xe/i915 clocks via sysfs first (perf PMU optional) | unprivileged, simple |
| D3 | Intel power from 64-bit energy counter | nvtop 32-bit wrap bug |
| D4 | xe cycle % divided by `drm-engine-capacity` | multi-instance engines exceed 100 % otherwise |
| D5 | Underflow guards on all unsigned deltas | nvtop lacks guards for xe cycles |
| D6 | Flag/skip stale PID reuse via starttime | avoids corrupt deltas |
| D7 | fdinfo dedupe by `(pdev, client-id)` instead of `kcmp` | no ptrace-like syscall |
| D8 | App stat sum de-duplicates PIDs | upstream may double count |
| D9 | No NetworkManager/udisks2/systemd-detect-virt D-Bus dependence for NIC kind, disk kind, VM detection | portability |
| D10 | `journalctl` exec for logs | no CGO |
| D11 | No per-process network | needs root + nethogs |


---

## 2. Go Architecture & Tech Stack Specification

### 2.1 Toolchain and dependency pins

Versions below were read from the Go module proxy (`https://proxy.golang.org/<module>/@latest`) on 2026-11-26. The reference code in this document was compiled and tested with Go 1.27.4 (`https://go.dev/VERSION?m=text`). At implementation time run `go get -u ./... && go mod tidy` and keep whatever is newer; do not downgrade.

| Purpose | Module (import path) | Pinned (2026-11-26) | Use it for | Do NOT use it for |
|---|---|---|---|---|
| TUI runtime | `charm.land/bubbletea/v2` | v2.2.0 | program loop, messages, key/mouse input | — |
| Styling/layout | `charm.land/lipgloss/v2` | v2.1.1 | colours, borders, `JoinHorizontal/Vertical` | measuring text by `len()` (use `lipgloss.Width`) |
| Widgets | `charm.land/bubbles/v2` | v2.2.2 | `textinput` (filter box), `viewport` (scroll), `key` (bindings), `help` | `table` (needs tree rows + custom sort; render rows by hand) |
| D-Bus | `github.com/godbus/dbus/v5` | v5.2.4 | systemd Manager/Unit calls and signals | `/proc`, `/sys` |
| NVIDIA | `github.com/NVIDIA/go-nvml` (`pkg/nvml`) | v0.13.4-1 | NVML (dlopen at `nvml.Init()`) | anything on AMD/Intel |
| Syscalls | `golang.org/x/sys/unix` | v0.50.0 | `Ioctl`, `Stat_t`, `Major()`, `Statfs`, `Sysinfo`, `ClockGettime` | — |
| inotify (optional) | `github.com/fsnotify/fsnotify` | v1.10.1 | watching `applications/` dirs | hot-plug of GPUs |
| CLI flags | stdlib `flag` | Go 1.27.4 | `--dump-json`, `--only`, `--interval` | (no cobra/pflag; nothing here needs subcommands) |
| Optional NVML without CGO | `github.com/ebitengine/purego` | v0.11.3 | only if the CGO-free NVIDIA path in 2.5 is implemented | default build |

Explicit non-dependencies `[D]`: `gopsutil` (its CPU/mem/disk formulas differ from Magpie's, and it hides the counters this spec pins down), `ntcharts` (write a 30-line block-character sparkline instead), `go-udev`/`libudev` (use sysfs), `libdrm`/`libdrm_amdgpu` (use sysfs/hwmon), `nvtop` (GPL-3.0; algorithms only).

Bubble Tea v2 API rules the agent MUST follow (source: https://github.com/charmbracelet/bubbletea/blob/main/UPGRADE_GUIDE_V2.md, compiled against v2.2.0):

1. Import `tea "charm.land/bubbletea/v2"` and `"charm.land/lipgloss/v2"`; never `github.com/charmbracelet/...`.
2. `View()` returns `tea.View`: `v := tea.NewView(content); v.AltScreen = true; return v`. There is no `tea.WithAltScreen()` option.
3. Key input is `tea.KeyPressMsg`; match on `msg.String()`; the space bar is `"space"`, not `" "`.
4. Window size arrives as `tea.WindowSizeMsg`. `tea.NewProgram(model, tea.WithContext(ctx))` is available.
5. Never call blocking I/O in `Update`/`View`; all `/proc` and `/sys` access lives in collectors.

### 2.2 Library vs. hand-written reader decision table

| Domain | Decision | Rationale |
|---|---|---|
| `/proc/stat`, `meminfo`, `diskstats`/`/sys/block/*/stat`, `net` counters | Pure Go, `os.ReadFile` into a reused buffer + manual field scanning | Formulas are pinned to Magpie (§1.1–1.4); no library reproduces them. |
| `/proc/<pid>/{stat,status,io,cmdline,exe,task}` | Pure Go, sharded worker pool | Same; plus the hybrid PSS formula (§1.10) exists nowhere else. |
| DRM fdinfo | Pure Go (`drmfd` package, Appendix A) | Needs per-client cache semantics (§1.6). |
| AMD sysfs/hwmon | Pure Go | §1.7 |
| Intel sysfs/hwmon + memory ioctl | Pure Go + `x/sys/unix.Syscall(SYS_IOCTL)` | §1.8; ioctl structs are fixed-size and compiled/verified. |
| NVIDIA | `go-nvml` behind build tag; stub when CGO is off or `-tags nonvml` | NVML has no sysfs equivalent. go-nvml loads `libnvidia-ml.so` at `nvml.Init()` so no NVIDIA SDK is needed to build (README: https://github.com/NVIDIA/go-nvml). It does need a C compiler at build time. |
| systemd | `godbus/dbus/v5` | Same wire protocol as Magpie's `zbus` (§1.12). Never shell out to `systemctl` for state. Only `journalctl` for log lines. |
| `.desktop` parsing | Pure Go, exact prefix matching per §1.11 | Do NOT use an INI library (they trim lines, parse localised keys and CRLF differently from the reference behaviour). |
| cgroup v2 | Pure Go `os.ReadDir` / `os.ReadFile` | §1.11 step 1 |

### 2.3 Repository layout

Module path: use `github.com/<owner>/<name>`; this document uses `github.com/example/mcmon` and the binary name `mcmon`. Replace both consistently with one `sed`.

```
mcmon/
├── go.mod
├── Makefile
├── cmd/mcmon/main.go                      # flags, wiring, --dump-json, tea.Program
├── internal/
│   ├── models/                            # pure data, no I/O, no internal imports
│   │   ├── opt.go system.go gpu.go process.go service.go dump.go
│   ├── collectors/
│   │   ├── runner.go                      # Collector[T], Update[T], Run[T]
│   │   ├── cpu/        (stat.go cpuinfo.go freq.go cache.go rapl.go cpu.go)
│   │   ├── memory/     (meminfo.go zram.go arc.go memory.go)
│   │   ├── disk/       (blockstat.go mounts.go disk.go)
│   │   ├── network/    (netstat.go kind.go network.go)
│   │   ├── process/    (stat.go status.go io.go maps.go process.go)   # reads /proc, NO gpu code
│   │   ├── service/    (service.go systemd.go openrc.go)              # interface + godbus impl
│   │   └── gpu/
│   │       ├── gpu.go registry.go         # GPUCollector, ProcessSampler, DRMBackend, Registry
│   │       ├── sysfsutil/                 # EnumerateDRM, hwmon finder, ReadInt/ReadString, pci.ids lookup
│   │       ├── drmfd/                     # parse.go tracker.go vendormap.go sweep.go
│   │       ├── nvidia/                    # nvidia_nvml.go (cgo) + nvidia_stub.go
│   │       ├── amd/                       # amd.go (sysfs/hwmon + DRMBackend)
│   │       └── intel/                     # intel.go xe.go i915.go memquery.go hwmon.go
│   ├── aggregator/
│   │   ├── gpufix.go                      # device-level fix-up (§1.5.4)
│   │   ├── apps.go                        # PrimaryPIDs, MergedUsage, AppStats
│   │   ├── build.go                       # Build(ProcessTable) = raw procs + GPU merge + apps
│   │   └── appmatch/                      # desktop.go exec.go cgroup.go match.go tables.go
│   └── tui/
│       ├── model.go keys.go styles.go spark.go
│       ├── performance.go                 # device list + detail panes
│       ├── apps.go processes.go services.go
│       └── format.go                      # bytes/rates/percent formatting
├── internal/testdata/
│   ├── fdinfo/                            # Appendix B fixtures
│   ├── proc/                              # fake /proc trees for collector tests (root dir injected)
│   └── sys/                               # fake /sys trees (root dir injected)
└── docs/SPEC.md                           # this file
```

Rules: (1) every collector takes its filesystem roots as constructor arguments (`ProcRoot`, `SysRoot`, default `/proc`, `/sys`) so tests run on fixture trees without root; (2) `internal/models` imports nothing from the module; (3) `internal/tui` imports `models` and `collectors` only (never a concrete collector); (4) `cmd/mcmon` is the only package that wires concrete collectors together.

### 2.4 GPU plugin design (mixed-vendor rigs)

Three adapters implement the same interface and run simultaneously. The unit of identity is the PCI address string, never a card index, so two identical Arc B60 cards (`xe`) coexist with an NVIDIA card with no collisions.

```
                         +------------------ Registry.Sample(now) ------------------+
                         |  goroutine per active GPUCollector     +  1 sweep goroutine|
                         v                                                           v
   nvidia.Collector   amd.Collector   intel.Collector                 drmfd sweep (/proc/*/fd, fdinfo)
   (NVML devices +    (sysfs/hwmon)   (sysfs/hwmon + ioctl)                       |
    NVML processes)        |               |                                      |
         |                 +---- DRMBackend (amd, intel) <---- records -----------+
         |                              Tracker.Observe -> Map -> per-PID usage
         +---- ProcessSampler ---------------------+
                                                   v
                       aggregator.FixDevice per device (§1.5.4) -> []models.GPUSnapshot
```

Contract (compile-verified code in §3.3):

- `GPUCollector{Vendor, Discover, SampleDevices, Close}` — mandatory for every vendor.
- `ProcessSampler` — only NVIDIA implements it (NVML supplies PIDs, memory, utilisation).
- `DRMBackend{Drivers, DeviceByPDev, Map}` — implemented by `amd` (`amdgpu`) and `intel` (`xe`, `i915`). The registry runs ONE fdinfo sweep for all DRM drivers per cycle and one shared `drmfd.Tracker`.
- `ErrVendorAbsent` from `Discover` means "nothing of this vendor here" and produces no warning and no UI row.

Detection (performed once in `Registry.Discover`, repeated on `SIGHUP`):

1. `sysfsutil.EnumerateDRM()` lists `/sys/class/drm/card<N>` (regex `^card[0-9]+$`) with `device/vendor`, `device/device`, driver (`basename(readlink(device/driver))`), PCI slot, render node. Vendor IDs: `0x10de` NVIDIA, `0x1002` AMD, `0x8086` Intel.
2. `amd` claims entries with driver `amdgpu`; `intel` claims vendor `0x8086` with driver `xe` or `i915`, `enable==1`; entries with other drivers (`nouveau`, `nvidia-drm` is claimed by `nvidia` through NVML, not by DRM) are ignored and reported once as warning `unsupported gpu driver <name> for <pci>`.
3. `nvidia.Discover` calls `nvml.Init()`. Any failure (library missing, driver not loaded, CGO off) returns `ErrVendorAbsent`.
4. Devices are keyed by lower-case PCI address. If NVML reports a device the DRM scan also lists (driver `nvidia`), the NVML entry wins and the DRM entry is dropped.

Degradation matrix (each row MUST be covered by a test or a documented manual check):

| Situation | Behaviour |
|---|---|
| No NVIDIA driver or library | `nvidia` returns `ErrVendorAbsent`; no warning; NVML never touched again. |
| Built with `CGO_ENABLED=0` or `-tags nonvml` | Stub collector; same as above. NVIDIA GPUs are simply not listed; print one `warnings.gpu` line `nvidia support not compiled in` ONLY if `/sys/bus/pci/drivers/nvidia` exists. |
| `amdgpu` card without `hwmon` | Device row shows utilisation/VRAM; temperature/power/fan/clock rows are `null`. |
| xe on kernel < 6.x without `drm-cycles-*` | Memory still attributed; per-process utilisation = `null`; device utilisation falls back to `null`; warning `xe fdinfo lacks drm-cycles`. |
| xe/i915 memory ioctl returns EPERM/`used==0` | Device `vram_used` = Σ per-process `drm-total-vram0`; flagged in `utilization_src`/warnings `vram_used_from_fdinfo`. |
| Other-user processes (EACCES on `fd/`) | Only own PIDs attributed; TUI banner `GPU attribution limited to current user`. |
| NVML call returns `ERROR_NOT_SUPPORTED` | That single field is `null`. |
| A GPU disappears (hot-unplug, driver reset) | `SampleDevices` omits it; Registry keeps the static entry marked `stale` for 3 cycles, then removes it. `[D]` |

### 2.5 NVIDIA build matrix

| Build | Command | Result |
|---|---|---|
| Default (needs gcc) | `go build -o mcmon ./cmd/mcmon` | go-nvml linked; runtime `dlopen`; absent library ⇒ vendor absent |
| No NVML | `go build -tags nonvml -o mcmon ./cmd/mcmon` or `CGO_ENABLED=0 go build ...` | stub (verified: both builds compile) |

Optional later work `[?]` (not part of the six phases): a CGO-free NVML path via `ebitengine/purego` would need hand-written bindings and struct layouts for about 25 NVML functions (`nvmlInit_v2`, `nvmlDeviceGetHandleByIndex_v2`, `nvmlDeviceGetUtilizationRates`, `nvmlDeviceGetMemoryInfo_v2`, `nvmlDeviceGetProcessUtilization`, …). The risk is ABI drift between driver generations, so the default stays go-nvml.

### 2.6 Privilege model

| Capability needed | For | Without it |
|---|---|---|
| none | `/proc/stat`, `meminfo`, `/sys/block`, `/sys/class/net`, `/sys/class/drm/*/device/*` busy/mem/clock files, hwmon temp/fan/power on most kernels, own-uid `/proc/<pid>/{io,fd,fdinfo,maps}`, D-Bus system bus reads | — |
| same uid or CAP_SYS_PTRACE | other users' `/proc/<pid>/{io,fd,fdinfo,maps,exe}` | their processes: `Valid=false` disk, no GPU attribution, `exe` empty |
| CAP_PERFMON or CAP_SYS_ADMIN | xe/i915 memory-usage fields via ioctl; `perf_event_open` PMU frequency | `used` unknown → fdinfo fallback |
| root | RAPL `energy_uj` on many kernels, some `hwmon energy*_input` | package/card power `null` |
| polkit (interactive) | start/stop/enable units | `ErrPermission`, shown in the TUI footer |

The program MUST run fully unprivileged and MUST NOT escalate by itself. The agent MUST NOT add `sudo`, `pkexec`, setuid or file capabilities to the build.

---

## 3. Core Data Models & Collector Interfaces

Every Go file in this section was compiled with Go 1.27.4 together with the tests in Appendix A (`go vet ./...`, `go test -race ./...` pass; `CGO_ENABLED=0 go build ./...` also passes). Create them VERBATIM, then extend. Fields whose value the kernel may not provide are `models.Opt[T]` and render as JSON `null`.

### 3.1 Models

#### `internal/models/opt.go`
```go
// internal/models/opt.go
// Package models holds immutable snapshot types shared by collectors, the
// aggregator, the JSON dumper and the TUI. No package under internal/models
// may import any other internal package.
package models

import "encoding/json"

// Opt is an optional value. Absent means "the kernel/driver did not tell us",
// which is NOT the same as zero.
type Opt[T any] struct {
	V  T
	OK bool
}

// Some returns a present value.
func Some[T any](v T) Opt[T] { return Opt[T]{V: v, OK: true} }

// None returns an absent value.
func None[T any]() Opt[T] { return Opt[T]{} }

// Or returns the value or def when absent.
func (o Opt[T]) Or(def T) T {
	if o.OK {
		return o.V
	}
	return def
}

// MarshalJSON renders absent values as null.
func (o Opt[T]) MarshalJSON() ([]byte, error) {
	if !o.OK {
		return []byte("null"), nil
	}
	return json.Marshal(o.V)
}

// UnmarshalJSON accepts null as absent.
func (o *Opt[T]) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		*o = Opt[T]{}
		return nil
	}
	o.OK = true
	return json.Unmarshal(b, &o.V)
}
```

#### `internal/models/system.go` (CPU, memory, disk, network)
```go
// internal/models/system.go
package models

import "time"

// CPUSnapshot mirrors magpie.cpu (types/src/cpu.proto) plus Go extras.
type CPUSnapshot struct {
	At              time.Time       `json:"at"`
	Name            string          `json:"name"`
	Sockets         int             `json:"sockets"`
	LogicalCPUs     int             `json:"logical_cpus"`
	UtilizationPct  float64         `json:"utilization_pct"`       // 0..100
	KernelPct       float64         `json:"kernel_pct"`            // 0..100
	PerThreadPct    []float64       `json:"per_thread_pct"`        // len == LogicalCPUs
	PerThreadKernel []float64       `json:"per_thread_kernel_pct"` // len == LogicalCPUs
	FreqMHz         Opt[float64]    `json:"freq_mhz"`
	FreqSource      string          `json:"freq_source"` // "cpufreq" | "cpuinfo" | "bogomips"
	BaseFreqMHz     Opt[float64]    `json:"base_freq_mhz"`
	Governor        Opt[string]     `json:"governor"`
	ScalingDriver   Opt[string]     `json:"scaling_driver"`
	EPP             Opt[string]     `json:"epp"`
	TempC           Opt[float64]    `json:"temp_c"`
	PowerW          Opt[float64]    `json:"power_w"`
	Virtualization  Opt[string]     `json:"virtualization"`
	IsVM            bool            `json:"is_vm"`
	L1Bytes         Opt[uint64]     `json:"l1_bytes"`
	L2Bytes         Opt[uint64]     `json:"l2_bytes"`
	L3Bytes         Opt[uint64]     `json:"l3_bytes"`
	L4Bytes         Opt[uint64]     `json:"l4_bytes"`
	Processes       int             `json:"processes"`
	Threads         int             `json:"threads"`
	Handles         Opt[uint64]     `json:"handles"`
	UptimeSeconds   uint64          `json:"uptime_s"`
	LoadAvg         [3]Opt[float64] `json:"load_avg"` // 1, 5, 15 min; spec extension (not in Magpie)
}

// MemorySnapshot mirrors magpie.memory plus the client composition formulas.
type MemorySnapshot struct {
	At             time.Time   `json:"at"`
	Total          uint64      `json:"total"`
	Available      uint64      `json:"available"`
	Free           uint64      `json:"free"`
	Used           uint64      `json:"used"`     // Total - Available (see spec 1.2)
	Modified       uint64      `json:"modified"` // min(Dirty, Total-Used)
	Standby        uint64      `json:"standby"`  // saturating(Total-Free-Used-Modified)
	Buffers        uint64      `json:"buffers"`
	Cached         uint64      `json:"cached"`
	Dirty          uint64      `json:"dirty"`
	SwapTotal      uint64      `json:"swap_total"`
	SwapUsed       uint64      `json:"swap_used"`
	ZramOrig       uint64      `json:"zram_orig"`
	ZramCompr      uint64      `json:"zram_compr"`
	Zswap          uint64      `json:"zswap"`
	Zswapped       uint64      `json:"zswapped"`
	ARCUsed        Opt[uint64] `json:"arc_used"`
	HugePagesTotal uint64      `json:"hugepages_total"`
	HugePagesFree  uint64      `json:"hugepages_free"`
}

// DiskSnapshot is one block device.
type DiskSnapshot struct {
	ID            string      `json:"id"` // "nvme0n1"
	Model         Opt[string] `json:"model"`
	Kind          string      `json:"kind"` // nvme|ssd|hdd|mmc|floppy|optical|unknown
	CapacityBytes Opt[uint64] `json:"capacity_bytes"`
	BusyPct       float64     `json:"busy_pct"`
	ReadBps       float64     `json:"read_bps"`
	WriteBps      float64     `json:"write_bps"`
	ReadTotal     uint64      `json:"read_total"`
	WriteTotal    uint64      `json:"write_total"`
	ResponseMs    float64     `json:"response_ms"`
	Mounts        []string    `json:"mounts,omitempty"`
}

// NetSnapshot is one network interface.
type NetSnapshot struct {
	Name         string      `json:"name"`
	Kind         string      `json:"kind"`
	RxBps        float64     `json:"rx_bps"`
	TxBps        float64     `json:"tx_bps"`
	RxTotal      uint64      `json:"rx_total"`
	TxTotal      uint64      `json:"tx_total"`
	LinkSpeedBps Opt[uint64] `json:"link_speed_bps"` // Mbit/s*1e6/8
	Addrs        []string    `json:"addrs,omitempty"`
}
```

Note: `CPUSnapshot.LoadAvg` (from `/proc/loadavg`) is a spec extension; Magpie's CPU message has no load average.

#### `internal/models/gpu.go`
```go
// internal/models/gpu.go
package models

import "time"

// Vendor identifies the backend that owns a device.
type Vendor string

const (
	VendorNVIDIA Vendor = "nvidia"
	VendorAMD    Vendor = "amd"
	VendorIntel  Vendor = "intel"
)

// GPUKind is the per-process engine class (magpie.gpus.GpuProcess.kind).
type GPUKind uint8

const (
	KindNone             GPUKind = 0
	KindGraphical        GPUKind = 1
	KindCompute          GPUKind = 2
	KindGraphicalCompute GPUKind = KindGraphical | KindCompute
)

// GPUStatic is discovered once.
type GPUStatic struct {
	ID                 string      `json:"id"` // lower-case PCI address "0000:03:00.0"
	Vendor             Vendor      `json:"vendor"`
	Driver             string      `json:"driver"` // nvidia|amdgpu|xe|i915
	Name               string      `json:"name"`
	VendorID           uint16      `json:"vendor_id"`
	DeviceID           uint16      `json:"device_id"`
	Integrated         bool        `json:"integrated"`
	CardPath           Opt[string] `json:"card_path"` // /sys/class/drm/cardN/device
	RenderNode         Opt[string] `json:"render_node"`
	EncodeDecodeShared bool        `json:"encode_decode_shared"`
	MaxPCIeGen         Opt[int]    `json:"max_pcie_gen"`
	MaxPCIeLanes       Opt[int]    `json:"max_pcie_lanes"`
}

// GPUDynamic is the device-level sample (magpie.gpus.Gpu dynamic fields).
type GPUDynamic struct {
	ID             string       `json:"id"`
	At             time.Time    `json:"at"`
	UtilizationPct Opt[float64] `json:"utilization_pct"`
	EncoderPct     Opt[float64] `json:"encoder_pct"`
	DecoderPct     Opt[float64] `json:"decoder_pct"`
	ClockMHz       Opt[float64] `json:"clock_mhz"`
	MaxClockMHz    Opt[float64] `json:"max_clock_mhz"`
	MemClockMHz    Opt[float64] `json:"mem_clock_mhz"`
	MaxMemClockMHz Opt[float64] `json:"max_mem_clock_mhz"`
	TempC          Opt[float64] `json:"temp_c"`
	PowerW         Opt[float64] `json:"power_w"`
	MaxPowerW      Opt[float64] `json:"max_power_w"`
	FanPct         Opt[float64] `json:"fan_pct"`
	FanRPM         Opt[float64] `json:"fan_rpm"`
	VRAMTotal      Opt[uint64]  `json:"vram_total"`
	VRAMUsed       Opt[uint64]  `json:"vram_used"`
	GTTTotal       Opt[uint64]  `json:"gtt_total"`
	GTTUsed        Opt[uint64]  `json:"gtt_used"`
	PCIeGen        Opt[int]     `json:"pcie_gen"`
	PCIeLanes      Opt[int]     `json:"pcie_lanes"`
	PCIeRxKiBs     Opt[float64] `json:"pcie_rx_kibs"`
	PCIeTxKiBs     Opt[float64] `json:"pcie_tx_kibs"`
	UtilizationSrc string       `json:"utilization_src"` // "device"|"process_sum"|"max(device,process_sum)"
}

// GPUProcessUsage is one PID on one device (magpie.gpus.GpuProcess).
type GPUProcessUsage struct {
	PID         uint32       `json:"pid"`
	Kind        GPUKind      `json:"kind"`
	MemoryBytes Opt[uint64]  `json:"memory_bytes"`
	GPUPct      Opt[float64] `json:"gpu_pct"`
	EncodePct   Opt[float64] `json:"encode_pct"`
	DecodePct   Opt[float64] `json:"decode_pct"`
	Valid       bool         `json:"valid"` // false on first sight of a client (no delta yet)
}

// GPUSnapshot is the unified multi-vendor view handed to the TUI.
type GPUSnapshot struct {
	Static  GPUStatic                  `json:"static"`
	Dynamic GPUDynamic                 `json:"dynamic"`
	Procs   map[uint32]GPUProcessUsage `json:"procs"`
}
```

#### `internal/models/process.go`
```go
// internal/models/process.go
package models

import "time"

// ProcState is the /proc/<pid>/stat state letter, decoded.
type ProcState string

const (
	StateRunning   ProcState = "running"
	StateSleeping  ProcState = "sleeping"
	StateDiskSleep ProcState = "sleeping_uninterruptible"
	StateZombie    ProcState = "zombie"
	StateStopped   ProcState = "stopped"
	StateTracing   ProcState = "tracing"
	StateDead      ProcState = "dead"
	StateWakeKill  ProcState = "wakekill"
	StateWaking    ProcState = "waking"
	StateParked    ProcState = "parked"
	StateUnknown   ProcState = "unknown"
)

// UsageStats mirrors magpie.processes.ProcessUsageStats. CPU is already
// normalised per --cpu-scale (machine: 0..100 total; core: 0..100*ncpu).
type UsageStats struct {
	CPUPct      float64 `json:"cpu_pct"`
	MemoryBytes uint64  `json:"memory_bytes"`
	SwapBytes   uint64  `json:"swap_bytes"`
	DiskBps     float64 `json:"disk_bps"`
	GPUPct      float64 `json:"gpu_pct"`       // sum across ALL GPUs and vendors
	GPUMemBytes uint64  `json:"gpu_mem_bytes"` // sum across ALL GPUs and vendors
}

// Merge adds o into s (types/src/processes.rs ProcessUsageStats::merge).
func (s *UsageStats) Merge(o UsageStats) {
	s.CPUPct += o.CPUPct
	s.MemoryBytes += o.MemoryBytes
	s.SwapBytes += o.SwapBytes
	s.DiskBps += o.DiskBps
	s.GPUPct += o.GPUPct
	s.GPUMemBytes += o.GPUMemBytes
}

// Process mirrors magpie.processes.Process.
type Process struct {
	PID        uint32     `json:"pid"`
	Parent     uint32     `json:"parent"`
	Name       string     `json:"name"`
	Cmd        []string   `json:"cmd"`
	Exe        string     `json:"exe"`
	State      ProcState  `json:"state"`
	StartTicks uint64     `json:"start_ticks"` // stat field 22; PID-reuse guard
	TaskCount  uint32     `json:"task_count"`
	Children   []uint32   `json:"children"`
	Usage      UsageStats `json:"usage"`
	Valid      bool       `json:"valid"` // false on first sight: CPU/disk deltas not yet known
}

// App mirrors magpie.apps.App plus the aggregated stats.
type App struct {
	ID      string     `json:"id"` // desktop id without ".desktop"
	Name    string     `json:"name"`
	Command string     `json:"command"` // canonical Exec path or ""
	PIDs    []uint32   `json:"pids"`    // sorted ascending
	Primary []uint32   `json:"primary"`
	Source  string     `json:"source"` // "cgroup" | "exe"
	Usage   UsageStats `json:"usage"`
}

// ProcessTable is one consistent process snapshot.
type ProcessTable struct {
	At    time.Time           `json:"at"`
	Procs map[uint32]*Process `json:"procs"`
	Apps  []App               `json:"apps"`
}
```

#### `internal/models/service.go`
```go
// internal/models/service.go
package models

// ServiceScope says which D-Bus instance owns the unit.
type ServiceScope string

const (
	ScopeSystem ServiceScope = "system"
	ScopeUser   ServiceScope = "user"
)

// Service mirrors magpie.services.Service.
type Service struct {
	ID          uint64          `json:"id"` // FNV-1a64(scope + "\x00" + unit object path)
	Scope       ServiceScope    `json:"scope"`
	Name        string          `json:"name"` // "sshd.service"
	Description Opt[string]     `json:"description"`
	Enabled     bool            `json:"enabled"`
	Running     bool            `json:"running"`
	Failed      bool            `json:"failed"`
	ActiveState string          `json:"active_state"`
	LoadState   string          `json:"load_state"`
	PID         Opt[uint32]     `json:"pid"`
	User        Opt[string]     `json:"user"`
	Group       Opt[string]     `json:"group"`
	FilePath    Opt[string]     `json:"file_path"`
	Usage       Opt[UsageStats] `json:"usage"` // merged stats of MainPID subtree
}
```

#### `internal/models/dump.go` (the `--dump-json` contract)
```go
// internal/models/dump.go
package models

import "time"

// Dump is the exact document printed by `--dump-json`.
// Field order and names are a stable contract used by the acceptance tests.
type Dump struct {
	SchemaVersion int                 `json:"schema_version"` // 1
	At            time.Time           `json:"at"`
	Hostname      string              `json:"hostname"`
	Kernel        string              `json:"kernel"`
	CPU           *CPUSnapshot        `json:"cpu,omitempty"`
	Memory        *MemorySnapshot     `json:"memory,omitempty"`
	Disks         []DiskSnapshot      `json:"disks,omitempty"`
	Networks      []NetSnapshot       `json:"networks,omitempty"`
	GPUs          []GPUSnapshot       `json:"gpus,omitempty"`
	Processes     *ProcessTable       `json:"processes,omitempty"`
	Services      []Service           `json:"services,omitempty"`
	Warnings      map[string][]string `json:"warnings,omitempty"` // domain -> messages
	Bindings      map[string][]string `json:"bindings,omitempty"` // device ID -> sysfs/hwmon files actually bound
}
```

### 3.2 Generic collector runner

All domains share one contract. `Collect` receives a monotonic timestamp and returns an immutable snapshot; the collector keeps its own previous sample. The runner publishes through a capacity-1 channel with latest-wins semantics so a slow UI never blocks sampling and never accumulates a backlog.

#### `internal/collectors/runner.go`
```go
// internal/collectors/runner.go
// Package collectors defines the generic collector contract and the runner
// that drives every domain on its own goroutine.
package collectors

import (
	"context"
	"time"
)

// Collector produces one immutable snapshot of type T per call. It keeps its
// own previous-sample state; Collect is never called concurrently on the same
// instance. The first call returns a snapshot with all rates at zero.
type Collector[T any] interface {
	Name() string
	Collect(ctx context.Context, now time.Time) (T, error)
}

// Update is what the runner publishes. Err is non-nil only for hard failures;
// partial data is returned in Snap together with Warnings.
type Update[T any] struct {
	Name     string
	Snap     T
	Warnings []string
	Err      error
	Seq      uint64
	At       time.Time
}

// Warner is optionally implemented by a Collector to expose non-fatal issues
// accumulated during the last Collect (EACCES, parse errors, ...).
type Warner interface{ TakeWarnings() []string }

// Run ticks c every interval until ctx is cancelled and sends Updates on out
// WITHOUT blocking: if the consumer is slow the previous undelivered update is
// replaced (latest-wins). out MUST have capacity 1.
func Run[T any](ctx context.Context, c Collector[T], interval time.Duration, out chan Update[T]) {
	t := time.NewTicker(interval)
	defer t.Stop()
	var seq uint64
	emit := func() {
		now := time.Now()
		snap, err := c.Collect(ctx, now)
		if ctx.Err() != nil {
			return
		}
		seq++
		u := Update[T]{Name: c.Name(), Snap: snap, Err: err, Seq: seq, At: now}
		if w, ok := c.(Warner); ok {
			u.Warnings = w.TakeWarnings()
		}
		select {
		case out <- u:
		default: // consumer behind: drop the stale update, keep the newest
			select {
			case <-out:
			default:
			}
			select {
			case out <- u:
			default:
			}
		}
	}
	emit() // immediate first sample so the UI is not empty for one interval
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			emit()
		}
	}
}
```

Domain constructors (SIGNATURES, to be created in the listed phase; not compiled here):

```go
// Phase 1
cpu.New(cpu.Options{ProcRoot, SysRoot string}) collectors.Collector[models.CPUSnapshot]
memory.New(memory.Options{ProcRoot, SysRoot string}) collectors.Collector[models.MemorySnapshot]
disk.New(disk.Options{ProcRoot, SysRoot string}) collectors.Collector[[]models.DiskSnapshot]
network.New(network.Options{SysRoot string}) collectors.Collector[[]models.NetSnapshot]
// Phase 2/3
gpu.NewRegistry(sweeper gpu.FdinfoSweeper, cs ...gpu.GPUCollector) *gpu.Registry   // adapter -> Collector[[]models.GPUSnapshot] in cmd/
// Phase 4
process.New(process.Options{ProcRoot string; Workers int; CPUScale string /*"machine"|"core"*/;
        GPU func() []models.GPUSnapshot}) collectors.Collector[map[uint32]*models.Process]
aggregator.Build(procs map[uint32]*models.Process, gpus []models.GPUSnapshot, apps *appmatch.Matcher, now time.Time) models.ProcessTable
// Phase 5
service.NewSystemd(service.Options{}) service.Collector
```

### 3.3 GPU contracts and registry

#### `internal/collectors/gpu/gpu.go`
```go
// internal/collectors/gpu/gpu.go
// Package gpu defines the vendor-adapter contract and the registry that runs
// every present vendor in parallel.
package gpu

import (
	"context"
	"errors"
	"time"

	"github.com/example/mcmon/internal/collectors/gpu/drmfd"
	"github.com/example/mcmon/internal/models"
)

// ErrVendorAbsent is returned by Discover when the vendor stack is not present
// (no NVML library, no amdgpu/xe/i915 device). The registry treats it as
// "vendor not available", NOT as a failure.
var ErrVendorAbsent = errors.New("gpu vendor absent")

// GPUCollector is implemented once per vendor: nvidia, amd, intel.
// Implementations own their file descriptors / library handles.
// All methods MUST honour ctx cancellation and MUST NOT panic when a sysfs file
// is missing: absent data is models.None().
type GPUCollector interface {
	// Vendor identifies the implementation.
	Vendor() models.Vendor
	// Discover enumerates devices owned by this vendor. Called once at start and
	// again on SIGHUP / hot-plug. Return ErrVendorAbsent when nothing is present.
	Discover(ctx context.Context) ([]models.GPUStatic, error)
	// SampleDevices returns one dynamic sample per discovered device. now is the
	// monotonic timestamp taken by the registry before any collector runs.
	SampleDevices(ctx context.Context, now time.Time) ([]models.GPUDynamic, error)
	// Close releases handles (NVML shutdown, ioctl fds).
	Close() error
}

// ProcessSampler is implemented by collectors that have their OWN per-process
// source (NVIDIA via NVML). The returned map is keyed by device ID, then PID.
type ProcessSampler interface {
	SampleProcesses(ctx context.Context, now time.Time) (map[string]map[uint32]models.GPUProcessUsage, error)
}

// DRMBackend is implemented by DRM-based collectors (amd, intel). The
// registry owns ONE shared fdinfo sweep per cycle and hands each record to the
// backend whose Drivers() contains rec.Driver.
type DRMBackend interface {
	// Drivers returns the fdinfo drm-driver values handled, e.g. {"amdgpu"} or {"xe","i915"}.
	Drivers() []string
	// DeviceByPDev resolves a drm-pdev value to a device ID and its integrated flag.
	DeviceByPDev(pdev string) (id string, integrated bool, ok bool)
	// Map converts a tracker result into the unified per-process shape.
	Map(rec drmfd.Record, res drmfd.Result, integrated bool) models.GPUProcessUsage
}
```

#### `internal/collectors/gpu/registry.go`
```go
// internal/collectors/gpu/registry.go
package gpu

import (
	"context"
	"errors"
	"sort"
	"sync"
	"time"

	"github.com/example/mcmon/internal/aggregator"
	"github.com/example/mcmon/internal/collectors/gpu/drmfd"
	"github.com/example/mcmon/internal/models"
)

// FdinfoItem is one parsed DRM fdinfo record attributed to a PID.
type FdinfoItem struct {
	PID uint32
	Rec drmfd.Record
}

// FdinfoSweeper walks /proc once per cycle for ALL DRM devices.
type FdinfoSweeper interface {
	Sweep(ctx context.Context, now time.Time) ([]FdinfoItem, error)
}

// Registry runs every present vendor in parallel and merges the result.
type Registry struct {
	collectors []GPUCollector
	sweeper    FdinfoSweeper // may be nil: no DRM attribution
	tracker    *drmfd.Tracker
	statics    map[string]models.GPUStatic
	owner      map[string]GPUCollector // device ID -> collector
	active     []GPUCollector          // collectors whose Discover succeeded
	Warnings   []string
}

// NewRegistry builds a registry. Order of collectors is irrelevant.
func NewRegistry(sw FdinfoSweeper, cs ...GPUCollector) *Registry {
	return &Registry{collectors: cs, sweeper: sw, tracker: drmfd.NewTracker(),
		statics: map[string]models.GPUStatic{}, owner: map[string]GPUCollector{}}
}

// Discover probes every collector. ErrVendorAbsent is not a warning.
func (r *Registry) Discover(ctx context.Context) {
	for _, c := range r.collectors {
		devs, err := c.Discover(ctx)
		if err != nil {
			if !errors.Is(err, ErrVendorAbsent) {
				r.Warnings = append(r.Warnings, string(c.Vendor())+": "+err.Error())
			}
			continue
		}
		if len(devs) == 0 {
			continue
		}
		r.active = append(r.active, c)
		for _, d := range devs {
			r.statics[d.ID], r.owner[d.ID] = d, c
		}
	}
}

// Sample takes one unified snapshot. Vendors run concurrently; the fdinfo sweep
// runs concurrently with them.
func (r *Registry) Sample(ctx context.Context, now time.Time) []models.GPUSnapshot {
	var (
		mu       sync.Mutex
		wg       sync.WaitGroup
		dynamics = map[string]models.GPUDynamic{}
		procs    = map[string]map[uint32]models.GPUProcessUsage{}
		items    []FdinfoItem
	)
	warn := func(s string) { mu.Lock(); r.Warnings = append(r.Warnings, s); mu.Unlock() }
	for _, c := range r.active {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ds, err := c.SampleDevices(ctx, now)
			if err != nil {
				warn(string(c.Vendor()) + " devices: " + err.Error())
			}
			mu.Lock()
			for _, d := range ds {
				dynamics[d.ID] = d
			}
			mu.Unlock()
			if ps, ok := c.(ProcessSampler); ok {
				m, err := ps.SampleProcesses(ctx, now)
				if err != nil {
					warn(string(c.Vendor()) + " processes: " + err.Error())
				}
				mu.Lock()
				for id, pm := range m {
					procs[id] = pm
				}
				mu.Unlock()
			}
		}()
	}
	if r.sweeper != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			it, err := r.sweeper.Sweep(ctx, now)
			if err != nil {
				warn("fdinfo sweep: " + err.Error())
			}
			mu.Lock()
			items = it
			mu.Unlock()
		}()
	}
	wg.Wait()

	// Attribute fdinfo records (single goroutine owns the tracker).
	for _, it := range items {
		var be DRMBackend
		for _, c := range r.active {
			if b, ok := c.(DRMBackend); ok && contains(b.Drivers(), it.Rec.Driver) {
				be = b
				break
			}
		}
		if be == nil {
			continue
		}
		id, integrated, ok := be.DeviceByPDev(it.Rec.PDev)
		if !ok {
			continue
		}
		res := r.tracker.Observe(now, it.PID, it.Rec)
		if res.Skip {
			continue
		}
		u := be.Map(it.Rec, res, integrated)
		u.PID = it.PID
		if procs[id] == nil {
			procs[id] = map[uint32]models.GPUProcessUsage{}
		}
		procs[id][it.PID] = mergeUsage(procs[id][it.PID], u)
	}
	r.tracker.EndCycle()

	out := make([]models.GPUSnapshot, 0, len(r.statics))
	for id, st := range r.statics {
		d := dynamics[id]
		d.ID, d.At = id, now
		aggregator.FixDevice(&d, procs[id])
		out = append(out, models.GPUSnapshot{Static: st, Dynamic: d, Procs: procs[id]})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Static.ID < out[j].Static.ID })
	return out
}

// Close closes all collectors.
func (r *Registry) Close() {
	for _, c := range r.collectors {
		_ = c.Close()
	}
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func addOpt(a, b models.Opt[float64]) models.Opt[float64] {
	if !a.OK && !b.OK {
		return a
	}
	v := a.Or(0) + b.Or(0)
	if v > 100 {
		v = 100
	}
	return models.Some(v)
}

// mergeUsage sums two clients of the SAME pid on the SAME device
// (a process with two distinct DRM clients, e.g. two GL contexts).
func mergeUsage(a, b models.GPUProcessUsage) models.GPUProcessUsage {
	if a.PID == 0 && !a.Valid && !a.MemoryBytes.OK {
		return b
	}
	a.Kind |= b.Kind
	a.Valid = a.Valid || b.Valid
	a.GPUPct, a.EncodePct, a.DecodePct = addOpt(a.GPUPct, b.GPUPct), addOpt(a.EncodePct, b.EncodePct), addOpt(a.DecodePct, b.DecodePct)
	if a.MemoryBytes.OK || b.MemoryBytes.OK {
		a.MemoryBytes = models.Some(a.MemoryBytes.Or(0) + b.MemoryBytes.Or(0))
	}
	return a
}
```

Design notes for the registry (normative):

1. `Sample` runs every active vendor's `SampleDevices` (and `SampleProcesses` if implemented) in its own goroutine plus ONE fdinfo sweep goroutine; all are joined before attribution. The shared `drmfd.Tracker` is touched only from the calling goroutine (no locks needed).
2. The sweeper returns raw records only. All counter math lives in `drmfd.Tracker` so it is testable without `/proc`.
3. Two distinct DRM clients owned by one PID on one device are summed (`mergeUsage`), percentages clamped to 100. A duplicated fd (same `(pdev, client-id)`) is skipped before it reaches `mergeUsage`.
4. `FixDevice` (§1.5.4) is applied last, per device, using only that device's per-PID map.
5. Output is sorted by PCI address for deterministic JSON.

The fdinfo parser, per-client tracker and per-vendor mappers are in Appendix A.1–A.3; the NVIDIA collector in A.4.

### 3.4 Aggregation contracts

`internal/aggregator/apps.go` (Appendix A.6) implements `PrimaryPIDs`, `MergedUsage` and `AppStats` exactly as §1.11 step 3, with the `[D]` de-duplication. `aggregator.Build` (Phase 4) performs, in this order:

1. For every PID and every GPU: `Usage.GPUPct += proc.GPUPct.Or(0)`; `Usage.GPUMemBytes += proc.MemoryBytes.Or(0)` (§1.10 GPU merge, no clamp).
2. Cgroup matching, then executable matching (§1.11) → `[]App{ID,Name,Command,PIDs,Source}`.
3. For every app: `Primary, Usage = AppStats(procs, app.PIDs)`.
4. Return `ProcessTable{At, Procs, Apps}`.

### 3.5 Services contract

#### `internal/collectors/service/service.go`
```go
// internal/collectors/service/service.go
// Package service defines the systemd services collector contract.
package service

import (
	"context"

	"github.com/example/mcmon/internal/collectors"
	"github.com/example/mcmon/internal/models"
)

// Action is a unit control verb.
type Action string

const (
	ActionStart   Action = "start"
	ActionStop    Action = "stop"
	ActionRestart Action = "restart"
	ActionEnable  Action = "enable"
	ActionDisable Action = "disable"
)

// Collector lists services and controls them over D-Bus.
type Collector interface {
	collectors.Collector[[]models.Service]
	// Do performs an action. It MUST pass dbus.FlagAllowInteractiveAuthorization
	// so polkit can prompt; a polkit denial returns ErrPermission.
	Do(ctx context.Context, svc models.Service, a Action) error
	// Logs returns at most n recent journal lines of the unit (n <= 5 by default).
	Logs(ctx context.Context, svc models.Service, n int) ([]string, error)
	// Changes fires when UnitFilesChanged / Reloading / PropertiesChanged require a refresh
	// sooner than the poll interval. Nil when D-Bus is unavailable.
	Changes() <-chan struct{}
}
```

### 3.6 Concurrency and polling architecture

Goroutines (all started in `cmd/mcmon/main.go`, all stop on `ctx.Done()`):

| Goroutine | Interval | Output (cap-1 channel, latest-wins) |
|---|---|---|
| `cpu` | `--interval` (default 1 s) | `Update[CPUSnapshot]` |
| `memory` | 1 s | `Update[MemorySnapshot]` |
| `disk` | 1 s | `Update[[]DiskSnapshot]` |
| `network` | 1 s | `Update[[]NetSnapshot]` |
| `gpu` | 1 s | `Update[[]GPUSnapshot]`; also stores the newest value in an `atomic.Pointer[[]models.GPUSnapshot]` read by `process` |
| `process` | 1 s | `Update[models.ProcessTable]`; inside `Collect` it reads the atomic GPU pointer (≤ 1 s stale, same as Magpie's cache) |
| `service` | 5 s poll + immediate on `Changes()` | `Update[[]Service]` |
| `fdinfo workers` | inside `gpu` tick | `min(4, GOMAXPROCS)` goroutines sharding PIDs; joined before the tick returns |
| `appmatch watcher` | event driven | invalidates the installed-apps cache (fsnotify, or mtime poll every 5 s) |

Rules:

1. Time base: `now := time.Now()` captured once per tick by the runner and passed to `Collect`; rate = Δcounter / `now.Sub(prev).Seconds()` (monotonic). Never use the nominal interval.
2. Context: collectors check `ctx.Err()` between PIDs/devices and return early. On quit, `main` cancels the context, waits on a `sync.WaitGroup` with a 2 s timeout, then calls `Registry.Close()` (NVML shutdown).
3. Bubble Tea bridge: the TUI never reads shared memory. For each feed it holds a command `func() tea.Msg { return Msg(<-ch) }` created by `tui.wait` and re-armed in `Update` after each message (pattern compiled in §3.7). This keeps `Update` non-blocking and lets Bubble Tea own the goroutine.
4. Render cadence: the TUI redraws only on data or input messages; no `tea.Tick` for polling.
5. fdinfo overhead budget `[D]`: (a) `Readlink` on `/proc/<pid>/fd/<n>` before any `stat`; (b) per-worker 8 KiB buffer; (c) skip PIDs that returned EACCES until they exit; (d) `--gpu-rescan-idle N` (default 3): a PID that had zero DRM fds in its last sweep is rescanned only every Nth sweep, bounding discovery latency to N seconds; (e) `--gpu-proc-every N` (default 1) throttles the whole sweep. Target on a 1000-PID, 8000-fd system: a sweep ≤ 60 ms and ≤ 3 % of one core at 1 Hz (measure with `go test -bench`, report in the PR).
6. Backpressure: never `chan <-` without the non-blocking pattern in `Run`. Never spawn a goroutine per PID; use fixed worker pools.
7. Shutdown on `SIGINT`/`SIGTERM` restores the terminal (Bubble Tea does this when `tea.Quit` is returned or the program context is cancelled).

### 3.7 TUI skeleton (Bubble Tea v2, compile-verified)

#### `internal/tui/model.go`
```go
// internal/tui/model.go
// Package tui is the Bubble Tea v2 front-end. It never reads /proc or /sys.
package tui

import (
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/example/mcmon/internal/collectors"
	"github.com/example/mcmon/internal/models"
)

// Msg types: one per domain. They wrap collectors.Update so the TUI can show
// warnings next to the data.
type (
	CPUMsg  collectors.Update[models.CPUSnapshot]
	MemMsg  collectors.Update[models.MemorySnapshot]
	ProcMsg collectors.Update[models.ProcessTable]
)

// Feeds groups the channels created in main().
type Feeds struct {
	CPU  chan collectors.Update[models.CPUSnapshot]
	Mem  chan collectors.Update[models.MemorySnapshot]
	Proc chan collectors.Update[models.ProcessTable]
}

// wait returns a Cmd that blocks (in Bubble Tea's own goroutine) until the next
// update arrives, converts it to a tea.Msg, and is re-armed by Update.
func wait[T any, M tea.Msg](ch <-chan collectors.Update[T], conv func(collectors.Update[T]) M) tea.Cmd {
	return func() tea.Msg { return conv(<-ch) }
}

// Model is the root model.
type Model struct {
	feeds  Feeds
	cpu    models.CPUSnapshot
	width  int
	height int
	tab    int
}

// New builds the root model.
func New(f Feeds) Model { return Model{feeds: f} }

// Init arms one waiter per feed.
func (m Model) Init() tea.Cmd {
	return tea.Batch(
		wait(m.feeds.CPU, func(u collectors.Update[models.CPUSnapshot]) tea.Msg { return CPUMsg(u) }),
	)
}

// Update handles input and data.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case tea.KeyPressMsg:
		switch msg.String() {
		case "q", "ctrl+c":
			return m, tea.Quit
		case "tab":
			m.tab = (m.tab + 1) % 3
		}
	case CPUMsg:
		m.cpu = msg.Snap
		return m, wait(m.feeds.CPU, func(u collectors.Update[models.CPUSnapshot]) tea.Msg { return CPUMsg(u) })
	}
	return m, nil
}

// View renders. In Bubble Tea v2 View returns tea.View and screen options are
// declared on it.
func (m Model) View() tea.View {
	s := lipgloss.NewStyle().Bold(true).Render("mcmon") + "\n"
	v := tea.NewView(s)
	v.AltScreen = true
	return v
}
```

#### `cmd/mcmon/main.go` (wiring pattern; replace `nopCPU` in Phase 1)
```go
// cmd/mcmon/main.go
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/example/mcmon/internal/collectors"
	"github.com/example/mcmon/internal/models"
	"github.com/example/mcmon/internal/tui"
)

type nopCPU struct{}

func (nopCPU) Name() string { return "cpu" }
func (nopCPU) Collect(context.Context, time.Time) (models.CPUSnapshot, error) {
	return models.CPUSnapshot{}, nil
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	f := tui.Feeds{CPU: make(chan collectors.Update[models.CPUSnapshot], 1)}
	go collectors.Run[models.CPUSnapshot](ctx, nopCPU{}, time.Second, f.CPU)
	if _, err := tea.NewProgram(tui.New(f), tea.WithContext(ctx)).Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
```

Phase 6 extends `Feeds` with one channel per domain and one `case XMsg:` per feed using the same re-arm pattern.


---

## 4. Phased Implementation Plan (Agent Execution Guide)

### 4.0 Rules for every phase

1. Work on a branch `phase-N`; commit when the phase's gate passes; do not start phase N+1 before the gate of phase N is green.
2. Gate (run from repo root, ALL must succeed): `gofmt -l . | (! grep .)`, `go vet ./...`, `go build ./...`, `CGO_ENABLED=0 go build ./...`, `go test -race ./...`.
3. Files marked VERBATIM come from Appendix A / §3 of this document: create them byte-for-byte, then run their tests. They were compiled and tested; do not "improve" them.
4. Every collector takes `ProcRoot`/`SysRoot` and is tested against fixture trees under `internal/testdata/`. No test may read the real `/proc` or `/sys` except tests named `TestLive*`, which MUST `t.Skip` when the file is absent.
5. A missing or unreadable file yields `Opt.None()` plus a warning string; it never aborts the snapshot or panics (§0.4).
6. Tolerance for live parity checks against Mission Center, `nvtop`, `nvidia-smi`, `free`, `iostat`: ±2 percentage points for percentages, ±1 % for byte totals, ±5 % for rates (timing differs).
7. The prompts below are written for Hermes (or any coding agent) and are copy-paste ready. Replace `<REPO>` with the module root. Each prompt assumes this whole document is available as `docs/SPEC.md`.

Common flags implemented in Phase 1 and extended later (the `--dump-json` contract):

| Flag | Meaning |
|---|---|
| `--dump-json` | Take two samples `--interval` apart (default 1 s), print the second as one `models.Dump` JSON document (indent 2) and exit 0. No TTY required. |
| `--only=cpu,memory,disk,network,gpu,processes,apps,services` | Restrict domains (default: all). |
| `--interval=1s` | Sampling interval. |
| `--proc-root=/proc` `--sys-root=/sys` | Filesystem roots (testing). |
| `--cpu-scale=machine\|core` | Process CPU normalisation (default `machine`, §1.10). |
| `--gpu-proc-every=N` `--gpu-rescan-idle=N` | fdinfo throttles (defaults 1 and 3). |
| `--version` | Print version. |

---

### Phase 1 — Scaffold + `/proc` CPU, Memory, Disk, Network

**Goal.** Compilable module, models, runner, four hardware collectors, `--dump-json`.

**Create**

- `go.mod` (`go 1.27`), `Makefile` (targets `build`, `test`, `vet`, `gate`), `.gitignore`.
- VERBATIM: `internal/models/{opt,system,gpu,process,service,dump}.go`, `internal/collectors/runner.go` (§3.1–3.2).
- `internal/collectors/cpu/{stat.go,cpuinfo.go,freq.go,cache.go,rapl.go,cpu.go,cpu_test.go}` — §1.1.
- `internal/collectors/memory/{meminfo.go,zram.go,arc.go,memory.go,memory_test.go}` — §1.2.
- `internal/collectors/disk/{blockstat.go,mounts.go,disk.go,disk_test.go}` — §1.3.
- `internal/collectors/network/{netstat.go,kind.go,network.go,network_test.go}` — §1.4.
- `cmd/mcmon/main.go`: flag parsing; synchronous `--dump-json` path; otherwise start runners and a placeholder TUI (the §3.7 skeleton is fine).
- `internal/testdata/proc/` and `internal/testdata/sys/` fixtures below.

**Implementation rules (beyond §1.1–1.4)**

- All counter deltas saturating; all divisions guarded (§0.4).
- `/proc/stat` per-line state keyed by CPU index; first sample yields 0.
- `MemorySnapshot` fields `Used`, `Modified`, `Standby` follow §1.2 exactly (including the `MemAvailable > MemTotal` guard and the ZFS ARC adjustment).
- Disk: ignore list per §1.3; sector size is always 512 for `/sys/block/*/stat`.
- Network: skip names starting `lo`; `speed` of `-1` or unreadable ⇒ `LinkSpeedBps = None`.

**Fixtures (create exactly)**

`internal/testdata/proc/stat_t0`:
```
cpu  1000 0 500 8000 500 0 0 0 0 0
cpu0 500 0 250 4000 250 0 0 0 0 0
cpu1 500 0 250 4000 250 0 0 0 0 0
intr 1
```
`internal/testdata/proc/stat_t1`:
```
cpu  1300 100 700 8400 600 20 10 50 0 0
cpu0 700 50 350 4200 300 10 5 25 0 0
cpu1 600 50 350 4200 300 10 5 25 0 0
intr 2
```
Expected (tolerance 1e-6): overall `utilization_pct = 57.627118`, `kernel_pct = 19.491525`; cpu0 `60.9375` / `17.96875`; cpu1 `53.703704` / `21.296296`. Derivation for overall: Δuser=300, Δnice=100, Δsystem=200, Δidle=400, Δiowait=100, Δirq=20, Δsoftirq=10, Δsteal=50 ⇒ used = user+nice+steal = 450, kernel = system+irq+softirq = 230, idle = idle+iowait = 500, total = 1180.
A third sample identical to `stat_t1` ⇒ every percent is `0` (total delta 0, no NaN).

`internal/testdata/proc/meminfo` (values in kB): `MemTotal: 16000000 kB`, `MemFree: 2000000 kB`, `MemAvailable: 9000000 kB`, `Buffers: 100000 kB`, `Cached: 4000000 kB`, `Dirty: 100000 kB`, `SwapTotal: 4000000 kB`, `SwapFree: 3000000 kB`. Expected bytes (×1024): `used = 7000000 kB`, `modified = 100000 kB`, `standby = 6900000 kB`, `swap_used = 1000000 kB`. Variant with `MemAvailable: 17000000 kB` (greater than total) ⇒ `avail := MemFree` ⇒ `used = 14000000 kB`.

`internal/testdata/sys/block/nvme0n1/stat` t0 = `100 0 2000 50 200 0 4000 80 0 1000 0 0 0 0 0 0 0`, t1 = `200 0 4000 150 400 0 12000 280 0 1500 0 0 0 0 0 0 0`, elapsed 1 s ⇒ `read_bps = 1024000`, `write_bps = 4096000`, `busy_pct = 50`, `response_ms = 1.0`. Also create `loop0`, `zram0`, `dm-0`, `md0`, `ram0`, `fd0`… directories: none may appear in output.

`internal/testdata/sys/class/net/eth0/statistics/{rx_bytes,tx_bytes}`: t0 `1000000`/`500000`, t1 (2 s later) `3000000`/`500000` ⇒ `rx_bps = 1000000`, `tx_bps = 0`. `speed` = `1000` ⇒ `link_speed_bps = 125000000`. A second sample where `rx_bytes` goes backwards (counter reset) ⇒ `rx_bps = 0`.

**Acceptance criteria**

1. All fixture expectations above pass as table tests.
2. `go run ./cmd/mcmon --dump-json --only=cpu,memory,disk,network | jq -e '.cpu.per_thread_pct | length == .cpu.logical_cpus'` prints `true`.
3. `jq -e '(.memory.total - .memory.used) == .memory.available or (.memory.total - .memory.used) == .memory.free'` prints `true`.
4. Live parity (manual, tolerance rule 6): `.memory.used` vs `free -b` "used"; `.cpu.utilization_pct` vs `top -bn2 -d1 | grep '^%Cpu'` (100 − idle − iowait); disk `.read_bps` vs `iostat -xk 1 2`.
5. Per-thread count equals `nproc --all` on the live host.
6. `go test -race ./...` passes; no collector reads outside `ProcRoot`/`SysRoot`.

**Edge cases the tests MUST cover**: missing `MemAvailable`; counter wrap/reset (network, disk); `total == 0`; hot-plugged CPU (new index); unreadable `energy_uj` (EACCES) ⇒ `power_w = null`; VM without cpufreq ⇒ `freq_source = "cpuinfo"` then `"bogomips"`; `speed = -1`; empty `/sys/block` filtered list.

**Verification commands**
```bash
cd <REPO> && go mod tidy && gofmt -l . && go vet ./... && go build ./... && CGO_ENABLED=0 go build ./... && go test -race ./...
go run ./cmd/mcmon --dump-json --only=cpu,memory,disk,network | jq '{cpu:.cpu.utilization_pct, threads:(.cpu.per_thread_pct|length), mem_used:.memory.used, disks:[.disks[].id], nets:[.networks[].name], warnings}'
```

**Hermes prompt (copy-paste)**
```text
You are implementing Phase 1 of docs/SPEC.md in the Go module at <REPO> (Go 1.27, no CGO required).
Read docs/SPEC.md sections 0.4, 1.1-1.4, 2.1-2.3, 3.1-3.2 and 4.0-4.1 completely before writing code.
1) Initialise the module, create the VERBATIM files listed in Phase 1 exactly as given in section 3.
2) Implement the cpu, memory, disk and network collectors under internal/collectors/ using only the standard library. Constructors take ProcRoot/SysRoot. Use the exact formulas in section 1; saturating subtraction; guard every division.
3) Create the fixture trees from section 4 Phase 1 and write table tests that assert the exact expected numbers listed there.
4) Implement cmd/mcmon/main.go with flags --dump-json, --only, --interval, --proc-root, --sys-root, --version. --dump-json takes two samples one interval apart and prints models.Dump as indented JSON.
5) Run the gate: gofmt -l ., go vet ./..., go build ./..., CGO_ENABLED=0 go build ./..., go test -race ./... and fix everything. Then run the Verification commands and paste their output.
Do not add dependencies other than those in section 2.1. Do not read /proc or /sys in tests except TestLive* tests that skip when absent.
```

---

### Phase 2 — Unified GPU interface + AMD & Intel collectors + shared fdinfo parser

**Goal.** Pure-Go AMD (`amdgpu`) and Intel (`xe`, `i915`) support, per-process attribution through one shared fdinfo engine, device-level fix-up, mixed-vendor registry.

**Create**

- VERBATIM (Appendix A): `internal/collectors/gpu/gpu.go`, `registry.go`, `registry_test.go`; `drmfd/{parse.go,tracker.go,vendormap.go,drmfd_test.go}`; `internal/testdata/fdinfo/*` (Appendix B); `internal/aggregator/{gpufix.go,gpufix_test.go}`; `intel/{memquery.go,unsafeptr.go,memquery_test.go}`.
- `internal/collectors/gpu/sysfsutil/{drm.go,hwmon.go,pciids.go,sysfsutil_test.go}`: `EnumerateDRM(sysRoot)` (§1.5.2), `FindHwmon(deviceDir, wantName)` (the `hwmon*` dir whose `name` matches), `ReadInt/ReadString/ReadFloatScaled` returning `Opt`, `PCIGen(string)` (§1.5.2 speed table), `PCIeLink(sysRoot, pdev)` (min over `pcieport` ancestors; discard maxima if max < current), `LookupName(vendor, device)` from `/usr/share/hwdata/pci.ids` or `/usr/share/misc/pci.ids`, fallback `"<Vendor> GPU <device_id>"`.
- `drmfd/sweep.go`: `type Sweeper struct{ ProcRoot string; Workers int; RescanIdle int }` implementing `gpu.FdinfoSweeper` per §1.6.1 (+ performance rules). It returns raw `FdinfoItem`s only; it MUST NOT contain counter math.
- `amd/amd.go`: `GPUCollector` + `DRMBackend` for `amdgpu` per §1.7 table; fixture tests.
- `intel/{intel.go,xe.go,i915.go,hwmon.go}`: `GPUCollector` + `DRMBackend` for `xe`/`i915` per §1.8; `memquery.go` is already provided. xe/i915 memory ioctl goes on the card node opened `O_RDWR|O_CLOEXEC` once per cycle; EPERM/EACCES ⇒ `vram_used = None` (fdinfo fix-up fills it).
- Extend `cmd/mcmon`: construct `gpu.NewRegistry(sweeper, amd.New(), intel.New(), nvidia.New())` (nvidia is a stub until Phase 3; add `internal/collectors/gpu/nvidia/nvidia_stub.go` from Appendix A.4 for now), add `gpu` to `--dump-json` and `bindings`.

**Fixture trees (create under `internal/testdata/sys/class/drm/`)**

AMD `card0/device/`: `vendor`=`0x1002`, `device`=`0x744c`, `uevent` contains `PCI_ID=1002:744C` and `PCI_SLOT_NAME=0000:0a:00.0`, symlink `driver → ../../../../bus/pci/drivers/amdgpu`, `gpu_busy_percent`=`37`, `mem_info_vram_total`=`25753026560`, `mem_info_vram_used`=`1073741824`, `mem_info_gtt_total`=`33554432000`, `mem_info_gtt_used`=`268435456`, `pp_dpm_sclk`=`0: 500Mhz\n1: 1500Mhz\n2: 2500Mhz *\n`, `pp_dpm_mclk`=`0: 96Mhz\n1: 1249Mhz *\n`, `hwmon/hwmon3/{name=amdgpu, temp1_input=61000, temp1_label=edge, temp2_input=72000, temp2_label=junction, power1_average=180000000, power1_cap=300000000, pwm1=128, pwm1_enable=1, fan1_input=1500, freq1_input=2500000000}`.
Expected: `utilization_pct=37`, `vram_used=1073741824`, `gtt_used=268435456`, `clock_mhz=2500`, `max_clock_mhz=2500`, `max_mem_clock_mhz=1249`, `temp_c=61`, `power_w=180`, `max_power_w=300`, `fan_pct≈50.196` (128/255), `fan_rpm=1500`. With `hwmon/` removed: temperature/power/fan are `null`, clocks come from `pp_dpm_*` (2500 / 1249), no warning besides one `amdgpu: no hwmon` entry.

Intel xe `card1/device/`: `vendor`=`0x8086`, `device`=`0xe211`, `enable`=`1`, symlink `driver → …/drivers/xe`, `tile0/gt0/freq0/cur_freq`=`2400`, `max_freq`=`2850`, `hwmon/hwmon5/{name=xe, temp2_input=55000, fan1_input=900, power1_max=160000000, energy1_input}` with `energy1_input` = `1000000000` at t0 and `1080000000` at t1 (1 s later).
Expected: `clock_mhz=2400`, `max_clock_mhz=2850`, `temp_c=55` (package, `temp2`), `fan_rpm=900`, `fan_pct=null`, `max_power_w=160`, `power_w=80`. Energy counter going backwards ⇒ skip the sample, rebase, `power_w=null` for that tick.

Intel i915 `card2/device/`: `vendor`=`0x8086`, `driver → …/drivers/i915`, `card2/gt_cur_freq_mhz`=`1100` and `card2/gt_max_freq_mhz`=`1300` (these two live next to `device/`, not inside it), `hwmon/hwmon6/{name=i915, temp1_input=48000, fan1_input=0, power1_max=30000000, energy1_input}`. Expected `clock_mhz=1100`, `temp_c=48`, power-limit fallback order `power1_max` → `power2_max` → `_cap` → `_crit` → `_rated_max` (first present and > 0).

Mixed rig fixture: place the AMD tree as `card0`, an xe tree as `card1` and another xe tree as `card2`: `EnumerateDRM` returns 3 devices with distinct PCI IDs; the registry output has 3 entries sorted by PCI address; each carries the right vendor.

**Acceptance criteria**

1. `go test -race ./internal/collectors/gpu/... ./internal/aggregator/...` passes including the fdinfo tests in Appendix A (ns engines, xe cycles with capacity 2, duplicated client id across fds, client joining mid-interval, counter regression, PID reuse, same client id on two devices).
2. Sweeper test with a fake `/proc` (fixture: two PIDs, one with two fds to the same client, one non-DRM char device, one socket, one EACCES dir): one `FdinfoItem` per distinct fd that parses as DRM; the socket never triggers `stat`; EACCES PID produces one aggregated warning, not one per fd.
3. xe/i915 `used==0` / `unallocated==probed` ⇒ `vram_used` equals Σ per-process `drm-total-vram0` / `drm-total-local0` (device `utilization_src` of memory not required, but a `warnings` line `vram_used_from_fdinfo` is).
4. Live on the user's reference rig (2× Intel Arc B60, xe): `go run ./cmd/mcmon --dump-json --only=gpu | jq '[.gpus[]|{id:.static.id,driver:.static.driver,name:.static.name,util:.dynamic.utilization_pct,vram:.dynamic.vram_used,clock:.dynamic.clock_mhz,temp:.dynamic.temp_c,pw:.dynamic.power_w}]'` lists exactly 2 devices with distinct PCI IDs, `driver=="xe"`. Start load on one GPU and verify ONLY that device's `util` rises; per-PID `procs` contain the workload PID with `valid=true` after the second sample.
5. Cross-check (tolerance rule 6, ±5 pp for GPU %): `nvtop` (per-process GPU %, memory) or IGT `gputop`/`intel_gpu_top` `[?]` (IGT xe support depends on version).
6. Absent vendors produce NO warning and exit 0 (run on a host without `amdgpu`).

**Edge cases the tests MUST cover**: `drm-client-id` missing; same client id from two PIDs; same client id on two devices; a PID that exits between sweeps; `/proc/<pid>/fd` EACCES; `drm-memory-vram` in KiB vs bytes; xe `drm-engine-capacity-vcs: 2`; amdgpu omitting idle engines (absent ⇒ 0); i915 `drm-engine-video` mapping to both encode and decode; iGPU memory rule (`drm-memory-gtt` added only for integrated); xe `system0` is NOT a valid xe region name (`system`, `gtt`, `vram0`, `stolen`); broken PCIe maxima (discard both); energy counter wrap; hwmon directory renumbering between boots (always find by `name`).

**Verification commands**
```bash
go vet ./... && go test -race ./internal/collectors/gpu/... ./internal/aggregator/...
go run ./cmd/mcmon --dump-json --only=gpu | jq '.gpus | length, [.[].static.id], .bindings, .warnings'
watch -n1 "go run ./cmd/mcmon --dump-json --only=gpu | jq -c '.gpus[]|[.static.id,.dynamic.utilization_pct,.dynamic.vram_used]'"
```

**Hermes prompt (copy-paste)**
```text
You are implementing Phase 2 of docs/SPEC.md in <REPO>. Phase 1 is merged.
Read docs/SPEC.md sections 1.5-1.8, 2.4, 3.3 and Appendices A and B, then 4.0 and 4.2.
1) Create the VERBATIM files from Appendix A (gpu.go, registry.go, drmfd/*, aggregator/gpufix.go, intel/memquery.go, unsafeptr.go and all *_test.go) and Appendix B fixtures exactly. Run go test -race on them first; they must pass before you add anything.
2) Implement sysfsutil, drmfd/sweep.go, amd/amd.go and intel/{intel,xe,i915,hwmon}.go per sections 1.5.2, 1.6.1, 1.7, 1.8. Pure Go, no CGO, no libdrm. Every sysfs/hwmon file is optional (Opt.None on absence). Find hwmon directories by their name file, never by number.
3) Build the fixture trees in section 4 Phase 2 and write tests asserting the expected values listed there, including a mixed rig (1 amdgpu + 2 xe).
4) Wire gpu.NewRegistry into cmd/mcmon and add gpu + bindings to --dump-json.
5) Run the gate and the Verification commands; paste outputs. If the host has Intel/AMD GPUs, also run the live acceptance step 4 and report the JSON.
Constraints: counters use saturating subtraction; xe percentages never use wall-clock time; (drm-pdev, drm-client-id) is the identity of a client.
```

---

### Phase 3 — NVIDIA collector (NVML) + per-PID attribution + graceful fallback

**Goal.** NVIDIA devices and per-process utilisation/memory through `go-nvml`, coexisting with Phase 2 vendors.

**Create / modify**

- `internal/collectors/gpu/nvidia/nvidia_nvml.go` (build tag `cgo && !nonvml`) and `nvidia_stub.go` (`!cgo || nonvml`) — starting point in Appendix A.4 (compile-verified against go-nvml v0.13.4-1).
- REFACTOR for testability: define in the nvidia package an unexported interface `nvmlAPI` covering exactly the calls used (`Init`, `Shutdown`, `DeviceGetCount`, `DeviceGetHandleByIndex`, and the per-device getters through an unexported `device` interface). Provide `realAPI` (wraps `nvml.*`) and a `fakeAPI` in `_test.go`. The collector takes `nvmlAPI` in an unexported constructor `newWith(api)`; `New()` uses `realAPI`.
- Add §1.9 behaviours not in the starting point: MIG-enabled devices skip `GetProcessUtilization` (use `d.GetMigMode()`); UMA fallback (memory total 0 or `ERROR_NOT_SUPPORTED` ⇒ `MemTotal` and `MemAvailable` from `/proc/meminfo`, `used = Σ per-process used`); NVML `ProcessInfo.UsedGpuMemory == ^uint64(0)` ⇒ memory `None`; PCIe throughput via `GetPcieThroughput(nvml.PCIE_UTIL_TX_BYTES/RX_BYTES)` when the bus is PCIe; max PCIe gen/width; `encode_decode_shared=false`.
- Container detection (`/proc/self/cgroup` indicates a container) ⇒ warning `nvml pids may not match host pids`.
- `cmd/mcmon`: nothing new except enabling the real collector.

**Test table (fakeAPI)**

| Case | Expected |
|---|---|
| `Init` returns `ERROR_LIBRARY_NOT_FOUND` | `Discover` returns `ErrVendorAbsent`; `Registry.Warnings` empty |
| `Init` returns `ERROR_DRIVER_NOT_LOADED` | same |
| Process in Graphics list only / Compute only / both / MPS | `Kind` = Graphical / Compute / GraphicalCompute / Compute |
| `UsedGpuMemory = ^uint64(0)` | `MemoryBytes = None` |
| Utilisation samples with `TimeStamp` ≤ lastSeen, `SmUtil` 101, or PID not in process list | ignored |
| Two successive `SampleProcesses` | second call passes the max `TimeStamp` of the first as `lastSeenTimestamp` |
| MIG enabled | `GPUPct = None`, memory still reported |
| Bus id `00000000:03:00.0` / `00000001:81:00.0` / `0000:03:00.0` | `0000:03:00.0` / `0001:81:00.0` / `0000:03:00.0` |
| NVIDIA + 2 Arc (fake) | registry returns 3 devices; Arc per-PID % come from fdinfo, NVIDIA per-PID % from NVML; the same PID using both ⇒ `Process.Usage.GPUPct` = sum (§1.10) |

**Acceptance criteria**

1. Gate passes with CGO on and `-tags nonvml`/`CGO_ENABLED=0` (both builds compile; stub reports absent).
2. On a host WITHOUT an NVIDIA driver: `go run ./cmd/mcmon --dump-json --only=gpu` exits 0 with no `nvidia` warning.
3. On an NVIDIA host (`[?]` the reference rig has none; this step is skipped there): per GPU compare against `nvidia-smi --query-gpu=pci.bus_id,utilization.gpu,memory.used,memory.total,temperature.gpu,power.draw,fan.speed,clocks.sm --format=csv,noheader,nounits` (tolerance rule 6) and per-process against `nvidia-smi pmon -c 1 -s um`.
4. NVML never panics when `libnvidia-ml.so.1` disappears mid-run (calls return errors ⇒ fields `null`).

**Verification commands**
```bash
go build ./... && go build -tags nonvml ./... && CGO_ENABLED=0 go build ./...
go test -race ./internal/collectors/gpu/...
go run ./cmd/mcmon --dump-json --only=gpu | jq '[.gpus[]|select(.static.vendor=="nvidia")|{id:.static.id,util:.dynamic.utilization_pct,vram:.dynamic.vram_used,procs:(.procs|length)}]'
nvidia-smi --query-gpu=pci.bus_id,utilization.gpu,memory.used --format=csv,noheader   # compare
```

**Hermes prompt (copy-paste)**
```text
Implement Phase 3 of docs/SPEC.md in <REPO>. Read sections 1.9, 2.4, 2.5, 3.3, Appendix A.4 and 4.3.
1) Start from Appendix A.4 (nvidia_nvml.go, nvidia_stub.go). Refactor behind an unexported nvmlAPI/device interface so tests use a fake; keep the public API (New, GPUCollector, ProcessSampler).
2) Add MIG skip, UMA memory fallback, NVML_VALUE_NOT_AVAILABLE handling, PCIe throughput, container warning exactly as listed.
3) Implement every row of the Phase 3 test table with the fake API, including a 3-device mixed registry test (1 NVIDIA fake + 2 xe fixtures).
4) Verify both builds: go build ./..., go build -tags nonvml ./..., CGO_ENABLED=0 go build ./.... Run the gate and paste the outputs. If the machine has no NVIDIA GPU, say so and skip live acceptance step 3.
Never import go-nvml outside internal/collectors/gpu/nvidia/. Absent library or driver is NOT an error and NOT a warning.
```

---

### Phase 4 — Process tree & App aggregation (`.desktop` + cgroup v2 + multi-vendor GPU)

**Goal.** Process collector, installed-app discovery, cgroup/executable matching, app aggregation, GPU merge.

**Create**

- `internal/collectors/process/{stat.go,status.go,io.go,maps.go,process.go,process_test.go}` — §1.10: `/proc/<pid>/stat` (anchor on first `(` and LAST `)`), `status` (`RssAnon`,`RssFile`,`RssShmem`,`VmSwap`), `io`, `cmdline`, `exe`, `task` count, children map, starttime guard, per-PID previous snapshot, hybrid-PSS maps cache refreshed every 5 s, sharded workers (`Workers=min(4,GOMAXPROCS)`), `--cpu-scale`.
- `internal/aggregator/appmatch/{desktop.go,exec.go,tables.go,match.go,cgroup.go,*_test.go}` — §1.11 steps 0–2. VERBATIM: `cgroup.go`, `cgroup_test.go` (Appendix A.6). `tables.go` contains OPAQUE, TRANSPARENT, CMDLINE_PROGRAMS (§1.11 Step 0b), the executable exceptions and the `APP_IGNORELIST`.
- `internal/aggregator/{apps.go,apps_test.go}` VERBATIM (Appendix A.6); `internal/aggregator/build.go` per §3.4.
- Snap id derivation (§1.11 Step 1): implement `SnapAppID(unit string) string`; tests: `snap.firefox.firefox-<uuid>.scope` style names, where the UUID has 4 hyphens — strip it by cutting at the fifth hyphen counted from the end `[?]` verify on a Snap host; if no Snap host is available, mark the test `t.Skip` and keep the implementation behind the same tests as documented in §1.11.
- Wire `process` → `aggregator.Build` in `cmd/mcmon` and add `processes` and `apps` to the dump (omit `children`-heavy fields behind `--only=processes` if the output exceeds 5 MB).

**Fixtures**

`/proc/4242/stat` line: `4242 (a b) c) S 1 4242 4242 0 -1 4194560 100 0 0 0 150 50 0 0 20 0 1 0 12345 1000000 250 18446744073709551615 0 0 0 0 0 0 0 0 0 0 0 0 17 3 0 0 0 0 0`. Expected: the comm is everything between the first `(` and the last `)`, i.e. `name = "a b) c"`; `state = sleeping`; `ppid = 1`; `utime = 150`; `stime = 50`; `starttime = 12345`.
CPU: previous `utime+stime` = 200, current 250, `CLK_TCK=100`, Δt = 1.000 s ⇒ `Δcpu_ms = 500` ⇒ 50 % of one core; with `ncpu=8` and `--cpu-scale=machine` ⇒ `6.25`; with `core` ⇒ `50`. First sight ⇒ `0`, `Valid=false`.
Hybrid memory: `RssAnon = 100 MiB`, `RssShmem = 0`, `RssFile = 40 MiB`; mapped files A (30 MiB, mapped by 3 PIDs) and B (10 MiB, 1 PID) ⇒ `share = (30+10)/(30/3+10/1) = 2.0` ⇒ `memory = 100 + 40/2 = 120 MiB`. `status` unreadable ⇒ fallback `statm` field 1 × `os.Getpagesize()`, swap 0.
GPU merge: PID 7 uses NVIDIA (GPU 55 %, 1 GiB) and an Arc (GPU 20 %, 512 MiB) ⇒ `Usage.GPUPct = 75`, `Usage.GPUMemBytes = 1.5 GiB`.

`.desktop` parsing cases (`applications/` fixture dir; each case one file):

| File | Content | Result |
|---|---|---|
| `org.gnome.Evince.desktop` | `[Desktop Entry]\nName=Document Viewer\nExec=evince %U\nType=Application` | app `org.gnome.Evince`, exec = canonical `/usr/bin/evince` (fixture-resolved) |
| `hidden.desktop` | adds `NoDisplay=true` | excluded |
| `crlf.desktop` | same as Evince with `\r\n` line endings | NOT matched (line `[Desktop Entry]\r` ≠ `[Desktop Entry]`; reference behaviour) |
| `localised.desktop` | `Name[de]=Foo` before `Name=Foo` | name `Foo` |
| `twoexec.desktop` | `Exec=env LANG=C myapp --foo` (with `myapp` on fixture PATH) | exec `…/myapp`, args `["myapp","--foo"]` |
| `flatpak.desktop` | `Exec=flatpak run org.example.App` | `exec=none` (OPAQUE) – cgroup only |
| `py.desktop` | `Exec=python3 /opt/tool.py` where `python3 → python3.12` | NOT filtered (`python3.12` ∉ list) |
| `guake-prefs.desktop` | valid | removed by ignore list |
| `dup` in `$XDG_DATA_HOME` and `/usr/share` | same id | user dir wins |

Exec disambiguation: `firefox.desktop` (`Exec=firefox %u`) and `firefox-private.desktop` (`Exec=firefox --private-window %u`), both resolving to `/usr/bin/firefox`. Process cmdline `[/usr/lib/firefox/firefox, --private-window, about:blank]` ⇒ `firefox-private`; cmdline `[/usr/lib/firefox/firefox]` ⇒ `firefox`; two candidates with equal top score ⇒ no attribution. Exceptions: `exe=/usr/lib/firefox/firefox-bin` ⇒ looks up `firefox`.

Cgroup fixture (`<root>/sys/fs/cgroup/user.slice/user-1000.slice/user@1000.service/app.slice/`): `app-gnome-org.gnome.Evince@12345.service/cgroup.procs` = `300\n301\n`, a sub-directory `child/cgroup.procs` = `302\n`. App `org.gnome.Evince` in the installed map ⇒ PIDs `[300,301,302]`, `Source="cgroup"`; a process 303 with `exe=/usr/bin/evince` is NOT added (cgroup-found apps are never augmented by exe matching). With no `app.slice` directory ⇒ everything via exe matching, no error.

Aggregation fixtures are the tests in `apps_test.go` (primary = pids minus direct children; merged subtree includes descendants outside `app.pids`; duplicate-primary de-dup; fallback when empty).

**Acceptance criteria**

1. All fixture expectations pass; `go test -race ./...` passes.
2. Live: `go run ./cmd/mcmon --dump-json --only=processes,apps | jq '.processes.apps[]|{id,n:(.pids|length),cpu:.usage.cpu_pct,mem:.usage.memory_bytes}'` includes a running browser/terminal app with the same PIDs Mission Center (if available: `flatpak run io.missioncenter.MissionCenter`) lists under Apps; memory within ±5 % (hybrid PSS is an estimate), CPU within ±2 pp over a 10-sample average.
3. `jq '.processes.procs|length'` ≈ `ls -d /proc/[0-9]* | wc -l` (±3, short-lived PIDs).
4. A process with no `.desktop` entry is present in `procs` and in no app.
5. Sum rule: for every app, `usage.memory_bytes` equals the sum of the merged-subtree memory over its primary PIDs with no PID counted twice (assert in a test with a synthetic table).
6. GPU: with one process on an Arc card and another on a second card, both `Usage.GPUPct` values are non-zero and sum correctly in the app that owns both.
7. Dump contains `app_dedupe=true` when de-duplication changed a total.

**Edge cases the tests MUST cover**: comm containing spaces/parentheses; PID vanishing between `readdir` and `open` (silent skip, one aggregated counter); PID reuse (starttime change ⇒ reset previous snapshot and `tracker.ForgetPID`); EACCES on other users' `io`/`exe` (⇒ `disk=0`, `Valid` unaffected, flagged); zombie (no `cmdline`, no `exe`); kernel threads (empty `exe`, `cmdline`); missing `.desktop` entry; app whose cgroup PIDs list is empty (rejected); app id from cgroup missing in installed map (rejected); wine process display name rule (§1.10); `exe` unreadable ⇒ PATH search for `comm`.

**Verification commands**
```bash
go test -race ./internal/collectors/process/... ./internal/aggregator/...
go run ./cmd/mcmon --dump-json --only=processes,apps --interval=2s | jq '[.processes.apps[]|select(.usage.cpu_pct>1)|{id,pids:(.pids|length),primary,cpu:.usage.cpu_pct,gpu:.usage.gpu_pct}]'
go run ./cmd/mcmon --dump-json --only=processes | jq '.processes.procs|to_entries|map(select(.value.usage.gpu_pct>0))|length'
```

**Hermes prompt (copy-paste)**
```text
Implement Phase 4 of docs/SPEC.md in <REPO>. Phases 1-3 are merged. Read sections 1.10, 1.11, 3.4, Appendix A.6, Appendix C and 4.4 fully.
1) Create the VERBATIM files (appmatch/cgroup.go + test, aggregator/apps.go + test) from Appendix A.6 and make their tests pass first.
2) Implement internal/collectors/process (stat parsing anchored on the LAST ')', status/io/cmdline/exe/task, starttime guard, hybrid PSS with a 5 s maps cache, worker pool of min(4,GOMAXPROCS), --cpu-scale).
3) Implement appmatch desktop discovery, exec resolution tables (copy the tables from section 1.11 exactly), exec matching with argv disambiguation, cgroup matching, id normalisation and ignore list.
4) Implement aggregator.Build: GPU merge (sum across all vendors, no clamp), app matching, AppStats with the de-dup rule.
5) Build the fixture trees listed in section 4 Phase 4 and write table tests asserting every listed expectation.
6) Run the gate and the Verification commands and paste outputs.
Re-implement from the specification only. Do not fetch or copy any GPL source code.
```

---

### Phase 5 — systemd Services collector (D-Bus)

**Goal.** Enumerate and control units exactly as §1.12, with graceful degradation when systemd or the bus is missing.

**Create**

- `internal/collectors/service/{systemd.go,props.go,logs.go,hash.go,openrc.go,systemd_test.go}`.
- `systemd.go`: `type systemdAPI interface` over the Manager calls so tests use a fake: `Subscribe`, `ListUnitFiles`, `ListUnitsByNames`, `ListUnits`, `GetUnitProps(path)`, `Call(action...)`, `Signals() <-chan *dbus.Signal`. Real implementation uses `github.com/godbus/dbus/v5`: `dbus.SystemBus()` then `dbus.SessionBus()`; destination `org.freedesktop.systemd1`, path `/org/freedesktop/systemd1`, interface `org.freedesktop.systemd1.Manager`.
- Listing algorithm exactly §1.12 steps 1–8 (full refresh on `UnitFilesChanged`/`Reloading` or when `Subscribe` failed; otherwise refresh properties only).
- `hash.go`: `ServiceID(scope ServiceScope, objectPath string) uint64` = FNV-1a 64 over `scope + "\x00" + objectPath` (deviation D from ahash).
- Properties: `org.freedesktop.systemd1.Unit` `ActiveState`; `org.freedesktop.systemd1.Service` `MainPID`, `User`, `Group` (read with `org.freedesktop.DBus.Properties.GetAll`; update via `PropertiesChanged` signal matches on each unit path; add match rules with `conn.AddMatchSignal`).
- Actions via `obj.CallWithContext(ctx, "org.freedesktop.systemd1.Manager.StartUnit", dbus.FlagAllowInteractiveAuthorization, name, "fail")` (`StopUnit`, `RestartUnit` the same; `EnableUnitFiles([]string{name}, false, true)`; `DisableUnitFiles([]string{name}, false)`; follow with `Reload` is NOT required). `dbus.Error` names `org.freedesktop.DBus.Error.InteractiveAuthorizationRequired` and `…AccessDenied` ⇒ `ErrPermission` with message `needs polkit agent or root`.
- Logs: `journalctl -u <name> -b -n 5 -o cat --no-pager` (add `--user` for user units), 2 s timeout via `exec.CommandContext`; absent binary ⇒ empty lines + warning once.
- Resource usage column: from the process map (`merged` usage of `MainPID` subtree) inside `aggregator.Build`; optional extension: unit `ControlGroup` property ⇒ cgroup v2 `memory.current`, `cpu.stat usage_usec`.
- OpenRC (optional, stretch; init system on the reference workstation is `[?]`): when `/run/systemd/system` is absent and D-Bus is unreachable: read `/etc/runlevels/*/` symlink names (enabled = present in any runlevel), `/run/openrc/started/` entry names (running), `/run/openrc/failed/`, `/run/openrc/starting/` (`[?]` directory names must be verified on an OpenRC host; if a directory is missing report `services: unavailable`), user/group `root`, pid from `/run/<name>.pid` when readable. Keep it behind the same `service.Collector` interface, scope `system`.
- `cmd/mcmon`: add `services` to the dump.

**Fixtures (fake `systemdAPI`)**

Scenario A. `ListUnitFiles` = `[sshd.service enabled, cron.service disabled, foo@.service static, tmp.mount static]` ⇒ unit-file map keys `sshd.service`, `cron.service`, `foo.service` (the `@` removed), `tmp.mount`. `ListUnitsByNames([...])` returns `sshd.service` (active/running, `MainPID=812`, `User=""`), `cron.service` (inactive/dead), `tmp.mount` (active/mounted), `foo.service` (load state `not-found`). Expected rows: `sshd.service` (`enabled=true, running=true, pid=812, user=None`), `cron.service` (`enabled=false, running=false`), `tmp.mount` (`enabled=false, running=true`). `foo.service` is dropped (`not-found`).

Scenario B. `ListUnitsByNames` returns an empty list ⇒ fallback `ListUnits()` returns `sshd.service`, `cron.service`, `bar.service` (failed), `dev-sda1.device` (active/plugged), `ghost.service` (not-found), `tmp.mount`. Filter by suffix `.service`/`.socket`/`.mount` and drop `not-found` ⇒ rows `sshd`, `cron`, `bar` (`failed=true, enabled=false`), `tmp.mount`.

Scenario C. `Subscribe` returns an error ⇒ every `Collect` is a full refresh and one warning `systemd: Subscribe failed` is raised. Scenario D. A `PropertiesChanged` signal on `sshd.service` setting `ActiveState=failed` ⇒ the next `Collect` reports `failed=true, running=false` without calling `ListUnits`. Scenario E. Service IDs: the same unit object path on the system bus and on the user bus produce different `ID` values.

**Acceptance criteria**

1. Fake-bus tests above pass.
2. Live (systemd host): `go run ./cmd/mcmon --dump-json --only=services | jq '[.services[]|select(.running and (.name|endswith(".service")))]|length'` within ±5 of `systemctl list-units --type=service --state=active --plain --no-legend | wc -l` (differences: transient units without unit files are not listed when `ListUnitsByNames` succeeds).
3. `jq '.services[]|select(.name=="sshd.service")'` shows `pid` equal to `systemctl show -p MainPID --value sshd.service`.
4. Unprivileged start of a system unit without a polkit agent returns `ErrPermission` (no hang > 30 s: wrap every action in a 30 s context); user-bus units work without polkit.
5. With the system bus unreachable (`DBUS_SYSTEM_BUS_ADDRESS=unix:path=/nonexistent`): exit 0, `services` empty, warning `systemd: <reason>`.

**Edge cases the tests MUST cover**: Subscribe failure; `ListUnitsByNames` empty; `MainPID=0` ⇒ `pid=None`; empty `User`/`Group` ⇒ `None`; unit disappearing between refreshes; duplicate names on system and user bus (distinct IDs because of scope); signal channel overflow (drain without blocking); `enabled-runtime`/`static`/`alias`/`indirect`/`generated` ⇒ `enabled=false`.

**Verification commands**
```bash
go test -race ./internal/collectors/service/...
go run ./cmd/mcmon --dump-json --only=services | jq '[.services[]|{name,running,failed,enabled,pid}]|.[0:5]'
busctl --system call org.freedesktop.systemd1 /org/freedesktop/systemd1 org.freedesktop.systemd1.Manager ListUnitFiles | head -c 400
DBUS_SYSTEM_BUS_ADDRESS=unix:path=/nonexistent go run ./cmd/mcmon --dump-json --only=services | jq '.warnings'
```

**Hermes prompt (copy-paste)**
```text
Implement Phase 5 of docs/SPEC.md in <REPO>. Read sections 1.12, 3.5, 3.6 and 4.5.
1) Create internal/collectors/service with a systemdAPI interface, a godbus/dbus/v5 implementation (system bus, then session bus) and a fake for tests.
2) Implement the listing algorithm of section 1.12 steps 1-8 exactly (Subscribe; UnitFilesChanged/Reloading => full refresh; ListUnitFiles -> ListUnitsByNames -> ListUnits fallback; keep only .service/.socket/.mount; drop not-found; PropertiesChanged streams for ActiveState, MainPID, User, Group).
3) Implement actions with dbus.FlagAllowInteractiveAuthorization and a 30 s context; map polkit errors to ErrPermission. Implement logs with journalctl -u <name> -b -n 5 -o cat (2 s timeout).
4) Write the fake-bus tests listed in Phase 5. Optionally implement the OpenRC fallback if /run/systemd/system is absent, but never break the systemd path.
5) Run the gate and the Verification commands; paste outputs. Never shell out to systemctl for state.
```

---

### Phase 6 — Bubble Tea TUI (Performance, Apps, Processes, Services)

**Goal.** Full interactive UI on top of the channels from §3.6, using only `models`, `collectors` and `tui` packages.

**Create / modify**

- `internal/tui/{model.go,keys.go,styles.go,performance.go,apps.go,processes.go,services.go,format.go}`; VERBATIM `spark.go` + `spark_test.go` (Appendix A.7); extend `Feeds` and `Update` for every domain with the re-arm pattern of §3.7.
- `cmd/mcmon/main.go`: wire all collectors; the TUI is the default mode.

**Layout and behaviour**

- Header: tab bar `1 Performance  2 Apps  3 Processes  4 Services`, hostname, uptime, interval. Footer: context-sensitive key help (`bubbles/v2` `help` + `key`), warning banner (`GPU attribution limited to current user`, `polkit needed`, …).
- Performance: left column device list with one row each for CPU, Memory, every Disk, every Network interface, every GPU (`GPU <n>  <name>  <driver>  <pci>`; mixed vendors listed together, never merged); each row shows current value and a 30-cell sparkline (`Ring` of 120 samples, `Spark`). Right pane = detail for the selected device: CPU (overall graph, per-thread grid, freq, cache, governor, temp, power, uptime, processes, threads), Memory (composition: used/modified/standby/free, swap, zram/zswap), Disk (busy %, read/write rate graphs, response time, model, kind), Network (rx/tx graphs, link speed, addresses), GPU (utilisation graph, VRAM graph, GTT graph if present, encoder/decoder %, clock/max, memory clock, temperature, power/max, fan, PCIe gen×lanes, vendor/driver, top 5 processes by GPU %). Absent `Opt` values render as `—`.
- Apps tab: table columns `Name`, `PIDs`, `CPU %`, `Memory`, `Disk`, `GPU %`, `GPU Mem`; row stats = `App.Usage` (merged, de-duplicated). `enter` expands the app into its primary processes.
- Processes tab: default tree view (root = smallest PID, §1.10); `t` toggles flat; columns `Name`, `PID`, `State`, `CPU %`, `Memory`, `Disk`, `GPU %`, `GPU Mem`; `m` toggles merged-subtree stats (default off). Display name per the §1.10 rule.
- Services tab: columns `Name`, `State`, `PID`, `User`, `Enabled`, `CPU %`, `Memory`, `Description`; `enter` opens a details drawer with the last 5 log lines.
- Keys: `tab`/`shift+tab`/`1-4` switch tab; `up`/`down`/`j`/`k`, `pgup`/`pgdn`, `g`/`G` move; `/` filter (bubbles `textinput`, case-insensitive substring on name and PID, `esc` clears); `s` cycle sort column, `S` reverse; Processes/Apps: `x` SIGTERM, `X` SIGKILL, both ask `y/n`; Services: `u` start, `d` stop, `r` restart, `e` enable, `D` disable, each asks `y/n`; `?` toggles help; `q`/`ctrl+c` quit. Left/right (`h`/`l`) switch device on Performance.
- Percent display `0.0`; bytes in IEC units (`KiB, MiB, GiB`); rates `/s`; never block `Update`.
- Table rendering is hand-written with `lipgloss` and `lipgloss.Width` (no `bubbles/table`), truncating cells with an ellipsis to the column width; the selected row stays visible when data re-sorts (track by ID, not by index).
- Colour: use ANSI-256 palette keyed by percentage (`<50` green, `<80` yellow, else red); respect `NO_COLOR`.

**Acceptance criteria**

1. `go test -race ./internal/tui/...` passes with model tests that drive `Update` with synthetic messages (no terminal): tab switching, filter narrowing rows, sort toggle, selection stability across data refresh, quit.
2. Golden-view tests: render each tab at 120×40 and 80×24 with synthetic data and compare with `testdata/golden/*.txt` (generated once, reviewed, then asserted); width never exceeds the terminal width (`lipgloss.Width(line) <= w` for every line).
3. Mixed rig: with a synthetic snapshot of NVIDIA + 2 Arc devices the Performance list shows 3 GPU rows with correct vendor/driver labels.
4. Live smoke: `mcmon` starts, shows data within 2 s, `q` exits and restores the terminal; CPU use of the process itself < 5 % of one core at `--interval=1s` with 1000 PIDs (`pidstat -p $(pgrep mcmon) 1 5`).
5. `mcmon --dump-json | jq` output remains valid and unchanged in shape.

**Edge cases the tests MUST cover**: terminal too small (< 60×15 ⇒ message "terminal too small"); window resize; zero devices of a class; filter that matches nothing; process disappearing while selected (selection moves to neighbour); service actions failing with `ErrPermission` (footer message, no crash); Unicode names (width-aware truncation); `NO_COLOR` set.

**Verification commands**
```bash
go test -race ./internal/tui/... && go build -o mcmon ./cmd/mcmon
./mcmon                                   # manual: tabs 1-4, /, s, t, q
./mcmon --dump-json | jq '.schema_version'
pidstat -p $(pgrep -x mcmon) 1 5          # < 5 % CPU
```

**Hermes prompt (copy-paste)**
```text
Implement Phase 6 of docs/SPEC.md in <REPO>. Phases 1-5 are merged. Read sections 2.1 (Bubble Tea v2 API rules), 3.6, 3.7, Appendix A.7 and 4.6.
1) Create spark.go and spark_test.go VERBATIM from Appendix A.7.
2) Implement the tabs, key bindings, filter, sorting, tree view, history rings and detail panes exactly as described in Phase 6. Use charm.land/bubbletea/v2, charm.land/lipgloss/v2 and charm.land/bubbles/v2 (textinput, viewport, key, help). View() must return tea.View with AltScreen = true. Handle tea.KeyPressMsg (space is "space").
3) Extend Feeds and Update with one channel per domain using the wait/re-arm pattern. Do no I/O in Update or View.
4) Write the model tests and golden-view tests listed in Phase 6. Generate golden files once, inspect them, then commit them.
5) Run the gate and the Verification commands; paste outputs and a final screenshot-as-text of each tab at 120x40.
```


---

## 5. Licensing & Clean-Room Note

| Component | Licence (as found in the analysed revisions) |
|---|---|
| Mission Center (`mission-center`) | GPL-3.0 (`COPYING`; source headers `SPDX-License-Identifier: GPL-3.0-or-later`) |
| Magpie (`gng`, `platform-linux`, `types`) | GPL-3.0-or-later (SPDX headers in `platform-linux/src/lib.rs` and `src/main.rs`) |
| `nvtop` (vendored by Magpie, source of the DRM/NVML algorithms) | GPL-3.0 (`COPYING`) |
| `app-detection` / "rummage" crate (app grouping) | MIT (`LICENSE`, `Cargo.toml: license = "MIT"`) |

Sources: https://gitlab.com/mission-center-devs/mission-center, https://gitlab.com/mission-center-devs/gng, https://gitlab.com/mission-center-devs/app-detection, https://github.com/Syllo/nvtop.

Position of this project:

1. The Go code is a new implementation. It uses (a) Linux kernel user-space interfaces (`/proc`, `/sys`, DRM fdinfo, hwmon, ioctl UAPI structs) documented by the kernel (https://docs.kernel.org/gpu/drm-usage-stats.html, https://docs.kernel.org/gpu/xe/xe-drm-usage-stats.html, https://docs.kernel.org/gpu/amdgpu/thermal.html), (b) the systemd D-Bus interface specification (`org.freedesktop.systemd1`), (c) the NVML API through the permissively available `go-nvml` bindings, and (d) algorithms re-described in this document in prose, formulas and test vectors.
2. No Rust or C source from Mission Center, Magpie or nvtop is copied or mechanically translated. The agent MUST NOT open, paste or transliterate those files while implementing; it works from this specification only. File names in this document are provenance pointers, not code to port.
3. Facts, formulas, interface paths, numeric constants and compatibility behaviours (for example the exec-resolution tables and the nvtop-style percent rounding) are functional specifications of interoperability and are expressed here as data and prose. If the project is later published, choose its licence deliberately; GPL-3.0-or-later is the conservative option if any doubt about derivation arises, and the MIT `app-detection` material may be reused with attribution.
4. `go-nvml` is Apache-2.0 licensed `[?]` (verify in its `LICENSE` before redistribution); `bubbletea`, `lipgloss`, `bubbles`, `godbus/dbus` and `x/sys` are permissive (MIT/BSD-3) `[?]` (verify with `go-licenses report ./...` before release).
5. This is an engineering note, not legal advice.

---

## Appendix A. Reference code (compile-verified)

All files below were compiled and tested with Go 1.27.4 against `charm.land/bubbletea/v2 v2.2.0`, `charm.land/lipgloss/v2 v2.1.1`, `github.com/NVIDIA/go-nvml v0.13.4-1`, `golang.org/x/sys v0.50.0`: `go vet ./...` clean, `go test -race ./...` pass, `CGO_ENABLED=0 go build ./...` pass. Module path in the files is `github.com/example/mcmon`; rewrite it with `grep -rl 'github.com/example/mcmon' . | xargs sed -i 's#github.com/example/mcmon#github.com/<owner>/<name>#g'`. They were written for this project (clean-room, from the kernel documentation and the algorithm descriptions in Section 1).

Direct dependencies in `go.mod` (let `go mod tidy` add the indirect set; `bubbles/v2` and `dbus/v5` are not imported by the reference files, so `go mod tidy` only keeps them once Phase 5/6 code imports them):

```
module github.com/example/mcmon

go 1.27

require (
	charm.land/bubbletea/v2 v2.2.0
	charm.land/lipgloss/v2 v2.1.1
	charm.land/bubbles/v2 v2.2.2
	github.com/NVIDIA/go-nvml v0.13.4-1
	github.com/godbus/dbus/v5 v5.2.4
	golang.org/x/sys v0.50.0
)
```

### A.1 `internal/collectors/gpu/drmfd/parse.go`
```go
// internal/collectors/gpu/drmfd/parse.go
// Package drmfd parses /proc/<pid>/fdinfo/<fd> records for DRM clients and
// turns successive samples into per-engine busy percentages. It is shared by
// the amd and intel collectors. It has no dependency on any vendor package.
//
// Clean-room implementation of the algorithm documented in
// https://docs.kernel.org/gpu/drm-usage-stats.html
package drmfd

import (
	"bytes"
	"strconv"
)

// Record is one parsed fdinfo file.
type Record struct {
	Driver      string
	PDev        string // lower-case "0000:03:00.0"
	ClientID    uint64
	HasClientID bool
	// EngineNS: drm-engine-<name>: <n> ns          (amdgpu, i915)
	EngineNS map[string]uint64
	// EngineCap: drm-engine-capacity-<name>: <n>   (i915 video, xe vcs/vecs/ccs)
	EngineCap map[string]uint64
	// Cycles / TotalCycles: drm-cycles-<cls>, drm-total-cycles-<cls> (xe)
	Cycles      map[string]uint64
	TotalCycles map[string]uint64
	// Mem: every memory key, value converted to BYTES. Keys are the full
	// fdinfo key, e.g. "drm-memory-vram", "drm-total-vram0", "drm-total-local0".
	Mem map[string]uint64
}

var memPrefixes = [][]byte{
	[]byte("drm-memory-"), []byte("drm-total-"), []byte("drm-resident-"),
	[]byte("drm-shared-"), []byte("drm-active-"), []byte("drm-purgeable-"),
}

var (
	kEngineCap   = []byte("drm-engine-capacity-")
	kEngine      = []byte("drm-engine-")
	kTotalCycles = []byte("drm-total-cycles-")
	kCycles      = []byte("drm-cycles-")
)

// Parse parses one fdinfo buffer. ok is false when the buffer has no
// "drm-driver" line (i.e. the fd is not a DRM client). Parse allocates maps
// lazily and never uses regexp or fmt.
func Parse(buf []byte) (rec Record, ok bool) {
	for len(buf) > 0 {
		var line []byte
		if i := bytes.IndexByte(buf, '\n'); i >= 0 {
			line, buf = buf[:i], buf[i+1:]
		} else {
			line, buf = buf, nil
		}
		c := bytes.IndexByte(line, ':') // split at FIRST ':'
		if c <= 0 {
			continue
		}
		key := line[:c]
		val := bytes.TrimLeft(line[c+1:], " \t")
		val = bytes.TrimRight(val, " \t\r")
		switch {
		case bytes.Equal(key, []byte("drm-driver")):
			rec.Driver = string(val)
			ok = true
		case bytes.Equal(key, []byte("drm-pdev")):
			rec.PDev = string(bytes.ToLower(val))
		case bytes.Equal(key, []byte("drm-client-id")):
			if n, err := strconv.ParseUint(string(val), 10, 64); err == nil {
				rec.ClientID, rec.HasClientID = n, true
			}
		case bytes.HasPrefix(key, kEngineCap):
			if n, _, e := num(val); e {
				rec.EngineCap = put(rec.EngineCap, string(key[len(kEngineCap):]), n)
			}
		case bytes.HasPrefix(key, kEngine):
			if n, _, e := num(val); e {
				rec.EngineNS = put(rec.EngineNS, string(key[len(kEngine):]), n)
			}
		case bytes.HasPrefix(key, kTotalCycles):
			if n, _, e := num(val); e {
				rec.TotalCycles = put(rec.TotalCycles, string(key[len(kTotalCycles):]), n)
			}
		case bytes.HasPrefix(key, kCycles):
			if n, _, e := num(val); e {
				rec.Cycles = put(rec.Cycles, string(key[len(kCycles):]), n)
			}
		default:
			for _, p := range memPrefixes {
				if bytes.HasPrefix(key, p) {
					if n, unit, e := num(val); e {
						rec.Mem = put(rec.Mem, string(key), n*unitMul(unit))
					}
					break
				}
			}
		}
	}
	return rec, ok
}

func put(m map[string]uint64, k string, v uint64) map[string]uint64 {
	if m == nil {
		m = make(map[string]uint64, 8)
	}
	m[k] = v
	return m
}

// num parses "<digits>[ <unit>]".
func num(v []byte) (n uint64, unit string, ok bool) {
	i := 0
	for i < len(v) && v[i] >= '0' && v[i] <= '9' {
		i++
	}
	if i == 0 {
		return 0, "", false
	}
	n, err := strconv.ParseUint(string(v[:i]), 10, 64)
	if err != nil {
		return 0, "", false
	}
	return n, string(bytes.TrimSpace(v[i:])), true
}

func unitMul(u string) uint64 {
	switch u {
	case "KiB":
		return 1 << 10
	case "MiB":
		return 1 << 20
	case "GiB":
		return 1 << 30
	default: // "", "B", "bytes", "ns"
		return 1
	}
}
```

### A.2 `internal/collectors/gpu/drmfd/tracker.go`
```go
// internal/collectors/gpu/drmfd/tracker.go
package drmfd

import "time"

// Key identifies one DRM client as seen by one PID. drm-client-id is only
// guaranteed unique per device, so the PCI address is part of the key.
type Key struct {
	PDev   string
	Client uint64
	PID    uint32
}

type entry struct {
	at       time.Time
	ns       map[string]uint64
	cycles   map[string]uint64
	total    map[string]uint64
	pct      map[string]float64
	startTks uint64
}

// Result is the outcome of Observe for one fdinfo record.
type Result struct {
	// Pct: engine-or-class name -> busy percent [0,100] over the last interval.
	// Keys are fdinfo suffixes: "gfx","compute","dec","enc" (amdgpu),
	// "render","video","compute"... (i915), "rcs","vcs","ccs"... (xe).
	Pct   map[string]float64
	Valid bool // false on first sight of the client (no delta available)
	Skip  bool // true when the record must be ignored (no client id / pdev / duplicate)
	Dup   bool // true when Skip is caused by a duplicate client in this cycle
}

// Tracker holds two generations of per-client counters. It is NOT safe for
// concurrent use: the sweeper owns it from one goroutine and merges worker
// output before calling Observe, or guards it with its own mutex.
type Tracker struct {
	last, cur map[Key]*entry
}

// NewTracker returns an empty tracker.
func NewTracker() *Tracker {
	return &Tracker{last: map[Key]*entry{}, cur: map[Key]*entry{}}
}

// EndCycle rotates generations. Clients not observed during the cycle vanish
// (process or fd closed).
func (t *Tracker) EndCycle() {
	t.last, t.cur = t.cur, make(map[Key]*entry, len(t.last))
}

// ForgetPID drops all entries of a PID (call when /proc/<pid>/stat starttime
// changed, i.e. PID reuse).
func (t *Tracker) ForgetPID(pid uint32) {
	for k := range t.last {
		if k.PID == pid {
			delete(t.last, k)
		}
	}
	for k := range t.cur {
		if k.PID == pid {
			delete(t.cur, k)
		}
	}
}

// Observe feeds one record taken at monotonic time now for pid.
func (t *Tracker) Observe(now time.Time, pid uint32, r Record) Result {
	if !r.HasClientID || r.PDev == "" {
		return Result{Skip: true}
	}
	k := Key{PDev: r.PDev, Client: r.ClientID, PID: pid}
	if _, dup := t.cur[k]; dup {
		return Result{Skip: true, Dup: true}
	}
	fresh := &entry{at: now, ns: r.EngineNS, cycles: r.Cycles, total: r.TotalCycles}
	prev, seen := t.last[k]
	if !seen {
		fresh.pct = map[string]float64{}
		t.cur[k] = fresh
		return Result{Pct: fresh.pct}
	}
	pct := make(map[string]float64, len(r.EngineNS)+len(r.Cycles))
	keepBaseline := false

	dt := now.Sub(prev.at).Nanoseconds()
	if len(r.EngineNS) > 0 {
		if dt <= 0 {
			keepBaseline = true
		}
		for name, cur := range r.EngineNS {
			p := prev.ns[name] // absent in prev == 0 (amdgpu omits idle engines)
			if cur < p {       // counter went backwards: stay on the larger value
				keepBaseline = true
				continue
			}
			if dt <= 0 {
				continue
			}
			capN := uint64(1)
			if c := r.EngineCap[name]; c > 1 {
				capN = c
			}
			pct[name] = clamp(float64(cur-p) * 100 / (float64(dt) * float64(capN)))
		}
	}
	for cls, cur := range r.Cycles {
		tot, hasTot := r.TotalCycles[cls]
		if !hasTot {
			continue
		}
		pc, pt := prev.cycles[cls], prev.total[cls]
		if cur < pc || tot < pt {
			keepBaseline = true
			continue
		}
		dT := tot - pt
		if dT == 0 {
			keepBaseline = true
			continue
		}
		capN := uint64(1)
		if c := r.EngineCap[cls]; c > 1 {
			capN = c
		}
		pct[cls] = clamp(float64(cur-pc) * 100 / (float64(dT) * float64(capN)))
	}
	if keepBaseline {
		// Re-use the old baseline (counters AND timestamp) and the previous
		// percentages so the next interval is computed against a coherent pair.
		for n, v := range prev.pct {
			if _, ok := pct[n]; !ok {
				pct[n] = v
			}
		}
		prev.pct = pct
		t.cur[k] = prev
		return Result{Pct: pct, Valid: true}
	}
	fresh.pct = pct
	t.cur[k] = fresh
	return Result{Pct: pct, Valid: true}
}

func clamp(v float64) float64 {
	switch {
	case v < 0:
		return 0
	case v > 100:
		return 100
	default:
		return v
	}
}
```

### A.3 `internal/collectors/gpu/drmfd/vendormap.go`
```go
// internal/collectors/gpu/drmfd/vendormap.go
package drmfd

import "github.com/example/mcmon/internal/models"

// Usage turns a tracker Result + the raw record into the unified per-process
// shape. integrated selects the memory key for iGPUs.

func some(v float64) models.Opt[float64] { return models.Some(v) }

// MapAMD: amdgpu fdinfo (nanosecond engines).
func MapAMD(r Record, res Result, integrated bool) models.GPUProcessUsage {
	u := models.GPUProcessUsage{Valid: res.Valid}
	mem := r.Mem["drm-memory-vram"]
	if integrated {
		mem += r.Mem["drm-memory-gtt"]
	}
	u.MemoryBytes = models.Some(mem)
	if !res.Valid {
		return u
	}
	gfx, comp := res.Pct["gfx"], res.Pct["compute"]
	u.GPUPct = some(clamp(gfx + comp))
	u.DecodePct = some(res.Pct["dec"])
	u.EncodePct = some(res.Pct["enc"])
	if gfx > 0 {
		u.Kind |= models.KindGraphical
	}
	if comp > 0 {
		u.Kind |= models.KindCompute
	}
	return u
}

// MapI915: i915 fdinfo (nanosecond engines, one video class for enc+dec).
func MapI915(r Record, res Result, integrated bool) models.GPUProcessUsage {
	u := models.GPUProcessUsage{Valid: res.Valid}
	if m, ok := r.Mem["drm-total-local0"]; ok && !integrated {
		u.MemoryBytes = models.Some(m)
	} else if m, ok := r.Mem["drm-total-system0"]; ok {
		u.MemoryBytes = models.Some(m)
	}
	if !res.Valid {
		return u
	}
	render, comp, video := res.Pct["render"], res.Pct["compute"], res.Pct["video"]
	u.GPUPct = some(clamp(render + comp))
	u.EncodePct, u.DecodePct = some(video), some(video)
	if render > 0 {
		u.Kind |= models.KindGraphical
	}
	if comp > 0 {
		u.Kind |= models.KindCompute
	}
	return u
}

// MapXe: xe fdinfo (cycle counters; capacity-aware).
func MapXe(r Record, res Result, integrated bool) models.GPUProcessUsage {
	u := models.GPUProcessUsage{Valid: res.Valid}
	if m, ok := r.Mem["drm-total-vram0"]; ok && !integrated {
		u.MemoryBytes = models.Some(m)
	} else if m, ok := r.Mem["drm-total-system"]; ok {
		u.MemoryBytes = models.Some(m)
	}
	if !res.Valid {
		return u
	}
	rcs, ccs, vcs := res.Pct["rcs"], res.Pct["ccs"], res.Pct["vcs"]
	u.GPUPct = some(clamp(rcs + ccs))
	u.EncodePct, u.DecodePct = some(vcs), some(vcs)
	if rcs > 0 {
		u.Kind |= models.KindGraphical
	}
	if ccs > 0 {
		u.Kind |= models.KindCompute
	}
	return u
}
```

### A.3b `internal/collectors/gpu/drmfd/drmfd_test.go`
```go
// internal/collectors/gpu/drmfd/drmfd_test.go
package drmfd

import (
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/example/mcmon/internal/models"
)

func load(t *testing.T, name string) Record {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "fdinfo", name))
	if err != nil {
		t.Fatal(err)
	}
	r, ok := Parse(b)
	if !ok {
		t.Fatalf("%s: not a DRM fdinfo", name)
	}
	return r
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

func TestParseUnits(t *testing.T) {
	r := load(t, "amdgpu_t0.txt")
	if r.Driver != "amdgpu" || r.PDev != "0000:0a:00.0" || r.ClientID != 12 {
		t.Fatalf("bad header: %+v", r)
	}
	if r.Mem["drm-memory-vram"] != 123456*1024 {
		t.Fatalf("vram bytes = %d", r.Mem["drm-memory-vram"])
	}
	if r.EngineNS["gfx"] != 2000000000 {
		t.Fatal("gfx ns")
	}
	x := load(t, "xe_t0.txt")
	if x.Cycles["vcs"] != 2000 || x.TotalCycles["vcs"] != 10000 || x.EngineCap["vcs"] != 2 {
		t.Fatalf("xe cycles: %+v", x)
	}
	if _, ok := x.EngineNS["capacity-vcs"]; ok {
		t.Fatal("capacity key leaked into EngineNS")
	}
}

func TestI915Nanoseconds(t *testing.T) {
	tr := NewTracker()
	t0 := time.Unix(100, 0)
	r0, r1 := load(t, "i915_t0.txt"), load(t, "i915_t1.txt")
	if res := tr.Observe(t0, 10, r0); res.Valid || res.Skip {
		t.Fatalf("first sight must be Valid=false: %+v", res)
	}
	tr.EndCycle()
	res := tr.Observe(t0.Add(time.Second), 10, r1)
	if !res.Valid {
		t.Fatal("second sample must be valid")
	}
	// render: 0.5e9 ns over 1e9 ns = 50 %; video: 1.0e9 ns / (1e9 * capacity 2) = 50 %
	if !near(res.Pct["render"], 50) || !near(res.Pct["video"], 50) {
		t.Fatalf("pct=%v", res.Pct)
	}
	u := MapI915(r1, res, false)
	if !near(u.GPUPct.V, 50) || !near(u.EncodePct.V, 50) || !near(u.DecodePct.V, 50) {
		t.Fatalf("usage=%+v", u)
	}
	if u.Kind != models.KindGraphical {
		t.Fatalf("kind=%v", u.Kind)
	}
	if u.MemoryBytes.V != 2048*1024 {
		t.Fatalf("mem=%d", u.MemoryBytes.V)
	}
}

func TestXeCycles(t *testing.T) {
	tr := NewTracker()
	t0 := time.Unix(100, 0)
	r0, r1 := load(t, "xe_t0.txt"), load(t, "xe_t1.txt")
	tr.Observe(t0, 11, r0)
	tr.EndCycle()
	// Wall-clock delta is deliberately absurd (60 s): xe MUST ignore it.
	res := tr.Observe(t0.Add(60*time.Second), 11, r1)
	// rcs: (3000-1000)/(20000-10000) = 20 %; vcs: (6000-2000)/(10000*2) = 20 %
	if !near(res.Pct["rcs"], 20) || !near(res.Pct["vcs"], 20) || !near(res.Pct["ccs"], 0) {
		t.Fatalf("pct=%v", res.Pct)
	}
	u := MapXe(r1, res, false)
	if !near(u.GPUPct.V, 20) || !near(u.DecodePct.V, 20) || u.Kind != models.KindGraphical {
		t.Fatalf("usage=%+v", u)
	}
	if u.MemoryBytes.V != 23992*1024 {
		t.Fatalf("mem=%d", u.MemoryBytes.V)
	}
}

func TestAMDAbsentEngineIsZeroAndIGPUMemory(t *testing.T) {
	tr := NewTracker()
	t0 := time.Unix(100, 0)
	r0, r1 := load(t, "amdgpu_t0.txt"), load(t, "amdgpu_t1.txt")
	tr.Observe(t0, 5, r0)
	tr.EndCycle()
	res := tr.Observe(t0.Add(time.Second), 5, r1)
	if !near(res.Pct["gfx"], 60) || !near(res.Pct["dec"], 20) {
		t.Fatalf("pct=%v", res.Pct)
	}
	d := MapAMD(r1, res, false)
	i := MapAMD(r1, res, true)
	if d.MemoryBytes.V != 123456*1024 || i.MemoryBytes.V != (123456+1234)*1024 {
		t.Fatalf("dgpu=%d igpu=%d", d.MemoryBytes.V, i.MemoryBytes.V)
	}
}

func TestDuplicateClientAcrossFDs(t *testing.T) {
	tr := NewTracker()
	r := load(t, "i915_t0.txt")
	now := time.Unix(1, 0)
	if res := tr.Observe(now, 10, r); res.Skip {
		t.Fatal("first fd must not be skipped")
	}
	if res := tr.Observe(now, 10, r); !res.Skip || !res.Dup {
		t.Fatal("dup()'d fd with same client id must be skipped")
	}
	// Same client id seen from ANOTHER pid is legitimate (fork-inherited fd).
	if res := tr.Observe(now, 11, r); res.Skip {
		t.Fatal("other pid must not be skipped")
	}
}

func TestSameClientIDDifferentDevices(t *testing.T) {
	tr := NewTracker()
	a, b := load(t, "i915_t0.txt"), load(t, "i915_t0.txt")
	b.PDev = "0000:04:00.0"
	now := time.Unix(1, 0)
	tr.Observe(now, 10, a)
	if res := tr.Observe(now, 10, b); res.Skip {
		t.Fatal("same client id on a different pdev is a different client")
	}
}

func TestMissingClientIDSkipped(t *testing.T) {
	r := load(t, "i915_t0.txt")
	r.HasClientID = false
	if res := NewTracker().Observe(time.Now(), 1, r); !res.Skip {
		t.Fatal("must skip")
	}
}

func TestClientJoinsMidInterval(t *testing.T) {
	tr := NewTracker()
	t0 := time.Unix(100, 0)
	old0, old1 := load(t, "i915_t0.txt"), load(t, "i915_t1.txt")
	tr.Observe(t0, 10, old0)
	tr.EndCycle()
	tr.Observe(t0.Add(time.Second), 10, old1)
	newcomer := old1
	newcomer.ClientID = 99
	res := tr.Observe(t0.Add(time.Second), 20, newcomer)
	if res.Valid || len(res.Pct) != 0 {
		t.Fatalf("newcomer must contribute nothing: %+v", res)
	}
}

func TestCounterRegressionKeepsBaseline(t *testing.T) {
	tr := NewTracker()
	t0 := time.Unix(100, 0)
	r0, r1 := load(t, "i915_t0.txt"), load(t, "i915_t1.txt")
	tr.Observe(t0, 10, r0)
	tr.EndCycle()
	tr.Observe(t0.Add(time.Second), 10, r1) // 50 %
	tr.EndCycle()
	back := r1
	back.EngineNS = map[string]uint64{"render": 1_000_000_000, "video": 1_500_000_000}
	res := tr.Observe(t0.Add(2*time.Second), 10, back) // render went backwards
	if !res.Valid || !near(res.Pct["render"], 50) {
		t.Fatalf("regression must carry previous pct: %+v", res)
	}
	tr.EndCycle()
	ok := r1
	ok.EngineNS = map[string]uint64{"render": 2_000_000_000, "video": 2_500_000_000}
	res = tr.Observe(t0.Add(3*time.Second), 10, ok)
	// baseline stayed at t0+1s (render 1.5e9): (2.0e9-1.5e9)/2e9 s = 25 %
	if !near(res.Pct["render"], 25) {
		t.Fatalf("pct after recovery = %v", res.Pct)
	}
}

func TestPIDGoneThenReused(t *testing.T) {
	tr := NewTracker()
	r := load(t, "i915_t0.txt")
	t0 := time.Unix(1, 0)
	tr.Observe(t0, 10, r)
	tr.EndCycle()
	tr.ForgetPID(10)
	if res := tr.Observe(t0.Add(time.Second), 10, r); res.Valid {
		t.Fatal("reused PID must restart as first sight")
	}
}
```

### A.3c `internal/collectors/gpu/registry_test.go` (mixed-vendor registry with an absent NVIDIA stack)
```go
// internal/collectors/gpu/registry_test.go
package gpu

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/example/mcmon/internal/collectors/gpu/drmfd"
	"github.com/example/mcmon/internal/models"
)

// fakeXe is an Intel/xe-like DRM backend with no device-level utilisation.
type fakeXe struct{}

func (fakeXe) Vendor() models.Vendor { return models.VendorIntel }
func (fakeXe) Discover(context.Context) ([]models.GPUStatic, error) {
	return []models.GPUStatic{{ID: "0000:03:00.0", Vendor: models.VendorIntel, Driver: "xe", Name: "Arc B60"},
		{ID: "0000:04:00.0", Vendor: models.VendorIntel, Driver: "xe", Name: "Arc B60"}}, nil
}
func (fakeXe) SampleDevices(_ context.Context, now time.Time) ([]models.GPUDynamic, error) {
	return []models.GPUDynamic{{ID: "0000:03:00.0"}, {ID: "0000:04:00.0"}}, nil
}
func (fakeXe) Close() error      { return nil }
func (fakeXe) Drivers() []string { return []string{"xe"} }
func (fakeXe) DeviceByPDev(p string) (string, bool, bool) {
	return p, false, p == "0000:03:00.0" || p == "0000:04:00.0"
}
func (fakeXe) Map(r drmfd.Record, res drmfd.Result, i bool) models.GPUProcessUsage {
	return drmfd.MapXe(r, res, i)
}

type absentNV struct{}

func (absentNV) Vendor() models.Vendor { return models.VendorNVIDIA }
func (absentNV) Discover(context.Context) ([]models.GPUStatic, error) {
	return nil, ErrVendorAbsent
}
func (absentNV) SampleDevices(context.Context, time.Time) ([]models.GPUDynamic, error) {
	return nil, nil
}
func (absentNV) Close() error { return nil }

type fakeSweep struct {
	items [][]FdinfoItem
	n     int
}

func (f *fakeSweep) Sweep(context.Context, time.Time) ([]FdinfoItem, error) {
	i := f.n
	f.n++
	return f.items[i], nil
}

func xeRec(pdev string, client, cyc, tot uint64) drmfd.Record {
	return drmfd.Record{Driver: "xe", PDev: pdev, ClientID: client, HasClientID: true,
		Cycles: map[string]uint64{"rcs": cyc}, TotalCycles: map[string]uint64{"rcs": tot}}
}

func TestMixedVendorsAbsentNVIDIAAndTwoArc(t *testing.T) {
	sw := &fakeSweep{items: [][]FdinfoItem{
		{{PID: 1, Rec: xeRec("0000:03:00.0", 1, 0, 0)}, {PID: 2, Rec: xeRec("0000:04:00.0", 1, 0, 0)}},
		{{PID: 1, Rec: xeRec("0000:03:00.0", 1, 500, 1000)},
			{PID: 1, Rec: xeRec("0000:03:00.0", 1, 500, 1000)}, // dup fd of same client
			{PID: 2, Rec: xeRec("0000:04:00.0", 1, 100, 1000)}},
	}}
	r := NewRegistry(sw, fakeXe{}, absentNV{})
	r.Discover(context.Background())
	if len(r.Warnings) != 0 {
		t.Fatalf("absent vendor must not warn: %v", r.Warnings)
	}
	now := time.Unix(10, 0)
	r.Sample(context.Background(), now)
	got := r.Sample(context.Background(), now.Add(time.Second))
	if len(got) != 2 {
		t.Fatalf("devices=%d", len(got))
	}
	if got[0].Dynamic.UtilizationPct.V != 50 || got[1].Dynamic.UtilizationPct.V != 10 {
		t.Fatalf("util: %v %v", got[0].Dynamic.UtilizationPct, got[1].Dynamic.UtilizationPct)
	}
	// PID 1 on device 0: duplicate fd must NOT double the usage (would be 100).
	if got[0].Procs[1].GPUPct.V != 50 {
		t.Fatalf("pid1=%+v", got[0].Procs[1])
	}
}

var _ = errors.Is
```

### A.4 NVIDIA collector

`internal/collectors/gpu/nvidia/nvidia_nvml.go`
```go
// internal/collectors/gpu/nvidia/nvidia_nvml.go
//go:build cgo && !nonvml

package nvidia

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/NVIDIA/go-nvml/pkg/nvml"

	"github.com/example/mcmon/internal/collectors/gpu"
	"github.com/example/mcmon/internal/models"
)

type Collector struct {
	devs     []nvml.Device
	ids      []string
	lastSeen []uint64 // per device: newest ProcessUtilizationSample.TimeStamp
	inited   bool
}

// New returns a collector. It does not touch NVML until Discover.
func New() *Collector { return &Collector{} }

func (c *Collector) Vendor() models.Vendor { return models.VendorNVIDIA }

// normPCI converts NVML "00000000:03:00.0" to "0000:03:00.0".
func normPCI(b string) string {
	b = strings.ToLower(b)
	if i := strings.IndexByte(b, ':'); i > 4 {
		b = b[i-4:]
	}
	return b
}

func (c *Collector) Discover(ctx context.Context) ([]models.GPUStatic, error) {
	if ret := nvml.Init(); ret != nvml.SUCCESS {
		// Library missing or driver not loaded: vendor absent, not an error.
		return nil, fmt.Errorf("%w: nvml.Init: %s", gpu.ErrVendorAbsent, nvml.ErrorString(ret))
	}
	c.inited = true
	n, ret := nvml.DeviceGetCount()
	if ret != nvml.SUCCESS {
		return nil, fmt.Errorf("nvml.DeviceGetCount: %s", nvml.ErrorString(ret))
	}
	var out []models.GPUStatic
	for i := 0; i < n; i++ {
		d, ret := nvml.DeviceGetHandleByIndex(i)
		if ret != nvml.SUCCESS {
			continue
		}
		pci, _ := d.GetPciInfo()
		busID := make([]byte, 0, len(pci.BusId))
		for _, b := range pci.BusId {
			if b == 0 {
				break
			}
			busID = append(busID, byte(b))
		}
		name, _ := d.GetName()
		id := normPCI(string(busID))
		c.devs, c.ids, c.lastSeen = append(c.devs, d), append(c.ids, id), append(c.lastSeen, 0)
		out = append(out, models.GPUStatic{ID: id, Vendor: models.VendorNVIDIA, Driver: "nvidia", Name: name,
			VendorID: 0x10de, DeviceID: uint16(pci.PciDeviceId >> 16)})
	}
	return out, nil
}

func (c *Collector) SampleDevices(ctx context.Context, now time.Time) ([]models.GPUDynamic, error) {
	out := make([]models.GPUDynamic, 0, len(c.devs))
	for i, d := range c.devs {
		dyn := models.GPUDynamic{ID: c.ids[i], At: now}
		if u, r := d.GetUtilizationRates(); r == nvml.SUCCESS {
			dyn.UtilizationPct, dyn.UtilizationSrc = models.Some(float64(u.Gpu)), "device"
		}
		if m, r := d.GetMemoryInfo_v2(); r == nvml.SUCCESS && m.Total > 0 {
			dyn.VRAMTotal, dyn.VRAMUsed = models.Some(m.Total), models.Some(m.Used)
		}
		if v, _, r := d.GetEncoderUtilization(); r == nvml.SUCCESS {
			dyn.EncoderPct = models.Some(float64(v))
		}
		if v, _, r := d.GetDecoderUtilization(); r == nvml.SUCCESS {
			dyn.DecoderPct = models.Some(float64(v))
		}
		if v, r := d.GetTemperature(nvml.TEMPERATURE_GPU); r == nvml.SUCCESS {
			dyn.TempC = models.Some(float64(v))
		}
		if v, r := d.GetPowerUsage(); r == nvml.SUCCESS {
			dyn.PowerW = models.Some(float64(v) / 1000)
		}
		if v, r := d.GetEnforcedPowerLimit(); r == nvml.SUCCESS {
			dyn.MaxPowerW = models.Some(float64(v) / 1000)
		}
		if v, r := d.GetFanSpeed(); r == nvml.SUCCESS {
			dyn.FanPct = models.Some(float64(v))
		}
		if v, r := d.GetClockInfo(nvml.CLOCK_GRAPHICS); r == nvml.SUCCESS {
			dyn.ClockMHz = models.Some(float64(v))
		}
		if v, r := d.GetMaxClockInfo(nvml.CLOCK_GRAPHICS); r == nvml.SUCCESS {
			dyn.MaxClockMHz = models.Some(float64(v))
		}
		if v, r := d.GetClockInfo(nvml.CLOCK_MEM); r == nvml.SUCCESS {
			dyn.MemClockMHz = models.Some(float64(v))
		}
		if v, r := d.GetCurrPcieLinkGeneration(); r == nvml.SUCCESS {
			dyn.PCIeGen = models.Some(v)
		}
		if v, r := d.GetCurrPcieLinkWidth(); r == nvml.SUCCESS {
			dyn.PCIeLanes = models.Some(v)
		}
		out = append(out, dyn)
	}
	return out, nil
}

func (c *Collector) SampleProcesses(ctx context.Context, now time.Time) (map[string]map[uint32]models.GPUProcessUsage, error) {
	res := map[string]map[uint32]models.GPUProcessUsage{}
	for i, d := range c.devs {
		procs := map[uint32]models.GPUProcessUsage{}
		add := func(list []nvml.ProcessInfo, kind models.GPUKind) {
			for _, p := range list {
				u := procs[p.Pid]
				u.PID, u.Kind, u.Valid = p.Pid, u.Kind|kind, true
				if p.UsedGpuMemory != ^uint64(0) { // NVML_VALUE_NOT_AVAILABLE
					u.MemoryBytes = models.Some(p.UsedGpuMemory)
				}
				procs[p.Pid] = u
			}
		}
		if l, r := d.GetGraphicsRunningProcesses(); r == nvml.SUCCESS {
			add(l, models.KindGraphical)
		}
		if l, r := d.GetComputeRunningProcesses(); r == nvml.SUCCESS {
			add(l, models.KindCompute)
		}
		if l, r := d.GetMPSComputeRunningProcesses(); r == nvml.SUCCESS {
			add(l, models.KindCompute)
		}
		samples, r := d.GetProcessUtilization(c.lastSeen[i])
		if r == nvml.SUCCESS {
			for _, s := range samples {
				u, ok := procs[s.Pid]
				if !ok || s.TimeStamp <= c.lastSeen[i] || s.SmUtil > 100 || s.EncUtil > 100 || s.DecUtil > 100 {
					continue
				}
				u.GPUPct = models.Some(float64(s.SmUtil))
				u.EncodePct = models.Some(float64(s.EncUtil))
				u.DecodePct = models.Some(float64(s.DecUtil))
				procs[s.Pid] = u
				if s.TimeStamp > c.lastSeen[i] {
					c.lastSeen[i] = s.TimeStamp
				}
			}
		}
		res[c.ids[i]] = procs
	}
	return res, nil
}

func (c *Collector) Close() error {
	if c.inited {
		nvml.Shutdown()
		c.inited = false
	}
	return nil
}

var (
	_ gpu.GPUCollector   = (*Collector)(nil)
	_ gpu.ProcessSampler = (*Collector)(nil)
)
```

`internal/collectors/gpu/nvidia/nvidia_stub.go`
```go
// internal/collectors/gpu/nvidia/nvidia_stub.go
//go:build !cgo || nonvml

package nvidia

import (
	"context"
	"time"

	"github.com/example/mcmon/internal/collectors/gpu"
	"github.com/example/mcmon/internal/models"
)

// Collector is the no-op NVIDIA backend used when built without CGO or with
// -tags nonvml. Discover always reports the vendor as absent.
type Collector struct{}

func New() *Collector { return &Collector{} }

func (*Collector) Vendor() models.Vendor { return models.VendorNVIDIA }
func (*Collector) Discover(context.Context) ([]models.GPUStatic, error) {
	return nil, gpu.ErrVendorAbsent
}
func (*Collector) SampleDevices(context.Context, time.Time) ([]models.GPUDynamic, error) {
	return nil, nil
}
func (*Collector) SampleProcesses(context.Context, time.Time) (map[string]map[uint32]models.GPUProcessUsage, error) {
	return nil, nil
}
func (*Collector) Close() error { return nil }

var _ gpu.GPUCollector = (*Collector)(nil)
```

Phase 3 refactors the first file behind an `nvmlAPI` interface for testing. Identifiers verified to exist in go-nvml v0.13.4-1 (compiled): `nvml.ERROR_LIBRARY_NOT_FOUND`, `ERROR_DRIVER_NOT_LOADED`, `ERROR_NOT_SUPPORTED`, `PCIE_UTIL_TX_BYTES`, `PCIE_UTIL_RX_BYTES`, `DEVICE_MIG_ENABLE`, `Device.GetMigMode()`, `Device.GetPcieThroughput(...)`, `Device.GetMaxPcieLinkGeneration()`, `Device.GetMaxPcieLinkWidth()`.

### A.5 Intel memory ioctls

`internal/collectors/gpu/intel/memquery.go`
```go
// internal/collectors/gpu/intel/memquery.go
// Package intel implements the Intel (xe + i915) collector. This file holds the
// device-memory ioctl layer. Structures are encoded by hand (no unsafe struct
// casts) using the UAPI layouts verified against the kernel headers
// (amd64): see spec section 1.8.
package intel

import (
	"encoding/binary"
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// ioctl request numbers, _IOWR('d', 0x40+nr, size). Computed, not hard-coded.
const (
	iocWrite = 1
	iocRead  = 2
)

func iowr(typ, nr, size uintptr) uintptr {
	return (iocRead|iocWrite)<<30 | size<<16 | typ<<8 | nr
}

var (
	// struct drm_xe_device_query = 40 bytes, DRM_XE_DEVICE_QUERY = 0x00.
	ioctlXeDeviceQuery = iowr('d', 0x40+0x00, 40) // 0xC0286440
	// struct drm_i915_query = 16 bytes, DRM_I915_QUERY = 0x39.
	ioctlI915Query = iowr('d', 0x40+0x39, 16) // 0xC0106479
)

const (
	xeQueryMemRegions   = 1 // DRM_XE_DEVICE_QUERY_MEM_REGIONS
	i915QueryMemRegions = 4 // DRM_I915_QUERY_MEMORY_REGIONS
)

var native = binary.NativeEndian

// MemInfo is the device-local memory reported by the kernel.
type MemInfo struct {
	Total     uint64
	Used      uint64
	UsedKnown bool // false when the caller lacks CAP_PERFMON/CAP_SYS_ADMIN
}

//go:noinline
func heapBuf(n int) []byte { return make([]byte, n) } // MUST live on the heap: its address is passed to the kernel as an integer

func ioctl(fd uintptr, req uintptr, p []byte) error {
	_, _, e := unix.Syscall(unix.SYS_IOCTL, fd, req, uintptr(unsafePointer(p)))
	if e != 0 {
		return e
	}
	return nil
}

// QueryXe reads the xe VRAM (or only) memory region. cardPath is /dev/dri/cardN.
func QueryXe(cardPath string) (MemInfo, error) {
	f, err := os.OpenFile(cardPath, os.O_RDWR|unix.O_CLOEXEC, 0)
	if err != nil {
		return MemInfo{}, err
	}
	defer f.Close()
	fd := f.Fd()
	q := heapBuf(40)
	native.PutUint32(q[8:], xeQueryMemRegions) // query
	if err := ioctl(fd, ioctlXeDeviceQuery, q); err != nil {
		return MemInfo{}, err
	}
	size := native.Uint32(q[12:]) // kernel wrote the required size
	if size < 8 {
		return MemInfo{}, errors.New("xe: empty mem_regions reply")
	}
	data := heapBuf(int(size))
	native.PutUint64(q[16:], uint64(uintptrOf(data))) // data pointer
	if err := ioctl(fd, ioctlXeDeviceQuery, q); err != nil {
		return MemInfo{}, err
	}
	return ParseXeRegions(data)
}

// ParseXeRegions decodes drm_xe_query_mem_regions (header 8 B, region 88 B).
func ParseXeRegions(b []byte) (MemInfo, error) {
	if len(b) < 8 {
		return MemInfo{}, errors.New("xe: short reply")
	}
	n := int(native.Uint32(b[0:]))
	var pick = -1
	for i := 0; i < n; i++ {
		off := 8 + i*88
		if off+88 > len(b) {
			return MemInfo{}, errors.New("xe: truncated regions")
		}
		class := native.Uint16(b[off:])
		if class == 1 || n == 1 { // 1 = DRM_XE_MEM_REGION_CLASS_VRAM; iGPU: only region
			pick = off
			break
		}
	}
	if pick < 0 {
		return MemInfo{}, errors.New("xe: no VRAM region")
	}
	total := native.Uint64(b[pick+8:])
	used := native.Uint64(b[pick+16:])
	return MemInfo{Total: total, Used: used, UsedKnown: used != 0}, nil
}

// QueryI915 reads the i915 device-local memory region.
func QueryI915(cardPath string) (MemInfo, error) {
	f, err := os.OpenFile(cardPath, os.O_RDWR|unix.O_CLOEXEC, 0)
	if err != nil {
		return MemInfo{}, err
	}
	defer f.Close()
	fd := f.Fd()
	item := heapBuf(24)
	native.PutUint64(item[0:], i915QueryMemRegions)
	q := heapBuf(16)
	native.PutUint32(q[0:], 1) // num_items
	native.PutUint64(q[8:], uint64(uintptrOf(item)))
	if err := ioctl(fd, ioctlI915Query, q); err != nil {
		return MemInfo{}, err
	}
	length := int32(native.Uint32(item[8:]))
	if length < 16 {
		return MemInfo{}, errors.New("i915: query unsupported or empty")
	}
	data := heapBuf(int(length))
	native.PutUint64(item[16:], uint64(uintptrOf(data)))
	if err := ioctl(fd, ioctlI915Query, q); err != nil {
		return MemInfo{}, err
	}
	return ParseI915Regions(data)
}

// ParseI915Regions decodes drm_i915_query_memory_regions (header 16 B, region 88 B).
func ParseI915Regions(b []byte) (MemInfo, error) {
	if len(b) < 16 {
		return MemInfo{}, errors.New("i915: short reply")
	}
	n := int(native.Uint32(b[0:]))
	pick := -1
	for i := 0; i < n; i++ {
		off := 16 + i*88
		if off+88 > len(b) {
			return MemInfo{}, errors.New("i915: truncated regions")
		}
		class := native.Uint16(b[off:])
		if class == 1 || n == 1 { // 1 = I915_MEMORY_CLASS_DEVICE
			pick = off
			break
		}
	}
	if pick < 0 {
		return MemInfo{}, errors.New("i915: no device region")
	}
	probed := native.Uint64(b[pick+8:])
	unalloc := native.Uint64(b[pick+16:])
	m := MemInfo{Total: probed}
	if unalloc != probed { // equal means the kernel hid the value (no CAP_PERFMON)
		m.Used, m.UsedKnown = probed-unalloc, true
	}
	return m, nil
}
```

`internal/collectors/gpu/intel/unsafeptr.go`
```go
// internal/collectors/gpu/intel/unsafeptr.go
package intel

import "unsafe"

func unsafePointer(b []byte) unsafe.Pointer { return unsafe.Pointer(&b[0]) }
func uintptrOf(b []byte) uintptr            { return uintptr(unsafe.Pointer(&b[0])) }
```

`internal/collectors/gpu/intel/memquery_test.go`
```go
// internal/collectors/gpu/intel/memquery_test.go
package intel

import "testing"

func TestIoctlNumbers(t *testing.T) {
	if ioctlXeDeviceQuery != 0xC0286440 {
		t.Fatalf("xe: %#x", ioctlXeDeviceQuery)
	}
	if ioctlI915Query != 0xC0106479 {
		t.Fatalf("i915: %#x", ioctlI915Query)
	}
}

func region(b []byte, off int, class uint16, a, c uint64) {
	native.PutUint16(b[off:], class)
	native.PutUint64(b[off+8:], a)
	native.PutUint64(b[off+16:], c)
}

func TestParseXe(t *testing.T) {
	b := make([]byte, 8+2*88)
	native.PutUint32(b[0:], 2)
	region(b, 8, 0, 64<<30, 1<<30)    // SYSMEM
	region(b, 8+88, 1, 24<<30, 3<<30) // VRAM
	m, err := ParseXeRegions(b)
	if err != nil || m.Total != 24<<30 || m.Used != 3<<30 || !m.UsedKnown {
		t.Fatalf("%+v %v", m, err)
	}
	region(b, 8+88, 1, 24<<30, 0) // unprivileged: used reads 0
	m, _ = ParseXeRegions(b)
	if m.UsedKnown {
		t.Fatal("used==0 must be unknown")
	}
}

func TestParseI915(t *testing.T) {
	b := make([]byte, 16+2*88)
	native.PutUint32(b[0:], 2)
	region(b, 16, 0, 32<<30, 30<<30)  // SYSTEM
	region(b, 16+88, 1, 8<<30, 6<<30) // DEVICE
	m, err := ParseI915Regions(b)
	if err != nil || m.Total != 8<<30 || m.Used != 2<<30 || !m.UsedKnown {
		t.Fatalf("%+v %v", m, err)
	}
	region(b, 16+88, 1, 8<<30, 8<<30) // unallocated == probed => hidden
	m, _ = ParseI915Regions(b)
	if m.UsedKnown {
		t.Fatal("hidden used must be unknown")
	}
}

func TestTruncated(t *testing.T) {
	b := make([]byte, 8+10)
	native.PutUint32(b[0:], 1)
	if _, err := ParseXeRegions(b); err == nil {
		t.Fatal("want error")
	}
}
```

Note: the ioctl layer is verified by unit tests on synthetic replies and the computed request numbers (`0xC0286440`, `0xC0106479`). It has NOT been exercised against real xe/i915 hardware in the authoring environment `[?]`: Phase 2 acceptance step 4 on the Arc rig is the first live test. If the xe ioctl returns `EINVAL`, check the kernel's `include/uapi/drm/xe_drm.h` against the offsets in §1.8 before changing anything else.

### A.6 Aggregation and app matching

`internal/aggregator/gpufix.go`
```go
// internal/aggregator/gpufix.go
package aggregator

import "github.com/example/mcmon/internal/models"

func minF(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

// FixDevice implements the device-level fix-up (spec 1.5.4). It mutates d.
// procs is the per-PID usage of THIS device only.
func FixDevice(d *models.GPUDynamic, procs map[uint32]models.GPUProcessUsage) {
	var sumGPU, sumEnc, sumDec float64
	var sumMem uint64
	for _, p := range procs {
		if !p.Valid {
			continue
		}
		sumGPU += p.GPUPct.Or(0)
		sumEnc += p.EncodePct.Or(0)
		sumDec += p.DecodePct.Or(0)
		sumMem += p.MemoryBytes.Or(0)
	}
	sumGPU = minF(100, sumGPU)
	switch {
	case d.UtilizationPct.OK:
		if sumGPU > d.UtilizationPct.V {
			d.UtilizationPct = models.Some(sumGPU)
			d.UtilizationSrc = "max(device,process_sum)"
		} else if d.UtilizationSrc == "" {
			d.UtilizationSrc = "device"
		}
	case len(procs) > 0:
		d.UtilizationPct = models.Some(sumGPU)
		d.UtilizationSrc = "process_sum"
	}
	if !d.EncoderPct.OK && len(procs) > 0 {
		d.EncoderPct = models.Some(minF(100, sumEnc))
	}
	if !d.DecoderPct.OK && len(procs) > 0 {
		d.DecoderPct = models.Some(minF(100, sumDec))
	}
	if !d.VRAMUsed.OK && len(procs) > 0 {
		if !d.VRAMTotal.OK || sumMem <= d.VRAMTotal.V {
			d.VRAMUsed = models.Some(sumMem)
		}
	}
}
```

`internal/aggregator/gpufix_test.go`
```go
// internal/aggregator/gpufix_test.go
package aggregator

import (
	"testing"

	"github.com/example/mcmon/internal/models"
)

func proc(gpu float64, mem uint64) models.GPUProcessUsage {
	return models.GPUProcessUsage{Valid: true, GPUPct: models.Some(gpu), MemoryBytes: models.Some(mem)}
}

func TestIntelNoDeviceCounter(t *testing.T) {
	d := models.GPUDynamic{VRAMTotal: models.Some(uint64(16 << 30))}
	FixDevice(&d, map[uint32]models.GPUProcessUsage{1: proc(30, 100), 2: proc(40, 200)})
	if d.UtilizationPct.V != 70 || d.UtilizationSrc != "process_sum" || d.VRAMUsed.V != 300 {
		t.Fatalf("%+v", d)
	}
}

func TestSumCappedAndMaxWithDevice(t *testing.T) {
	d := models.GPUDynamic{UtilizationPct: models.Some(10.0)}
	FixDevice(&d, map[uint32]models.GPUProcessUsage{1: proc(80, 0), 2: proc(80, 0)})
	if d.UtilizationPct.V != 100 || d.UtilizationSrc != "max(device,process_sum)" {
		t.Fatalf("%+v", d)
	}
	d = models.GPUDynamic{UtilizationPct: models.Some(90.0)}
	FixDevice(&d, map[uint32]models.GPUProcessUsage{1: proc(20, 0)})
	if d.UtilizationPct.V != 90 {
		t.Fatalf("%+v", d)
	}
}

func TestInvalidFirstSightIgnored(t *testing.T) {
	d := models.GPUDynamic{}
	p := proc(99, 0)
	p.Valid = false
	FixDevice(&d, map[uint32]models.GPUProcessUsage{1: p})
	if d.UtilizationPct.V != 0 {
		t.Fatalf("%+v", d)
	}
}

func TestUsedExceedingTotalLeftUnknown(t *testing.T) {
	d := models.GPUDynamic{VRAMTotal: models.Some(uint64(100))}
	FixDevice(&d, map[uint32]models.GPUProcessUsage{1: proc(1, 500)})
	if d.VRAMUsed.OK {
		t.Fatal("must stay unknown")
	}
}
```

`internal/aggregator/apps.go`
```go
// internal/aggregator/apps.go
package aggregator

import (
	"sort"

	"github.com/example/mcmon/internal/models"
)

// MergedUsage returns p.Usage plus the usage of its whole descendant subtree.
// visited guards against double counting and cycles; pass the same map for all
// primaries of one app so each PID contributes at most once.
func MergedUsage(procs map[uint32]*models.Process, pid uint32, visited map[uint32]bool) models.UsageStats {
	var out models.UsageStats
	p, ok := procs[pid]
	if !ok || visited[pid] {
		return out
	}
	visited[pid] = true
	out = p.Usage
	for _, c := range p.Children {
		out.Merge(MergedUsage(procs, c, visited))
	}
	return out
}

// PrimaryPIDs implements the primary-process rule of Mission Center's
// update_app(): pids minus every pid that is a direct child of another pid in
// the set. If that leaves nothing, pick the first pid that has children or is
// the last one. pids MUST be sorted ascending and unique.
func PrimaryPIDs(procs map[uint32]*models.Process, pids []uint32) []uint32 {
	in := make(map[uint32]bool, len(pids))
	for _, p := range pids {
		in[p] = true
	}
	secondary := map[uint32]bool{}
	for _, p := range pids {
		if pr, ok := procs[p]; ok {
			for _, c := range pr.Children {
				if in[c] {
					secondary[c] = true
				}
			}
		}
	}
	var primary []uint32
	for _, p := range pids {
		if !secondary[p] {
			primary = append(primary, p)
		}
	}
	if len(primary) == 0 {
		for i, p := range pids {
			if pr, ok := procs[p]; (ok && len(pr.Children) > 0) || i == len(pids)-1 {
				return []uint32{p}
			}
		}
	}
	return primary
}

// AppStats computes primary PIDs and the de-duplicated merged usage of an app.
func AppStats(procs map[uint32]*models.Process, pids []uint32) (primary []uint32, usage models.UsageStats) {
	pids = uniqSorted(pids)
	primary = PrimaryPIDs(procs, pids)
	visited := map[uint32]bool{}
	for _, p := range primary {
		usage.Merge(MergedUsage(procs, p, visited))
	}
	return primary, usage
}

func uniqSorted(in []uint32) []uint32 {
	out := append([]uint32(nil), in...)
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	w := 0
	for i, v := range out {
		if i == 0 || v != out[w-1] {
			out[w] = v
			w++
		}
	}
	return out[:w]
}
```

`internal/aggregator/apps_test.go`
```go
// internal/aggregator/apps_test.go
package aggregator

import (
	"reflect"
	"testing"

	"github.com/example/mcmon/internal/models"
)

func tree() map[uint32]*models.Process {
	mk := func(pid uint32, cpu float64, mem uint64, kids ...uint32) *models.Process {
		return &models.Process{PID: pid, Children: kids, Usage: models.UsageStats{CPUPct: cpu, MemoryBytes: mem}}
	}
	return map[uint32]*models.Process{
		1:   mk(1, 0, 0, 100),
		100: mk(100, 1, 10, 101, 102), // launcher (in app)
		101: mk(101, 2, 20),           // child (in app)
		102: mk(102, 3, 30, 103),      // child (in app)
		103: mk(103, 4, 40),           // grandchild NOT in app.pids
	}
}

func TestPrimaryAndMerged(t *testing.T) {
	procs := tree()
	primary, u := AppStats(procs, []uint32{100, 101, 102})
	if !reflect.DeepEqual(primary, []uint32{100}) {
		t.Fatalf("primary=%v", primary)
	}
	// merged subtree includes 103 even though it is not in app.pids
	if u.CPUPct != 10 || u.MemoryBytes != 100 {
		t.Fatalf("usage=%+v", u)
	}
}

func TestDedupeWhenTwoPrimariesShareADescendant(t *testing.T) {
	procs := tree()
	// 100 and 103 both primary (103 is not a DIRECT child of an app pid within the set {100,103}).
	primary, u := AppStats(procs, []uint32{103, 100, 103})
	if !reflect.DeepEqual(primary, []uint32{100, 103}) {
		t.Fatalf("primary=%v", primary)
	}
	if u.MemoryBytes != 100 { // 103 counted once, not twice
		t.Fatalf("usage=%+v", u)
	}
}

func TestPrimaryFallback(t *testing.T) {
	procs := map[uint32]*models.Process{
		5: {PID: 5, Children: []uint32{6}},
		6: {PID: 6, Children: []uint32{5}}, // pathological cycle: every pid is a child of another
	}
	got := PrimaryPIDs(procs, []uint32{5, 6})
	if !reflect.DeepEqual(got, []uint32{5}) {
		t.Fatalf("got=%v", got)
	}
}
```

`internal/aggregator/appmatch/cgroup.go`
```go
// internal/aggregator/appmatch/cgroup.go
// Package appmatch contains the pure functions used to map processes to apps.
package appmatch

import (
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// unitRe extracts the application id from a systemd unit name following the
// XDG "Systemd and desktop environments" naming scheme:
//
//	app[lication]-<launcher>-<APPID>@<instance>.service
//	app-<launcher>-<APPID>-<random>.scope
//	app-flatpak-<APPID>-<n>.scope, dbus-<bus>-<APPID>@<n>.service
//
// (Go RE2: no lookaround, uses lazy quantifiers instead.)
var unitRe = regexp.MustCompile(`^(?:apps|app|flatpak|dbus)-(?:[^-]*-)?(?:([^-]+)-[^-]*\.scope|([^@]+?)(?:@[^@]*)?\.(?:service|slice))$`)

// AppIDFromUnit returns the (unescaped) application id for a unit name, or "".
func AppIDFromUnit(unit string) string {
	m := unitRe.FindStringSubmatch(unit)
	if m == nil {
		return ""
	}
	id := m[1]
	if id == "" {
		id = m[2]
	}
	return systemdUnescape(id)
}

// systemdUnescape decodes \xNN escapes. If the result is not valid UTF-8 the
// input is returned unchanged.
func systemdUnescape(s string) string {
	if !strings.Contains(s, `\x`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] == '\\' && i+3 < len(s) && s[i+1] == 'x' {
			if n, err := strconv.ParseUint(s[i+2:i+4], 16, 8); err == nil {
				b.WriteByte(byte(n))
				i += 4
				continue
			}
		}
		b.WriteByte(s[i])
		i++
	}
	if out := b.String(); utf8.ValidString(out) {
		return out
	}
	return s
}

// LastCgroupComponent returns the last path element of a cgroup v2 line
// "0::/user.slice/.../app-gnome-foo-1.scope".
func LastCgroupComponent(line string) string {
	line = strings.TrimSpace(line)
	if i := strings.LastIndexByte(line, '/'); i >= 0 {
		return line[i+1:]
	}
	return ""
}
```

`internal/aggregator/appmatch/cgroup_test.go`
```go
// internal/aggregator/appmatch/cgroup_test.go
package appmatch

import "testing"

func TestAppIDFromUnit(t *testing.T) {
	cases := []struct{ unit, want string }{
		{"app-gnome-org.gnome.Evince@12345.service", "org.gnome.Evince"},
		{"app-org.gnome.Evince-12345.scope", "org.gnome.Evince"},
		{"app-flatpak-org.mozilla.firefox-4242.scope", "org.mozilla.firefox"},
		{"app-gnome-firefox-8191.scope", "firefox"},
		{"dbus-:1.2-org.kde.kdeconnect@0.service", "org.kde.kdeconnect"},
		{`app-org.foo\x2dbar.service`, "org.foo-bar"},
		{"app-org.kde.dolphin@autostart.service", "org.kde.dolphin"},
		{"app-steam@12.service", "steam"},
		{"dbus.service", ""},
		{"user.slice", ""},
		{"session-3.scope", ""},
		{"random-thing.scope", ""},
		{"", ""},
	}
	for _, c := range cases {
		if got := AppIDFromUnit(c.unit); got != c.want {
			t.Errorf("AppIDFromUnit(%q) = %q, want %q", c.unit, got, c.want)
		}
	}
}

func TestLastCgroupComponent(t *testing.T) {
	got := LastCgroupComponent("0::/user.slice/user-1000.slice/user@1000.service/app.slice/app-gnome-foo-1.scope\n")
	if got != "app-gnome-foo-1.scope" {
		t.Fatal(got)
	}
}
```

### A.7 TUI helpers

`internal/tui/spark.go`
```go
// internal/tui/spark.go
package tui

// Ring is a fixed-capacity history buffer.
type Ring struct {
	buf  []float64
	next int
	n    int
}

// NewRing creates a ring with the given capacity (>=1).
func NewRing(capacity int) *Ring {
	if capacity < 1 {
		capacity = 1
	}
	return &Ring{buf: make([]float64, capacity)}
}

// Push appends v, evicting the oldest value when full.
func (r *Ring) Push(v float64) {
	r.buf[r.next] = v
	r.next = (r.next + 1) % len(r.buf)
	if r.n < len(r.buf) {
		r.n++
	}
}

// Values returns the samples oldest-first.
func (r *Ring) Values() []float64 {
	out := make([]float64, 0, r.n)
	start := (r.next - r.n + len(r.buf)) % len(r.buf)
	for i := 0; i < r.n; i++ {
		out = append(out, r.buf[(start+i)%len(r.buf)])
	}
	return out
}

var blocks = []rune("▁▂▃▄▅▆▇█")

// Spark renders vals as a width-cell sparkline. Values are scaled against max
// (pass 100 for percentages; pass 0 to auto-scale to the window maximum).
// Fewer samples than width are right-aligned and left-padded with spaces; more
// samples than width keep the newest.
func Spark(vals []float64, width int, max float64) string {
	if width <= 0 {
		return ""
	}
	if len(vals) > width {
		vals = vals[len(vals)-width:]
	}
	if max <= 0 {
		for _, v := range vals {
			if v > max {
				max = v
			}
		}
	}
	out := make([]rune, 0, width)
	for i := 0; i < width-len(vals); i++ {
		out = append(out, ' ')
	}
	for _, v := range vals {
		if max <= 0 || v <= 0 {
			out = append(out, blocks[0])
			continue
		}
		idx := int(v/max*float64(len(blocks)-1) + 0.5)
		if idx > len(blocks)-1 {
			idx = len(blocks) - 1
		}
		out = append(out, blocks[idx])
	}
	return string(out)
}
```

`internal/tui/spark_test.go`
```go
// internal/tui/spark_test.go
package tui

import "testing"

func TestSpark(t *testing.T) {
	if got := Spark([]float64{0, 50, 100}, 5, 100); got != "  ▁▅█" {
		t.Fatalf("%q", got)
	}
	if got := Spark([]float64{1, 2, 3, 4}, 2, 100); got != "▁▁" {
		t.Fatalf("%q", got)
	}
	if got := Spark([]float64{0, 5, 10}, 3, 0); got != "▁▅█" {
		t.Fatalf("%q", got)
	}
}

func TestRing(t *testing.T) {
	r := NewRing(3)
	for i := 1; i <= 5; i++ {
		r.Push(float64(i))
	}
	v := r.Values()
	if len(v) != 3 || v[0] != 3 || v[2] != 5 {
		t.Fatalf("%v", v)
	}
}
```

---

## Appendix B. fdinfo fixtures and expected values

Create these under `internal/testdata/fdinfo/` (`<TAB>` stands for one literal tab character after the colon, as the kernel prints it; the parser also accepts spaces).

`internal/testdata/fdinfo/i915_t0.txt`
```text
pos:<TAB>0
flags:<TAB>02100002
mnt_id:<TAB>26
ino:<TAB>1234
drm-driver:<TAB>i915
drm-pdev:<TAB>0000:03:00.0
drm-client-id:<TAB>42
drm-engine-render:<TAB>1000000000 ns
drm-engine-copy:<TAB>0 ns
drm-engine-video:<TAB>500000000 ns
drm-engine-capacity-video:<TAB>2
drm-engine-video-enhance:<TAB>0 ns
drm-total-local0:<TAB>2048 KiB
drm-total-system0:<TAB>128 KiB
```
`internal/testdata/fdinfo/i915_t1.txt`
```text
pos:<TAB>0
flags:<TAB>02100002
mnt_id:<TAB>26
ino:<TAB>1234
drm-driver:<TAB>i915
drm-pdev:<TAB>0000:03:00.0
drm-client-id:<TAB>42
drm-engine-render:<TAB>1500000000 ns
drm-engine-copy:<TAB>0 ns
drm-engine-video:<TAB>1500000000 ns
drm-engine-capacity-video:<TAB>2
drm-engine-video-enhance:<TAB>0 ns
drm-total-local0:<TAB>2048 KiB
drm-total-system0:<TAB>128 KiB
```
`internal/testdata/fdinfo/xe_t0.txt`
```text
drm-driver:<TAB>xe
drm-client-id:<TAB>7
drm-pdev:<TAB>0000:03:00.0
drm-total-system:<TAB>0
drm-total-gtt:<TAB>4096 KiB
drm-total-vram0:<TAB>23992 KiB
drm-resident-vram0:<TAB>23992 KiB
drm-cycles-rcs:<TAB>1000
drm-total-cycles-rcs:<TAB>10000
drm-cycles-vcs:<TAB>2000
drm-total-cycles-vcs:<TAB>10000
drm-engine-capacity-vcs:<TAB>2
drm-cycles-ccs:<TAB>0
drm-total-cycles-ccs:<TAB>10000
```
`internal/testdata/fdinfo/xe_t1.txt`
```text
drm-driver:<TAB>xe
drm-client-id:<TAB>7
drm-pdev:<TAB>0000:03:00.0
drm-total-system:<TAB>0
drm-total-gtt:<TAB>4096 KiB
drm-total-vram0:<TAB>23992 KiB
drm-resident-vram0:<TAB>23992 KiB
drm-cycles-rcs:<TAB>3000
drm-total-cycles-rcs:<TAB>20000
drm-cycles-vcs:<TAB>6000
drm-total-cycles-vcs:<TAB>20000
drm-engine-capacity-vcs:<TAB>2
drm-cycles-ccs:<TAB>0
drm-total-cycles-ccs:<TAB>20000
```
`internal/testdata/fdinfo/amdgpu_t0.txt`
```text
pos:<TAB>0
drm-driver:<TAB>amdgpu
drm-pdev:<TAB>0000:0a:00.0
drm-client-id:<TAB>12
drm-memory-vram:<TAB>123456 KiB
drm-memory-gtt:<TAB>1234 KiB
drm-memory-cpu:<TAB>0 KiB
drm-engine-gfx:<TAB>2000000000 ns
drm-engine-compute:<TAB>0 ns
drm-engine-dec:<TAB>100000000 ns
```
`internal/testdata/fdinfo/amdgpu_t1.txt`
```text
pos:<TAB>0
drm-driver:<TAB>amdgpu
drm-pdev:<TAB>0000:0a:00.0
drm-client-id:<TAB>12
drm-memory-vram:<TAB>123456 KiB
drm-memory-gtt:<TAB>1234 KiB
drm-memory-cpu:<TAB>0 KiB
drm-engine-gfx:<TAB>2600000000 ns
drm-engine-compute:<TAB>0 ns
drm-engine-dec:<TAB>300000000 ns
```

Expected results (sample 2 taken 1.000 s after sample 1 for the nanosecond drivers; 60 s for xe to prove wall-clock independence):

| Fixture pair | Key | Calculation | Result |
|---|---|---|---|
| i915 | `render` | (1 500 000 000 − 1 000 000 000) ns / 1 000 000 000 ns | 50 % |
| i915 | `video` (capacity 2) | (1 500 000 000 − 500 000 000) / (1 000 000 000 × 2) | 50 % ⇒ `encode = decode = 50` |
| i915 | memory | `drm-total-local0: 2048 KiB` | 2 097 152 B |
| xe | `rcs` | (3000 − 1000) / (20000 − 10000) | 20 % |
| xe | `vcs` (capacity 2) | (6000 − 2000) / ((20000 − 10000) × 2) | 20 % ⇒ `encode = decode = 20` |
| xe | `ccs` | 0 / 10000 | 0 % |
| xe | memory | `drm-total-vram0: 23992 KiB` | 24 567 808 B |
| amdgpu | `gfx` | (2 600 000 000 − 2 000 000 000) / 1 000 000 000 | 60 % |
| amdgpu | `dec` | (300 000 000 − 100 000 000) / 1 000 000 000 | 20 % |
| amdgpu | memory dGPU | `drm-memory-vram: 123456 KiB` | 126 418 944 B |
| amdgpu | memory iGPU | + `drm-memory-gtt: 1234 KiB` | 127 682 560 B |

Mandatory behavioural cases (all implemented in `drmfd_test.go`): first sight ⇒ `Valid=false`; duplicate `(pdev, client)` within one PID in one cycle ⇒ skipped; the same client id from another PID ⇒ accepted; the same client id on another device ⇒ different client; client without `drm-client-id` ⇒ skipped; client joining mid-interval contributes 0; counter regression ⇒ baseline kept and previous percent carried; PID reuse ⇒ `ForgetPID` ⇒ first sight.

---

## Appendix C. Additional test vectors

**C.1 cgroup unit names** (`appmatch.AppIDFromUnit`; 13 cases already in `cgroup_test.go`): the five vectors of §1.11 Step 1, plus `app-flatpak-org.mozilla.firefox-4242.scope` → `org.mozilla.firefox`, `app-gnome-firefox-8191.scope` → `firefox`, `app-org.kde.dolphin@autostart.service` → `org.kde.dolphin`, `app-steam@12.service` → `steam`, `session-3.scope` → none.

**C.2 Process display name** (§1.10): `exe=""`, `cmd=["/opt/foo bar/baz:"]` ⇒ first whitespace-separated token `/opt/foo`, last `/` component `foo`, a trailing `:` stripped ⇒ `foo`. `exe="/usr/bin/wine64-preloader"`, `cmd=["C:\Program Files\Game\game.exe"]` ⇒ basename starts with `wine` ⇒ last component after splitting on `\` then `/` ⇒ `game.exe`. `exe="/usr/bin/firefox"` ⇒ `firefox`; `exe=""`, `cmd=[]`, `name="kworker/0:1"` ⇒ `kworker/0:1`.

**C.3 PCIe speed strings**: `"2.5 GT/s PCIe"` ⇒ 1, `"5.0 GT/s PCIe"` ⇒ 2, `"8.0 GT/s PCIe"` ⇒ 3, `"16.0 GT/s PCIe"` ⇒ 4, `"32.0 GT/s PCIe"` ⇒ 5, `"64.0 GT/s PCIe"` ⇒ 6; unknown ⇒ `None`.

**C.4 Intel power**: energy `1000000000` µJ at t0, `1080000000` µJ at t0+1 s ⇒ 80 W; with Δt = 0.5 s and the same energy delta ⇒ 160 W.

---

## Appendix D. Open items for the implementing agent

Items tagged `[?]` in this document are not verified from source or kernel documentation in the authoring environment. Resolve each by the cheapest check and record the answer in `docs/DECISIONS.md`:

| # | Item | How to resolve |
|---|---|---|
| Q1 | Whether the xe memory ioctl works with a render node, or needs the card node, unprivileged | `go test -run TestLiveXeMem ./internal/collectors/gpu/intel/` on an Arc host (write the test; skip when absent) |
| Q2 | Battlemage (B60) hwmon attribute names on the running kernel | Phase 2 `bindings` output; compare with `ls /sys/class/drm/card*/device/hwmon/hwmon*/` |
| Q3 | Whether IGT `intel_gpu_top`/`gputop` supports xe on the installed version (used as a cross-check only) | `intel_gpu_top -L` |
| Q4 | `perf_event_paranoid` effect on optional PMU frequency path (not implemented in v1) | skip |
| Q5 | Snap UUID-strip rule on a real Snap host | run on Ubuntu with a Snap app; else keep the test skipped |
| Q6 | OpenRC state directories (`/run/openrc/{started,failed,starting}`) | check on a Gentoo/OpenRC host: `ls /run/openrc/` |
| Q7 | `amdgpu` `encode_decode_shared` heuristic (`gfx_target_version ≥ 110000`) | compare with `/sys/class/kfd/kfd/topology/nodes/*/properties` on an RDNA3 host |
| Q8 | Licences of dependencies | `go-licenses report ./...` |
| Q9 | IGT/`nvtop` parity tolerance on xe multi-instance engines | compare `vcs` percentages for a video-transcode workload |

---

## Appendix E. Sources consulted

- Mission Center: https://gitlab.com/mission-center-devs/mission-center (revision `f8f5b394ee65e5197e8d04d88de1748759cf2a02`)
- Magpie / gng: https://gitlab.com/mission-center-devs/gng (revision `b5339d326cd4a6787db2859a26ec5a110faa83b6`, v1.2.0)
- app-detection (MIT): https://gitlab.com/mission-center-devs/app-detection (revision `26b93b8c6f0de6912f0a17022f7ece76bad87612`)
- nvtop: https://github.com/Syllo/nvtop (revision `71094a9f7dfbfe7cbe9faebfdf055e580a034283`)
- Linux DRM usage stats: https://docs.kernel.org/gpu/drm-usage-stats.html ; Xe: https://docs.kernel.org/gpu/xe/xe-drm-usage-stats.html ; i915: https://docs.kernel.org/gpu/i915.html ; amdgpu thermal/hwmon: https://docs.kernel.org/gpu/amdgpu/thermal.html ; amdgpu driver misc (VRAM/GTT, `pcie_bw`): https://docs.kernel.org/gpu/amdgpu/driver-misc.html
- Kernel sources: https://github.com/torvalds/linux/blob/master/drivers/gpu/drm/xe/xe_drm_client.c , https://github.com/torvalds/linux/blob/master/drivers/gpu/drm/amd/amdgpu/amdgpu_fdinfo.c , https://github.com/torvalds/linux/blob/master/Documentation/ABI/testing/sysfs-driver-intel-xe-hwmon
- go-nvml: https://github.com/NVIDIA/go-nvml ; Bubble Tea v2 upgrade guide: https://github.com/charmbracelet/bubbletea/blob/main/UPGRADE_GUIDE_V2.md ; Go module proxy (version pins): https://proxy.golang.org
