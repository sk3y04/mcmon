// Package memory implements the memory/swap collector of spec 1.2:
// /proc/meminfo plus the client-side composition formulas, zram, zswap and
// ZFS ARC.
package memory

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/sk3y04/mcmon/internal/fsutil"
	"github.com/sk3y04/mcmon/internal/models"
)

// Options configures the collector.
type Options struct {
	ProcRoot string
	SysRoot  string
}

// Collector samples memory once per call.
type Collector struct {
	procRoot, sysRoot string
	warnings          []string
}

// New builds a memory collector.
func New(o Options) *Collector {
	proc, sys := o.ProcRoot, o.SysRoot
	if proc == "" {
		proc = "/proc"
	}
	if sys == "" {
		sys = "/sys"
	}
	return &Collector{procRoot: proc, sysRoot: sys}
}

// Name implements collectors.Collector.
func (*Collector) Name() string { return "memory" }

// TakeWarnings implements collectors.Warner.
func (c *Collector) TakeWarnings() []string {
	w := c.warnings
	c.warnings = nil
	return w
}

func (c *Collector) warn(format string, args ...any) {
	c.warnings = append(c.warnings, fmt.Sprintf(format, args...))
}

func minU(a, b uint64) uint64 {
	if a < b {
		return a
	}
	return b
}

// Collect implements collectors.Collector.
func (c *Collector) Collect(_ context.Context, now time.Time) (models.MemorySnapshot, error) {
	s := models.MemorySnapshot{At: now}
	b, err := os.ReadFile(filepath.Join(c.procRoot, "meminfo"))
	if err != nil {
		c.warn("memory: meminfo: %v", err)
		return s, nil
	}
	kv := parseMeminfo(b)

	total := kv["MemTotal"]
	free := kv["MemFree"]
	avail, hasAvail := kv["MemAvailable"]
	if !hasAvail {
		c.warn("memory: MemAvailable missing; using MemFree")
		avail = free
	}
	if avail > total {
		avail = free
	}
	if arc, ok := readARC(c.procRoot); ok {
		s.ARCUsed = models.Some(arc.used)
		// ARC memory is reclaimable: it is added to both free and available
		// before the composition formulas run.
		free += arc.used
		avail += arc.used
	}

	used := fsutil.SatSub(total, avail)
	modified := minU(kv["Dirty"], fsutil.SatSub(total, used))
	standby := fsutil.SatSub(fsutil.SatSub(fsutil.SatSub(total, free), used), modified)

	s.Total = total
	s.Available = avail
	s.Free = free
	s.Used = used
	s.Modified = modified
	s.Standby = standby
	s.Buffers = kv["Buffers"]
	s.Cached = kv["Cached"]
	s.Dirty = kv["Dirty"]
	s.SwapTotal = kv["SwapTotal"]
	s.SwapUsed = fsutil.SatSub(kv["SwapTotal"], kv["SwapFree"])
	s.Zswap = kv["Zswap"]
	s.Zswapped = kv["Zswapped"]
	s.HugePagesTotal = kv["HugePages_Total"]
	s.HugePagesFree = kv["HugePages_Free"]

	z := readZram(c.sysRoot)
	s.ZramOrig, s.ZramCompr = z.orig, z.compr
	return s, nil
}

// aliases maps the alternative key spellings accepted for zswap counters.
var aliases = map[string][]string{
	"Zswap":    {"Zswap", "ZSwap"},
	"Zswapped": {"Zswapped", "ZSwapTotal"},
}

// parseMeminfo converts /proc/meminfo into bytes. Values ending in kB are
// multiplied by 1024; HugePages_* are plain page counts.
func parseMeminfo(b []byte) map[string]uint64 {
	out := make(map[string]uint64, 64)
	for line := range strings.SplitSeq(string(b), "\n") {
		c := strings.IndexByte(line, ':')
		if c <= 0 {
			continue
		}
		key := line[:c]
		f := strings.Fields(line[c+1:])
		if len(f) == 0 {
			continue
		}
		v, err := strconv.ParseUint(f[0], 10, 64)
		if err != nil {
			continue
		}
		if len(f) > 1 && f[1] == "kB" && !strings.HasPrefix(key, "HugePages") {
			v *= 1024
		}
		out[key] = v
	}
	for canon, names := range aliases {
		if _, ok := out[canon]; ok {
			continue
		}
		for _, n := range names {
			if v, ok := out[n]; ok {
				out[canon] = v
				break
			}
		}
	}
	return out
}

type zramStats struct{ orig, compr uint64 }

// readZram sums mm_stat fields 0 (orig), 1 (compr) and 2 (mem_used) over all
// zram devices. Only orig/compr are exposed in MemorySnapshot.
func readZram(sysRoot string) zramStats {
	var out zramStats
	dirs, _ := filepath.Glob(filepath.Join(sysRoot, "block", "zram*"))
	sort.Strings(dirs)
	for _, d := range dirs {
		b, err := os.ReadFile(filepath.Join(d, "mm_stat"))
		if err != nil {
			continue
		}
		f := strings.Fields(string(b))
		if len(f) < 3 {
			continue
		}
		o, err1 := strconv.ParseUint(f[0], 10, 64)
		cm, err2 := strconv.ParseUint(f[1], 10, 64)
		if err1 != nil || err2 != nil {
			continue
		}
		out.orig += o
		out.compr += cm
	}
	return out
}

type arcInfo struct{ used uint64 }

// readARC reads /proc/spl/kstat/zfs/arcstats (name type value per line) and
// returns size - c_min.
func readARC(procRoot string) (arcInfo, bool) {
	b, err := os.ReadFile(filepath.Join(procRoot, "spl", "kstat", "zfs", "arcstats"))
	if err != nil {
		return arcInfo{}, false
	}
	var size, cmin uint64
	var hasSize, hasMin bool
	for line := range strings.SplitSeq(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) != 3 {
			continue
		}
		v, err := strconv.ParseUint(f[2], 10, 64)
		if err != nil {
			continue
		}
		switch f[0] {
		case "size":
			size, hasSize = v, true
		case "c_min":
			cmin, hasMin = v, true
		}
	}
	if !hasSize || !hasMin {
		return arcInfo{}, false
	}
	return arcInfo{used: fsutil.SatSub(size, cmin)}, true
}
