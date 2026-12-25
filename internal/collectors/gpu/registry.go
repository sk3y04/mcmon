package gpu

import (
	"context"
	"errors"
	"maps"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sk3y04/mcmon/internal/collectors/gpu/drmfd"
	"github.com/sk3y04/mcmon/internal/models"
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
	collectors  []Collector
	sweeper     FdinfoSweeper // may be nil: no DRM attribution
	tracker     *drmfd.Tracker
	statics     map[string]models.GPUStatic
	owner       map[string]Collector // device ID -> collector
	active      []Collector          // collectors whose Discover succeeded
	drmByDriver map[string]DRMBackend
	hasDRM      bool
	// sweepEvery thins the fdinfo walk: 1 (default) sweeps every tick, N sweeps
	// every Nth tick and carries the previous fdinfo attribution in between.
	sweepEvery atomic.Int32
	// procsNeeded controls whether per-process GPU attribution is consumed by
	// the UI. When false and every active DRM device has a hardware/PMU
	// utilisation counter, fdinfo sweeps and vendor process queries are skipped.
	procsNeeded          atomic.Bool
	allDRMHaveDeviceUtil bool
	tick                 uint64
	// lastFDinfo holds the fdinfo-attributed usage of the last sweep, per
	// device. Between sweeps it is MERGED with the freshly sampled vendor
	// process maps (NVML), never substituted for them.
	lastFDinfo map[string]map[uint32]models.GPUProcessUsage
	// needsRediscover is set by Sample when a vendor reports a device that
	// Discover has never seen (hot-plug).
	needsRediscover bool
	sysRoot         string
	rank            rankCache
	Warnings        []string
}

// NewRegistry builds a registry. Order of collectors is irrelevant.
func NewRegistry(sw FdinfoSweeper, cs ...Collector) *Registry {
	r := &Registry{
		collectors: cs,
		sweeper:    sw,
		tracker:    drmfd.NewTracker(),
		statics:    map[string]models.GPUStatic{},
		owner:      map[string]Collector{},
	}
	r.procsNeeded.Store(true)
	return r
}

// SetSysRoot configures the sysfs root used as a fallback when ranking GPUs
// that do not expose a DRM card path (for example, NVIDIA without modesetting).
func (r *Registry) SetSysRoot(sysRoot string) {
	r.sysRoot = sysRoot
}

// SetSweepEvery sets the fdinfo sweep cadence (--gpu-proc-every). Values below 1
// mean every tick. On the ticks between sweeps the previous fdinfo attribution
// is reused (merged with fresh vendor process data), so the process table keeps
// showing GPU use instead of blinking.
func (r *Registry) SetSweepEvery(n int) {
	if n < 1 {
		n = 1
	}
	r.sweepEvery.Store(int32(n))
}

// SetProcsNeeded informs the registry whether the UI currently consumes
// per-process GPU usage. When false, NVML process sampling is skipped, and the
// DRM fdinfo sweep is also skipped once every active DRM device is confirmed
// to provide a device-level utilisation counter.
func (r *Registry) SetProcsNeeded(needed bool) {
	r.procsNeeded.Store(needed)
}

// Discover probes every collector. ErrVendorAbsent is not a warning, but a
// collector may explain an absence that the user can act on (for example an
// NVIDIA driver present while the binary was built without NVML support).
// Discover is re-runnable: it rebuilds the device set from scratch so that a
// device which disappeared cannot survive a re-discovery, and a hot-plugged one
// appears within one call. The new maps are swapped in whole, so a vendor that
// fails transiently cannot leave the registry half-populated.
func (r *Registry) Discover(ctx context.Context) {
	active := make([]Collector, 0, len(r.collectors))
	statics := make(map[string]models.GPUStatic, len(r.statics))
	owner := make(map[string]Collector, len(r.owner))
	drmByDriver := map[string]DRMBackend{}
	for _, c := range r.collectors {
		devs, err := c.Discover(ctx)
		if err != nil {
			if errors.Is(err, ErrVendorAbsent) {
				if a, ok := c.(interface{ AbsentReason() string }); ok {
					if reason := a.AbsentReason(); reason != "" {
						r.Warnings = append(r.Warnings, string(c.Vendor())+": "+reason)
					}
				}
				continue
			}
			r.Warnings = append(r.Warnings, string(c.Vendor())+": "+err.Error())
			continue
		}
		if len(devs) == 0 {
			continue
		}
		active = append(active, c)
		if be, ok := c.(DRMBackend); ok {
			for _, drv := range be.Drivers() {
				drmByDriver[drv] = be
			}
		}
		for _, d := range devs {
			statics[d.ID], owner[d.ID] = d, c
		}
	}
	r.active, r.statics, r.owner = active, statics, owner
	r.drmByDriver = drmByDriver
	r.hasDRM = len(drmByDriver) > 0
	r.allDRMHaveDeviceUtil = false
	r.needsRediscover = false
	r.rank.reset(statics, r.sysRoot)
}

// NeedsRediscover reports whether the last Sample saw a device the registry has
// no static record for, i.e. a hot-plug since the last Discover.
func (r *Registry) NeedsRediscover() bool { return r.needsRediscover }

// EACCESCount reports how many PIDs refused their fd directory in the last
// fdinfo sweep, or 0 when the sweeper does not expose the counter.
func (r *Registry) EACCESCount() int {
	if e, ok := r.sweeper.(interface{ EACCESCount() int }); ok {
		return e.EACCESCount()
	}
	return 0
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
	procsNeeded := r.procsNeeded.Load()
	warn := func(s string) { mu.Lock(); r.Warnings = append(r.Warnings, s); mu.Unlock() }
	for _, c := range r.active {
		wg.Go(func() {
			ds, err := c.SampleDevices(ctx, now)
			if err != nil {
				warn(string(c.Vendor()) + " devices: " + err.Error())
			}
			mu.Lock()
			for _, d := range ds {
				dynamics[d.ID] = d
			}
			mu.Unlock()
			if procsNeeded {
				if ps, ok := c.(ProcessSampler); ok {
					m, err := ps.SampleProcesses(ctx, now)
					if err != nil {
						warn(string(c.Vendor()) + " processes: " + err.Error())
					}
					mu.Lock()
					maps.Copy(procs, m)
					mu.Unlock()
				}
			}
		})
	}
	r.tick++
	// Skip the fdinfo sweep completely when collectors are configured and none
	// of the active ones use DRM (e.g. NVIDIA-only or headless hosts), or when
	// per-process GPU stats are not needed and every active DRM device already
	// reports a device-level counter.
	every := max(int(r.sweepEvery.Load()), 1)
	drmActive := len(r.collectors) == 0 || r.hasDRM
	fdinfoNeeded := procsNeeded || !r.allDRMHaveDeviceUtil
	sweepNow := r.sweeper != nil && drmActive && fdinfoNeeded &&
		(r.tick == 1 || every <= 1 || r.tick%uint64(every) == 0)
	if sweepNow {
		wg.Go(func() {
			it, err := r.sweeper.Sweep(ctx, now)
			if err != nil {
				warn("fdinfo sweep: " + err.Error())
			}
			mu.Lock()
			items = it
			mu.Unlock()
		})
	}
	wg.Wait()

	// A device the registry has no static record for means a hot-plug.
	for id := range dynamics {
		if _, ok := r.statics[id]; !ok {
			r.needsRediscover = true
		}
	}

	// Attribute fdinfo records (single goroutine owns the tracker). The
	// tracker only advances on sweep ticks: rotating its generations on a
	// tick with no observations would wipe every client baseline, and the
	// next sweep would see all clients as first-sight (no deltas, no GPU%).
	fdprocs := map[string]map[uint32]models.GPUProcessUsage{}
	if sweepNow {
		for _, it := range items {
			be := r.drmByDriver[it.Rec.Driver]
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
			if fdprocs[id] == nil {
				fdprocs[id] = map[uint32]models.GPUProcessUsage{}
			}
			fdprocs[id][it.PID] = mergeUsage(fdprocs[id][it.PID], u)
		}
		r.tracker.EndCycle()
		r.lastFDinfo = fdprocs
	} else if r.hasDRM && fdinfoNeeded {
		// Between sweeps: reuse the last fdinfo attribution so the table
		// stays stable. Vendor process maps sampled above stay fresh.
		fdprocs = r.lastFDinfo
	}
	for id, pm := range fdprocs {
		if procs[id] == nil {
			procs[id] = map[uint32]models.GPUProcessUsage{}
		}
		for pid, u := range pm {
			procs[id][pid] = mergeUsage(procs[id][pid], u)
		}
	}

	// EACCES on another user's fd/ makes the attribution, and any utilisation
	// derived from it, a lower bound. Only DRM vendors use the fdinfo engine.
	// The per-device check below decides whether this device's displayed
	// utilisation actually depends on that attribution.
	allDRMHaveUtil := r.hasDRM
	out := make([]models.GPUSnapshot, 0, len(r.statics))
	for id, st := range r.statics {
		d := dynamics[id]
		d.ID, d.At = id, now
		deviceUtil := d.UtilizationPct
		FixDevice(&d, procs[id])
		_, drmVendor := r.owner[id].(DRMBackend)
		limited := false
		if drmVendor {
			if !deviceUtil.OK {
				allDRMHaveUtil = false
			}
			if deviceUtil.OK {
				// A device counter sees every client, including processes whose
				// /proc/<pid>/fd we cannot read. Flag the banner only when it
				// reports materially more than the readable per-process sum, so
				// an unrelated root daemon does not light it up forever.
				sum := sumProcGPU(procs[id])
				limited = deviceUtil.V >= 5 && sum+5 < deviceUtil.V
			} else {
				// No device counter: utilisation is derived from the process
				// sum, so unreadable PIDs make it a lower bound.
				limited = r.EACCESCount() > 0
			}
		}
		out = append(out, models.GPUSnapshot{Static: st, Dynamic: d, Procs: procs[id],
			AttributionLimited: limited})
	}
	r.allDRMHaveDeviceUtil = allDRMHaveUtil
	r.rank.sortSnapshots(out, r.sysRoot, now)
	return out
}

// sumProcGPU is the readable per-process utilisation of one device, capped at
// 100 % the same way FixDevice caps it.
func sumProcGPU(procs map[uint32]models.GPUProcessUsage) float64 {
	var sum float64
	for _, p := range procs {
		if p.Valid {
			sum += p.GPUPct.Or(0)
		}
	}
	if sum > 100 {
		sum = 100
	}
	return sum
}

// Close closes all collectors.
func (r *Registry) Close() {
	for _, c := range r.collectors {
		_ = c.Close()
	}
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
