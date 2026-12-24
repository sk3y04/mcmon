package sysfsutil

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/sk3y04/mcmon/internal/models"
)

// ReadString returns the trimmed contents of path.
func ReadString(path string) models.Opt[string] {
	b, err := os.ReadFile(path)
	if err != nil {
		return models.None[string]()
	}
	s := strings.TrimSpace(string(b))
	if s == "" {
		return models.None[string]()
	}
	return models.Some(s)
}

// ReadInt returns a signed integer (link widths and enable flags are signed).
func ReadInt(path string) (int64, bool) {
	s := ReadString(path)
	if !s.OK {
		return 0, false
	}
	v, err := strconv.ParseInt(s.V, 10, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

// ReadUint returns an unsigned integer.
func ReadUint(path string) (uint64, bool) {
	s := ReadString(path)
	if !s.OK {
		return 0, false
	}
	v, err := strconv.ParseUint(s.V, 10, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

// ReadFloatScaled reads a number and multiplies it by scale.
func ReadFloatScaled(path string, scale float64) models.Opt[float64] {
	s := ReadString(path)
	if !s.OK {
		return models.None[float64]()
	}
	v, err := strconv.ParseFloat(s.V, 64)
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

// HwmonTemp picks a temperature from hwmon: prefer the `edge` label, then
// `junction`, then an unlabelled temp1_input. `mem` is never used as the
// headline value.
func HwmonTemp(hwmon string) models.Opt[float64] {
	sensors, _ := filepath.Glob(filepath.Join(hwmon, "temp*_input"))
	type cand struct {
		label string
		val   models.Opt[float64]
	}
	var cands []cand
	for _, s := range sensors {
		base := strings.TrimSuffix(s, "_input")
		label := ReadString(base + "_label")
		cands = append(cands, cand{label: label.Or(""), val: ReadFloatScaled(s, 1.0/1000)})
	}
	for _, want := range []string{"edge", "junction"} {
		for _, c := range cands {
			if c.label == want && c.val.OK {
				return c.val
			}
		}
	}
	for _, c := range cands {
		if c.label == "" && c.val.OK {
			return c.val
		}
	}
	for _, c := range cands {
		if c.label != "mem" && c.val.OK {
			return c.val
		}
	}
	return models.None[float64]()
}
