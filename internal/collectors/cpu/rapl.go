package cpu

import (
	"path/filepath"
	"strings"
	"time"

	"github.com/sk3y04/mcmon/internal/fsutil"
	"github.com/sk3y04/mcmon/internal/models"
)

// raplDomain caches the static path and wrap ceiling of one powercap package
// domain discovered at startup.
type raplDomain struct {
	energyPath string
	max        uint64
}

// raplState keeps the previous energy reading so power can be derived.
// energy_uj is unreadable for unprivileged users on many kernels; that must
// never abort the snapshot.
type raplState struct {
	discovered bool
	hasPackage bool
	unreadable bool
	domains    []raplDomain
	at         time.Time
	prev       []uint64
	prevOK     []bool
	primed     bool
}

func (r *raplState) discover(sysRoot string) {
	r.discovered = true
	dirs, _ := filepath.Glob(filepath.Join(sysRoot, "class", "powercap", "*"))
	for _, d := range dirs {
		name := readString(filepath.Join(d, "name"))
		if !name.OK || !strings.HasPrefix(name.V, "package") {
			continue
		}
		r.hasPackage = true
		energyPath := filepath.Join(d, "energy_uj")
		if _, ok := fsutil.ReadUint(energyPath); !ok {
			continue
		}
		m, _ := fsutil.ReadUint(filepath.Join(d, "max_energy_range_uj"))
		r.domains = append(r.domains, raplDomain{energyPath: energyPath, max: m})
	}
	if r.hasPackage && len(r.domains) == 0 {
		r.unreadable = true
	}
	r.prev = make([]uint64, len(r.domains))
	r.prevOK = make([]bool, len(r.domains))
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
	if !r.discovered {
		r.discover(sysRoot)
	}
	if r.unreadable || len(r.domains) == 0 {
		return models.None[float64]()
	}

	elapsed := 0.0
	if r.primed {
		elapsed = now.Sub(r.at).Seconds()
	}
	var delta uint64
	var found bool
	var anyOK bool
	for i, d := range r.domains {
		cur, ok := fsutil.ReadUint(d.energyPath)
		prevVal, prevOK := r.prev[i], r.prevOK[i]
		r.prev[i], r.prevOK[i] = cur, ok
		if !ok {
			continue
		}
		anyOK = true
		if !r.primed || !prevOK || elapsed <= 0 {
			continue
		}
		switch {
		case cur >= prevVal:
			delta += cur - prevVal
		case d.max > 0 && cur <= d.max:
			delta += (d.max - prevVal) + cur
		default:
			continue // counter reset without a usable range: drop this entry
		}
		found = true
	}
	r.at = now
	r.primed = anyOK
	if !found {
		return models.None[float64]()
	}
	return models.Some(float64(delta) / (elapsed * 1e6))
}
