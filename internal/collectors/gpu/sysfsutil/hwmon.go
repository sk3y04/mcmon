package sysfsutil

import (
	"bytes"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/sk3y04/mcmon/internal/fsutil"
	"github.com/sk3y04/mcmon/internal/models"
)

// ReadString returns the trimmed contents of path.
func ReadString(path string) models.Opt[string] {
	if s, ok := fsutil.ReadTrimmed(path); ok {
		return models.Some(s)
	}
	return models.None[string]()
}

// ReadInt returns a signed integer (link widths and enable flags are signed).
func ReadInt(path string) (int64, bool) { return fsutil.ReadInt(path) }

// ReadUint returns an unsigned integer.
func ReadUint(path string) (uint64, bool) { return fsutil.ReadUint(path) }

// ReadFloatScaled reads a number and multiplies it by scale.
func ReadFloatScaled(path string, scale float64) models.Opt[float64] {
	var stack [64]byte
	b, err := fsutil.ReadInto(path, stack[:])
	if err != nil {
		return models.None[float64]()
	}
	b = bytes.TrimSpace(b)
	if len(b) == 0 {
		return models.None[float64]()
	}
	if u, ok := fsutil.ParseUintBytes(b); ok {
		return models.Some(float64(u) * scale)
	}
	v, err := strconv.ParseFloat(string(b), 64)
	if err != nil {
		return models.None[float64]()
	}
	return models.Some(v * scale)
}

// FindHwmon returns the first hwmon* directory under deviceDir whose name file
// equals wantName. Directories are always looked up by name, never by number.
func FindHwmon(deviceDir, wantName string) (string, bool) {
	dirs, _ := filepath.Glob(filepath.Join(deviceDir, "hwmon", "hwmon*"))
	for _, d := range dirs {
		if n := ReadString(filepath.Join(d, "name")); n.OK && n.V == wantName {
			return d, true
		}
	}
	return "", false
}

// FindHwmonTemp resolves the headline temperature sensor file under hwmon once:
// prefer the `edge` label, then `junction`, then an unlabelled temp*_input,
// then any sensor not labelled `mem`. Returns "" when none is readable.
func FindHwmonTemp(hwmon string) string {
	sensors, _ := filepath.Glob(filepath.Join(hwmon, "temp*_input"))
	type cand struct {
		path  string
		label string
		ok    bool
	}
	cands := make([]cand, 0, len(sensors))
	for _, s := range sensors {
		base := strings.TrimSuffix(s, "_input")
		label := ReadString(base + "_label")
		val := ReadFloatScaled(s, 1.0/1000)
		cands = append(cands, cand{path: s, label: label.Or(""), ok: val.OK})
	}
	for _, want := range []string{"edge", "junction"} {
		for _, c := range cands {
			if c.label == want && c.ok {
				return c.path
			}
		}
	}
	for _, c := range cands {
		if c.label == "" && c.ok {
			return c.path
		}
	}
	for _, c := range cands {
		if c.label != "mem" && c.ok {
			return c.path
		}
	}
	return ""
}

// HwmonTemp picks a temperature from hwmon: prefer the `edge` label, then
// `junction`, then an unlabelled temp1_input. `mem` is never used as the
// headline value.
func HwmonTemp(hwmon string) models.Opt[float64] {
	p := FindHwmonTemp(hwmon)
	if p == "" {
		return models.None[float64]()
	}
	return ReadFloatScaled(p, 1.0/1000)
}
