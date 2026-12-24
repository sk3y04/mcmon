package cpu

import (
	"path/filepath"
	"strings"
	"time"

	"github.com/sk3y04/mcmon/internal/fsutil"
	"github.com/sk3y04/mcmon/internal/models"
)

// raplEntry is one powercap package counter.
type raplEntry struct {
	energy uint64
	max    uint64
	ok     bool
}

// raplState keeps the previous energy reading so power can be derived.
// energy_uj is unreadable for unprivileged users on many kernels; that must
// never abort the snapshot.
type raplState struct {
	at      time.Time
	entries map[string]raplEntry
	primed  bool
}

func readRapl(sysRoot string) map[string]raplEntry {
	out := map[string]raplEntry{}
	dirs, _ := filepath.Glob(filepath.Join(sysRoot, "class", "powercap", "*"))
	for _, d := range dirs {
		name := readString(filepath.Join(d, "name"))
		if !name.OK || len(name.V) < 7 || name.V[:7] != "package" {
			continue
		}
		e, ok := fsutil.ReadUint(filepath.Join(d, "energy_uj"))
		if !ok {
			continue
		}
		m, _ := fsutil.ReadUint(filepath.Join(d, "max_energy_range_uj"))
		out[d] = raplEntry{energy: e, max: m, ok: true}
	}
	return out
}

// hasPackagePowercap reports whether any powercap entry advertises itself as a
// package domain, i.e. whether a null power_w is due to permissions rather
// than to the absence of RAPL.
func hasPackagePowercap(sysRoot string) bool {
	dirs, _ := filepath.Glob(filepath.Join(sysRoot, "class", "powercap", "*", "name"))
	for _, d := range dirs {
		if n := readString(d); n.OK && strings.HasPrefix(n.V, "package") {
			return true
		}
	}
	return false
}

// power returns the package power draw in watts. It returns None on the first
// sample, on a zero/negative interval and whenever no counter is readable.
func (r *raplState) power(sysRoot string, now time.Time) models.Opt[float64] {
	cur := readRapl(sysRoot)
	prev, prevAt, primed := r.entries, r.at, r.primed
	r.entries, r.at, r.primed = cur, now, true
	if !primed || len(cur) == 0 || len(prev) == 0 {
		return models.None[float64]()
	}
	elapsed := now.Sub(prevAt).Seconds()
	if elapsed <= 0 {
		return models.None[float64]()
	}
	var delta uint64
	var found bool
	for k, c := range cur {
		p, ok := prev[k]
		if !ok || !p.ok {
			continue
		}
		switch {
		case c.energy >= p.energy:
			delta += c.energy - p.energy
		case p.max > 0 && c.energy <= p.max:
			delta += (p.max - p.energy) + c.energy
		default:
			continue // counter reset without a usable range: drop this entry
		}
		found = true
	}
	if !found {
		return models.None[float64]()
	}
	return models.Some(float64(delta) / (elapsed * 1e6))
}
