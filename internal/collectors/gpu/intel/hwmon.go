package intel

import (
	"os"
	"path/filepath"
	"time"

	"github.com/sk3y04/mcmon/internal/collectors/gpu/sysfsutil"
	"github.com/sk3y04/mcmon/internal/fsutil"
	"github.com/sk3y04/mcmon/internal/models"
)

// energyState tracks the monotonic 64-bit energy counter of one device.
type energyState struct {
	path      string
	pathReady bool
	at        time.Time
	val       uint64
	ok        bool
}

func resolveEnergyPath(hwmon, driver string) string {
	p1 := filepath.Join(hwmon, "energy1_input")
	if _, ok := fsutil.ReadUint(p1); ok {
		return p1
	}
	if driver == "xe" {
		p2 := filepath.Join(hwmon, "energy2_input")
		if _, ok := fsutil.ReadUint(p2); ok {
			return p2
		}
	}
	return ""
}

// watts derives power from the hwmon energy counter. xe prefers the CARD
// counter (energy1_input) and falls back to PACKAGE (energy2_input). A zero or
// negative interval, a missing counter or a counter regression yields null and
// rebases the baseline.
func (e *energyState) watts(hwmon, driver string, now time.Time) models.Opt[float64] {
	if !e.pathReady {
		e.path = resolveEnergyPath(hwmon, driver)
		e.pathReady = true
	}
	if e.path == "" {
		return models.None[float64]()
	}
	cur, ok := fsutil.ReadUint(e.path)
	if !ok {
		return models.None[float64]()
	}
	prev, prevAt, primed := e.val, e.at, e.ok
	e.val, e.at, e.ok = cur, now, true
	if !primed {
		return models.None[float64]()
	}
	elapsed := now.Sub(prevAt).Seconds()
	if elapsed <= 0 || cur < prev {
		return models.None[float64]()
	}
	return models.Some(float64(cur-prev) / (elapsed * 1e6))
}

var powerLimitFiles = []string{
	"power1_max", "power2_max", "power1_cap", "power2_cap",
	"power1_crit", "power1_rated_max",
}

// findPowerLimitPath resolves the first active power-limit file in spec 1.8
// priority order once so 1 Hz sampling avoids probing missing files.
func findPowerLimitPath(hwmon string) string {
	for _, name := range powerLimitFiles {
		p := filepath.Join(hwmon, name)
		if v, ok := fsutil.ReadUint(p); ok && v > 0 {
			return p
		}
	}
	return ""
}

// powerLimit implements the fallback order of spec 1.8: power1_max,
// power2_max, power1_cap, power2_cap, power1_crit, power1_rated_max. A value of
// zero means "limit disabled" and is skipped.
func powerLimit(hwmon string) models.Opt[float64] {
	p := findPowerLimitPath(hwmon)
	if p == "" {
		return models.None[float64]()
	}
	if v, ok := fsutil.ReadUint(p); ok && v > 0 {
		return models.Some(float64(v) / 1e6)
	}
	return models.None[float64]()
}

// findHwmonTempPath resolves the headline temperature file once: xe reports
// the package on temp2, i915 the single sensor on temp1, with the labelled
// fallback in between.
func findHwmonTempPath(hwmon, driver string) string {
	primary := "temp1_input"
	if driver == "xe" {
		primary = "temp2_input"
	}
	p := filepath.Join(hwmon, primary)
	if v := sysfsutil.ReadFloatScaled(p, 1.0/1000); v.OK && v.V > 0 {
		return p
	}
	return sysfsutil.FindHwmonTemp(hwmon)
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func readDirNames(dir string) ([]string, error) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(ents))
	for _, e := range ents {
		out = append(out, e.Name())
	}
	return out, nil
}
