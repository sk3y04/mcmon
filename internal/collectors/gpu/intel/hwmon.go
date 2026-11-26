package intel

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/example/mcmon/internal/collectors/gpu/sysfsutil"
	"github.com/example/mcmon/internal/models"
)

// energyState tracks the monotonic 64-bit energy counter of one device.
type energyState struct {
	at  time.Time
	val uint64
	ok  bool
}

// watts derives power from the hwmon energy counter. xe prefers the CARD
// counter (energy1_input) and falls back to PACKAGE (energy2_input). A zero or
// negative interval, a missing counter or a counter regression yields null and
// rebases the baseline.
func (e *energyState) watts(hwmon, driver string, now time.Time) models.Opt[float64] {
	path := filepath.Join(hwmon, "energy1_input")
	if _, err := os.Stat(path); err != nil {
		if driver != "xe" {
			return models.None[float64]()
		}
		path = filepath.Join(hwmon, "energy2_input")
	}
	cur, ok := readUint(path)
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

// powerLimit implements the fallback order of spec 1.8: power1_max,
// power2_max, power1_cap, power2_cap, power1_crit, power1_rated_max. A value of
// zero means "limit disabled" and is skipped.
func powerLimit(hwmon string) models.Opt[float64] {
	for _, name := range []string{"power1_max", "power2_max", "power1_cap", "power2_cap",
		"power1_crit", "power1_rated_max"} {
		if v, ok := readUint(filepath.Join(hwmon, name)); ok && v > 0 {
			return models.Some(float64(v) / 1e6)
		}
	}
	return models.None[float64]()
}

// hwmonTemp returns the headline temperature: xe reports the package on temp2,
// i915 the single sensor on temp1, with the labelled fallback in between.
func hwmonTemp(hwmon, driver string) models.Opt[float64] {
	primary := "temp1_input"
	if driver == "xe" {
		primary = "temp2_input"
	}
	if v := sysfsutil.ReadFloatScaled(filepath.Join(hwmon, primary), 1.0/1000); v.OK && v.V > 0 {
		return v
	}
	return sysfsutil.HwmonTemp(hwmon)
}

// fanRPM returns the fan speed in RPM; Intel hwmon exposes no fan percentage.
func fanRPM(hwmon string) models.Opt[float64] {
	if v, ok := readUint(filepath.Join(hwmon, "fan1_input")); ok {
		return models.Some(float64(v))
	}
	return models.None[float64]()
}

func readUint(path string) (uint64, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	v, err := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64)
	if err != nil {
		return 0, false
	}
	return v, true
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
