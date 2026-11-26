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