package cpu

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/sk3y04/mcmon/internal/fsutil"
	"github.com/sk3y04/mcmon/internal/models"
)

// cacheSizes holds the per-level cache totals in bytes.
type cacheSizes struct {
	l1, l2, l3, l4 models.Opt[uint64]
}

// readCaches implements spec 1.1: per NUMA node, sum the sizes of distinct
// cache instances (dedupe key: level+type+shared_cpu_list), then average the
// totals across nodes so a cache shared by every node is not counted N times.
// Without node directories the same code runs over devices/system/cpu.
func readCaches(sysRoot string) cacheSizes {
	roots, _ := filepath.Glob(filepath.Join(sysRoot, "devices", "system", "node", "node*"))
	if len(roots) == 0 {
		roots = []string{filepath.Join(sysRoot, "devices", "system", "cpu")}
	}
	sums := make([][5]uint64, 0, len(roots))
	for _, root := range roots {
		var per [5]uint64
		seen := map[string]bool{}
		cpus, _ := filepath.Glob(filepath.Join(root, "cpu*"))
		for _, cpuDir := range cpus {
			idxs, _ := filepath.Glob(filepath.Join(cpuDir, "cache", "index*"))
			for _, idx := range idxs {
				level, okL := fsutil.ReadUint(filepath.Join(idx, "level"))
				if !okL || level < 1 || level > 4 {
					continue
				}
				typ := readString(filepath.Join(idx, "type"))
				share := readString(filepath.Join(idx, "shared_cpu_list"))
				key := strconv.FormatUint(level, 10) + "|" + typ.Or("") + "|" + share.Or("")
				if seen[key] {
					continue
				}
				seen[key] = true
				size, ok := readCacheSize(filepath.Join(idx, "size"))
				if !ok {
					continue
				}
				switch level {
				case 1:
					// L1 is reported as separate Data and Instruction caches.
					per[1] += size
				default:
					per[level] += size
				}
			}
		}
		sums = append(sums, per)
	}
	var out cacheSizes
	n := uint64(len(sums))
	if n == 0 {
		return out
	}
	var avg [5]uint64
	for _, s := range sums {
		for i := 1; i <= 4; i++ {
			avg[i] += s[i]
		}
	}
	for i := 1; i <= 4; i++ {
		avg[i] /= n
	}
	if avg[1] > 0 {
		out.l1 = models.Some(avg[1])
	}
	if avg[2] > 0 {
		out.l2 = models.Some(avg[2])
	}
	if avg[3] > 0 {
		out.l3 = models.Some(avg[3])
	}
	if avg[4] > 0 {
		out.l4 = models.Some(avg[4])
	}
	return out
}

// readCacheSize parses sysfs cache sizes such as "32K", "1024K", "2M".
func readCacheSize(path string) (uint64, bool) {
	s := readString(path)
	if !s.OK {
		return 0, false
	}
	mult := uint64(1)
	switch {
	case strings.HasSuffix(s.V, "K"):
		mult, s.V = 1024, strings.TrimSuffix(s.V, "K")
	case strings.HasSuffix(s.V, "M"):
		mult, s.V = 1024*1024, strings.TrimSuffix(s.V, "M")
	}
	v, err := strconv.ParseUint(strings.TrimSpace(s.V), 10, 64)
	if err != nil {
		return 0, false
	}
	return v * mult, true
}

// readSockets counts distinct physical_package_id values.
func readSockets(sysRoot string) int {
	cpus, _ := filepath.Glob(filepath.Join(sysRoot, "devices", "system", "cpu", "cpu[0-9]*", "topology", "physical_package_id"))
	seen := map[string]bool{}
	for _, p := range cpus {
		if s := readString(p); s.OK {
			seen[s.V] = true
		}
	}
	return len(seen)
}

type coreTempChannel struct {
	path   string
	coreID int
}

// tempCache caches the static hwmon paths and logical-CPU-to-core_id mapping
// discovered once at startup (and refreshed if the logical CPU count changes).
type tempCache struct {
	ready     bool
	logical   int
	pkgPath   string
	channels  []coreTempChannel
	coreForLC []int // index into channels for each logical CPU, or -1
}

func (tc *tempCache) discover(sysRoot string, logical int) {
	*tc = tempCache{ready: true, logical: logical}
	dirs, _ := filepath.Glob(filepath.Join(sysRoot, "class", "hwmon", "hwmon*"))
	for _, d := range dirs {
		name := readString(filepath.Join(d, "name"))
		if !name.OK {
			continue
		}
		switch name.V {
		case "k10temp", "coretemp", "zenpower":
		default:
			continue
		}
		tc.pkgPath = filepath.Join(d, "temp1_input")
		inputs, _ := filepath.Glob(filepath.Join(d, "temp*_input"))
		byCore := map[int]int{}
		for _, in := range inputs {
			label := readString(strings.TrimSuffix(in, "_input") + "_label")
			if !label.OK {
				continue
			}
			idx, ok := coreLabel(label.V)
			if !ok {
				continue
			}
			byCore[idx] = len(tc.channels)
			tc.channels = append(tc.channels, coreTempChannel{path: in, coreID: idx})
		}
		if len(tc.channels) > 0 && logical > 0 {
			tc.coreForLC = make([]int, logical)
			for i := range logical {
				tc.coreForLC[i] = -1
				dir := fmt.Sprintf("cpu%d", i)
				if v, ok := fsutil.ReadUint(filepath.Join(sysRoot, "devices", "system", "cpu", dir, "topology", "core_id")); ok {
					if chIdx, ok := byCore[int(v)]; ok {
						tc.coreForLC[i] = chIdx
					}
					continue
				}
				if chIdx, ok := byCore[i]; ok {
					tc.coreForLC[i] = chIdx
				}
			}
		}
		return
	}
}

func (tc *tempCache) read(sysRoot string, logical int) (pkg models.Opt[float64], perCore []models.Opt[float64]) {
	if !tc.ready || tc.logical != logical {
		tc.discover(sysRoot, logical)
	}
	if tc.pkgPath == "" {
		return models.None[float64](), nil
	}
	if v, ok := fsutil.ReadUint(tc.pkgPath); ok && v > 0 {
		pkg = models.Some(float64(v) / 1000)
	}
	if len(tc.channels) == 0 || len(tc.coreForLC) == 0 {
		return pkg, nil
	}
	readings := make([]models.Opt[float64], len(tc.channels))
	for i, ch := range tc.channels {
		if v, ok := fsutil.ReadUint(ch.path); ok && v > 0 {
			readings[i] = models.Some(float64(v) / 1000)
		}
	}
	out := make([]models.Opt[float64], len(tc.coreForLC))
	found := false
	for i, chIdx := range tc.coreForLC {
		if chIdx >= 0 && readings[chIdx].OK {
			out[i] = readings[chIdx]
			found = true
		}
	}
	if !found {
		return pkg, nil
	}
	return pkg, out
}

// readTemps finds the first hwmon of a CPU temperature driver and returns the
// package reading plus the per-core channels the driver exposes. Intel
// coretemp publishes "Core N" channels that map to logical CPUs through
// topology/core_id; k10temp/zenpower only report Tctl/Tdie and per-CCD values,
// which are not per-core, so those platforms get no per-core slice.
func readTemps(sysRoot string, logical int) (pkg models.Opt[float64], perCore []models.Opt[float64]) {
	var tc tempCache
	return tc.read(sysRoot, logical)
}

// coreLabel parses a coretemp channel label ("Core 12") into a core index.
func coreLabel(label string) (int, bool) {
	rest, ok := strings.CutPrefix(label, "Core ")
	if !ok {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimSpace(rest))
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}
