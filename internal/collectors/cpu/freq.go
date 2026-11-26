package cpu

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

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
		if v, ok := readUint(filepath.Join(p, "scaling_cur_freq")); ok && v > max {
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
		if v, ok := readUint(filepath.Join(p, "scaling_cur_freq")); ok && v > maxKHz {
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
	if v, ok := readUint(filepath.Join(cpu0, "base_frequency")); ok && v > 0 {
		f.base = models.Some(float64(v) / 1000)
	} else if v, ok := readUint(filepath.Join(cpu0, "bios_limit")); ok && v > 0 {
		f.base = models.Some(float64(v) / 1000)
	} else if v, ok := readUint(filepath.Join(base, "cpu0/acpi_cppc/nominal_freq")); ok && v > 0 {
		f.base = models.Some(float64(v))
	}
	return f
}

func readString(path string) models.Opt[string] {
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

// readFirstUint parses the first whitespace-separated field of a file.
func readFirstUint(path string) (uint64, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	f := strings.Fields(string(b))
	if len(f) == 0 {
		return 0, false
	}
	v, err := strconv.ParseUint(f[0], 10, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}
