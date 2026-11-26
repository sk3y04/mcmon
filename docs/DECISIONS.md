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