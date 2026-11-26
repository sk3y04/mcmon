# Verify on hardware

Items marked `[?]` in `docs/SPEC.md` that could not be verified in the
authoring environment, plus the live checks already performed. Each entry
states the exact command a human should run and what result confirms (or
refutes) the assumption.

Updated at the end of every phase.

## Environment used for the live checks

- Gentoo, kernel 6.18.63-gentoo-dist-bin, Go 1.27.3.
- AMD Ryzen Threadripper PRO 5955WX (32 logical CPUs), 62 GiB RAM, ZFS root.
- 2 × Intel Arc Pro B60 (`xe`, PCI `0000:43:00.0`, `0000:63:00.0`, kernel
  driver `xe`, renderD130/renderD129).
- 1 × NVIDIA GeForce RTX 3090 (`0000:01:00.0`, driver 615.78.08).
- No AMD GPU.

## Resolved on this hardware

### Q2 — Battlemage (B60) hwmon attributes — RESOLVED

```
ls /sys/class/drm/card2/device/hwmon/hwmon*/ 
```

Observed on both B60s: `name=xe`, `temp2_input` (package), `temp3_input`
(VRAM), `temp4_input`, `temp5_input`, `energy1_input` (card), `energy2_input`
(package), `power1_cap`, `power1_crit`, `power1_label`, `fan1_input` (RPM).
There is **no** `pwm1*`, so `fan_pct` stays `null` and only `fan_rpm` is shown —
matching the spec's "RPM (no % available; show RPM)".

`./mcmon --dump-json --only=gpu` on this host reports, per card:
`clock_mhz` 1200 (cur) / `max_clock_mhz` 2400, `temp_c` 60-62, `power_w`
~39.6 (from the 64-bit energy counter), `max_power_w` 200, `fan_rpm` 883-988,
`vram_total` 25669140480, `pcie_gen` 4 × 8 lanes.

### Q1 — xe memory ioctl on the card node, unprivileged — RESOLVED (card node)

`./mcmon --dump-json --only=gpu | jq '.gpus[0].dynamic.vram_used'` returns a
non-zero byte count (e.g. 29863936) as a normal user, so
`DRM_IOCTL_XE_DEVICE_QUERY / MEM_REGIONS` works on `/dev/dri/cardN` without
CAP_PERFMON on this kernel (6.18). The render-node variant was not needed and is
not used by the collector.

To re-check on another machine:

```sh
./mcmon --dump-json --only=gpu | jq '.gpus[]|{id:.static.id,vram_used:.dynamic.vram_used}'
```

`vram_used: null` plus a `warnings.gpu` entry containing `vram_used_from_fdinfo`
means the ioctl or the `used` field needed privileges there.

### Per-process attribution on xe — RESOLVED

With `ffmpeg -vaapi_device /dev/dri/renderD130 ... -c:v h264_vaapi` running:

```sh
./mcmon --dump-json --only=gpu --interval=2s | jq '.gpus[]|{id:.static.id,enc:.dynamic.encoder_pct,nonzero:[.procs|to_entries[]|select((.value.encode_pct//0)>0)]}'
```

Result: only `0000:43:00.0` showed `encoder_pct` ≈ 31 %, its `procs` contained
the ffmpeg PID with `encode_pct` 31.4 and `memory_bytes` 64118784, and the
second B60 stayed at 0. This confirms the shared fdinfo engine, the
`(pdev, client-id)` dedupe and the capacity-aware `vcs` division on real
hardware.

### NVML build — RESOLVED with a toolchain caveat

```sh
go build -tags nvml -o mcmon-nvml ./cmd/mcmon
LD_PRELOAD=/usr/lib64/libnvidia-ml.so.1 ./mcmon-nvml --dump-json --only=gpu
```

lists `0000:01:00.0 nvidia "NVIDIA GeForce RTX 3090"` together with the two Arc
cards. Without `LD_PRELOAD` the binary fails to start on this Gentoo toolchain
(`-fno-plt` + go-nvml's deferred symbol resolution); see DECISIONS P2-1.

## Still open

### Q3 — IGT `intel_gpu_top` / `gputop` cross-check

`intel_gpu_top` and `gputop` are not installed on this host. On a machine that
has them:

```sh
intel_gpu_top -L          # lists xe engines when supported
intel_gpu_top -d pci:0000:43:00.0
```

Compare `vcs` (video) percentages against
`./mcmon --dump-json --only=gpu | jq '.gpus[].procs'` while an encode runs.
Tolerance ±5 percentage points.

### Q5 — Snap UUID strip rule

Skipped: no Snap host here. `SnapAppID` is unit-tested from the specification
and the test is `t.Skip`ped where a real snap cgroup is required.

### Q6 — OpenRC state directories

This host runs systemd, so the OpenRC fallback stays unimplemented/unverified.
On a Gentoo/OpenRC host run `ls /run/openrc/` and confirm `started/`, `failed/`,
`starting/` before enabling that path.

### Q7 — amdgpu `encode_decode_shared` heuristic

No AMD GPU available. On an RDNA3 host:

```sh
cat /sys/class/kfd/kfd/topology/nodes/*/properties | grep gfx_target_version
```

and confirm that `gfx_target_version >= 110000` coincides with VCN4
(shared encode/decode engine). Until then the collector leaves
`encode_decode_shared` false.

### Q9 — xe multi-instance engine parity

The B60s report `drm-engine-capacity-vcs` in fdinfo; our `vcs` percentage
divides by that capacity. Cross-check against `intel_gpu_top` (Q3) on a
transcode workload once IGT is installed.

## Future hardware checks (Intel Arc / xe)

These are the remaining checks that need a real Arc machine (this one, or a
fresh one after a driver/kernel upgrade):

1. `ls /sys/class/drm/card*/device/hwmon/hwmon*/` — confirm the bound attribute
   set matches `bindings.<pci>` in `--dump-json` (kernel upgrades can add
   `temp6..21_input` VRAM channels).
2. `./mcmon --dump-json --only=gpu | jq '.gpus[]|{id:.static.id,driver:.static.driver,pcie_gen:.dynamic.pcie_gen,pcie_lanes:.dynamic.pcie_lanes,max_pcie_gen:.static.max_pcie_gen}'`
   — both B60s must report gen 4 × 8 (not 1 × 1 from the on-card switch).
3. Run a render workload (not just video encode) and confirm `utilization_pct`
   rises on exactly one card: `./mcmon --dump-json --only=gpu --interval=2s`.
4. `intel_gpu_top -d pci:0000:43:00.0` parity (Q3/Q9).
5. Hot-unplug / driver reset: `echo 1 > /sys/bus/pci/devices/0000:63:00.0/remove`
   (as root) must make the device disappear from `gpus` without a panic.
6. With `perf_event_paranoid` ≤ 1, optionally compare the sysfs clock against
   the `xe_0000_43_00_0` PMU `gt-actual-frequency` event.
## Addendum — NVML parity (Phase 3)

Measured on this host with `go build -tags nvml` and
`LD_PRELOAD=/usr/lib64/libnvidia-ml.so.1`:

```
mcmon:      util 22 %  vram 1826684928 B  temp 40 C  power 36.016 W  fan 50 %  clock 210/2100 MHz  8 procs
nvidia-smi: util 22 %  vram 1743 MiB      temp 40 C  power 36.02 W   fan 50 %  clock 210 MHz
```

The tagged test binary needs the same preprocessing on `-fno-plt` toolchains:

```sh
LD_PRELOAD=/usr/lib64/libnvidia-ml.so.1 go test -tags nvml ./internal/collectors/gpu/nvidia/
```

## Phase 6 addendum — TUI checks on the Arc host

The TUI is verified on this host (2 × Arc Pro B60 + RTX 3090): all four tabs
render, `2/3/4` switch tabs, `j/k` move, `s` sorts, `/` filters and `q` restores
the terminal. The remaining hardware-specific checks are:

1. Performance tab, GPU rows: select each Arc card (`h`/`l`) and confirm the
   detail pane shows clock/cur+max, package temperature (`temp2`), fan RPM,
   power from the energy counter, and PCIe gen × lanes (4 × 8 on the B60s, not
   1 × 1).
2. Top-5 per-process GPU list under the GPU detail: run a render or transcode
   workload and confirm the workload PID appears with a non-zero percentage.
3. `mcmon --dump-json --only=gpu` after a hot-unplug
   (`echo 1 > /sys/bus/pci/devices/0000:63:00.0/remove` as root): the device
   must disappear without a panic; the TUI's GPU row disappears on the next
   tick and the selection moves to a neighbour.
4. Services tab on the Arc host: `enter` on a unit shows up to five journal
   lines; `u/d/r/e/D` on a root-owned unit without a polkit agent must show
   "needs polkit agent or root" in the footer, not hang.

## Completion state

`./mcmon --dump-json --interval=1s` prints one valid document with cpu, memory,
disks, networks, gpus, processes, apps and services populated on this machine;
`./mcmon` starts the Bubble Tea v2 TUI and exits cleanly on `q`.
