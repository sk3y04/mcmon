package cpu

import (
	"path/filepath"

	"github.com/sk3y04/mcmon/internal/fsutil"
	"github.com/sk3y04/mcmon/internal/models"
)

// discoverScalingCurPaths globs every cpufreq policy's scaling_cur_freq path
// once so the 1 Hz loop reads those files directly without re-globbing sysfs.
func discoverScalingCurPaths(sysRoot string) []string {
	policies, _ := filepath.Glob(filepath.Join(sysRoot, "devices", "system", "cpu", "cpufreq", "policy*"))
	if len(policies) == 0 {
		return nil
	}
	paths := make([]string, len(policies))
	for i, p := range policies {
		paths[i] = filepath.Join(p, "scaling_cur_freq")
	}
	return paths
}

// maxScalingCurFreqPaths returns the highest scaling_cur_freq across paths, in
// kHz.
func maxScalingCurFreqPaths(paths []string) (uint64, bool) {
	var peak uint64
	for _, p := range paths {
		if v, ok := fsutil.ReadUint(p); ok && v > peak {
			peak = v
		}
	}
	return peak, peak > 0
}

// readFreqStatic reads the hardware-immutable cpufreq fields (driver and base
// frequency) once at startup.
func readFreqStatic(sysRoot string) (base models.Opt[float64], driver models.Opt[string]) {
	cpuBase := filepath.Join(sysRoot, "devices", "system", "cpu")
	cpu0 := filepath.Join(cpuBase, "cpu0", "cpufreq")
	driver = readString(filepath.Join(cpu0, "scaling_driver"))
	// Base frequency: base_frequency (kHz), else bios_limit (kHz), else
	// acpi_cppc/nominal_freq (MHz).
	if v, ok := fsutil.ReadUint(filepath.Join(cpu0, "base_frequency")); ok && v > 0 {
		base = models.Some(float64(v) / 1000)
	} else if v, ok := fsutil.ReadUint(filepath.Join(cpu0, "bios_limit")); ok && v > 0 {
		base = models.Some(float64(v) / 1000)
	} else if v, ok := fsutil.ReadUint(filepath.Join(cpuBase, "cpu0", "acpi_cppc", "nominal_freq")); ok && v > 0 {
		base = models.Some(float64(v))
	}
	return base, driver
}

// readFreqPolicy reads the mutable cpufreq policy fields (governor and EPP).
func readFreqPolicy(sysRoot string) (governor, epp models.Opt[string]) {
	cpu0 := filepath.Join(sysRoot, "devices", "system", "cpu", "cpu0", "cpufreq")
	return readString(filepath.Join(cpu0, "scaling_governor")),
		readString(filepath.Join(cpu0, "energy_performance_preference"))
}

// freqFromCPUInfo resolves the frequency fallback from /proc/cpuinfo when
// cpufreq is unavailable.
func freqFromCPUInfo(ci cpuInfo) (mhz models.Opt[float64], source string) {
	switch {
	case ci.hasMHz:
		return models.Some(ci.maxMHz), "cpuinfo"
	case ci.hasBogo:
		return models.Some(ci.bogoMIPS), "bogomips"
	default:
		return models.None[float64](), ""
	}
}

// readString reads an optional sysfs string (governor, driver, EPP).
func readString(path string) models.Opt[string] {
	if s, ok := fsutil.ReadTrimmed(path); ok {
		return models.Some(s)
	}
	return models.None[string]()
}

func readFirstUint(path string) (uint64, bool) { return fsutil.ReadFirstUint(path) }
