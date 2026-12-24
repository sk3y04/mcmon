package drmfd

import "time"

// Key identifies one DRM client as seen by one PID. drm-client-id is only
// guaranteed unique per device, so the PCI address is part of the key.
// PID reuse is handled by the client id itself: a new process opening the
// device gets a fresh drm-client-id, hence a fresh key and a fresh baseline.
type Key struct {
	PDev   string
	Client uint64
	PID    uint32
}

type entry struct {
	at     time.Time
	ns     map[string]uint64
	cycles map[string]uint64
	total  map[string]uint64
	pct    map[string]float64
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

	dt := now.Sub(prev.at).Nanoseconds()
	if len(r.EngineNS) > 0 {
		for name, cur := range r.EngineNS {
			p := prev.ns[name] // absent in prev == 0 (amdgpu omits idle engines)
			if cur < p {
				// Counter regression (driver/GPU reset or a wrap). Report the
				// previous percentage for this one interval, then rebase to the
				// current counters (fresh below). Holding the pre-reset
				// baseline would pin the stale value until the counter climbed
				// back past it, which on a 64-bit ns counter is effectively
				// forever.
				pct[name] = prev.pct[name]
				continue
			}
			if dt <= 0 {
				pct[name] = 0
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
			// As above: carry one interval, then rebase. This is the reset
			// case: the 64-bit GPU timestamp can drop back to zero after a
			// wedge/reset while the GPU is already busy again, so keeping the
			// old baseline would show a stale percentage for a long time.
			pct[cls] = prev.pct[cls]
			continue
		}
		dT := tot - pt
		if dT == 0 {
			// The GPU timestamp did not advance (idle/runtime-suspended GPU).
			// The cycle formula defines busy% as 0 for ΔT == 0; carrying the
			// previous percentage here would freeze a stale value for as long
			// as the timestamp stays put.
			pct[cls] = 0
			continue
		}
		capN := uint64(1)
		if c := r.EngineCap[cls]; c > 1 {
			capN = c
		}
		pct[cls] = clamp(float64(cur-pc) * 100 / (float64(dT) * float64(capN)))
	}
	// fresh always holds THIS sample's counters, so every branch above that
	// cannot form a ratio has already rebased the next interval.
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
