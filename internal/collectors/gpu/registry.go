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

// Discover probes every collector. ErrVendorAbsent is not a warning, but a
// collector may explain an absence that the user can act on (for example an
// NVIDIA driver present while the binary was built without NVML support).
func (r *Registry) Discover(ctx context.Context) {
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
