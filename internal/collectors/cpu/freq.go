package cpu

import (
	"github.com/example/mcmon/internal/fsutil"
	"path/filepath"

	"github.com/example/mcmon/internal/models"
)

// freqInfo groups the cpufreq-derived fields of CPUSnapshot.
type freqInfo struct {
	mhz      models.Opt[float64]
	source   string // "cpufreq" | "cpuinfo" | "bogomips"
	base     models.Opt[float64]
	governor models.Opt[string]
	driver   models.Opt[string]
	epp      models.Opt[string]
}

// maxScalingCurFreq returns the highest scaling_cur_freq over all policies, in
// kHz. Reading /proc/cpuinfo (tens of KiB on a many-core host) is only needed
// when this returns false.
func maxScalingCurFreq(sysRoot string) (uint64, bool) {
	policies, _ := filepath.Glob(filepath.Join(sysRoot, "devices/system/cpu/cpufreq", "policy*"))
	var max uint64
	for _, p := range policies {
		if v, ok := fsutil.ReadUint(filepath.Join(p, "scaling_cur_freq")); ok && v > max {
			max = v
		}
	}
	return max, max > 0
}

// readFreq resolves the current frequency by the order in spec 1.1: the max of
// every cpufreq policy, then /proc/cpuinfo "cpu MHz", then BogoMIPS.
func readFreq(sysRoot string, ci cpuInfo) freqInfo {
	var f freqInfo
	base := filepath.Join(sysRoot, "devices/system/cpu")

	policies, _ := filepath.Glob(filepath.Join(base, "cpufreq", "policy*"))
	var maxKHz uint64
	for _, p := range policies {
		if v, ok := fsutil.ReadUint(filepath.Join(p, "scaling_cur_freq")); ok && v > maxKHz {
			maxKHz = v
		}
	}
	switch {
	case maxKHz > 0:
		f.mhz, f.source = models.Some(float64(maxKHz)/1000), "cpufreq"
	case ci.hasMHz:
		f.mhz, f.source = models.Some(ci.maxMHz), "cpuinfo"
	case ci.hasBogo:
		f.mhz, f.source = models.Some(ci.bogoMIPS), "bogomips"
	}

	cpu0 := filepath.Join(base, "cpu0/cpufreq")
	f.driver = readString(filepath.Join(cpu0, "scaling_driver"))
	f.governor = readString(filepath.Join(cpu0, "scaling_governor"))
	f.epp = readString(filepath.Join(cpu0, "energy_performance_preference"))

	// Base frequency: base_frequency (kHz), else bios_limit (kHz), else
	// acpi_cppc/nominal_freq (MHz).
	if v, ok := fsutil.ReadUint(filepath.Join(cpu0, "base_frequency")); ok && v > 0 {
		f.base = models.Some(float64(v) / 1000)
	} else if v, ok := fsutil.ReadUint(filepath.Join(cpu0, "bios_limit")); ok && v > 0 {
		f.base = models.Some(float64(v) / 1000)
	} else if v, ok := fsutil.ReadUint(filepath.Join(base, "cpu0/acpi_cppc/nominal_freq")); ok && v > 0 {
		f.base = models.Some(float64(v))
	}
	return f
}

// readString reads an optional sysfs string (governor, driver, EPP).
func readString(path string) models.Opt[string] {
	if s, ok := fsutil.ReadTrimmed(path); ok {
		return models.Some(s)
	}
	return models.None[string]()
}

// readFirstUint parses the first whitespace-separated field of a file.
// readFirstUint parses the first field of a multi-value file.
func readFirstUint(path string) (uint64, bool) { return fsutil.ReadFirstUint(path) }
