// Package memory implements the memory/swap collector of spec 1.2:
// /proc/meminfo plus the client-side composition formulas, zram, zswap and
// ZFS ARC.
package memory

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"time"

	"github.com/sk3y04/mcmon/internal/fsutil"
	"github.com/sk3y04/mcmon/internal/models"
)

// probeInterval bounds how often optional subsystem discovery (zram block
// devices, ZFS arcstats presence) is re-checked when absent.
const probeInterval = 30 * time.Second

// Options configures the collector.
type Options struct {
	ProcRoot string
	SysRoot  string
}

// Collector samples memory once per call.
type Collector struct {
	procRoot, sysRoot string
	buf               []byte
	zramPaths         []string
	zramAt            time.Time
	arcAbsent         bool
	arcCheckedAt      time.Time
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
	return &Collector{procRoot: proc, sysRoot: sys, buf: make([]byte, 4096)}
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
	b, err := fsutil.ReadInto(filepath.Join(c.procRoot, "meminfo"), c.buf)
	if err != nil {
		c.warn("memory: meminfo: %v", err)
		return s, nil
	}
	if cap(b) > cap(c.buf) {
		c.buf = b[:cap(b)]
	}
	mi := parseMeminfo(b)

	total := mi.total
	free := mi.free
	avail := mi.available
	if !mi.hasAvailable {
		c.warn("memory: MemAvailable missing; using MemFree")
		avail = free
	}
	if avail > total {
		avail = free
	}
	if arc, ok := c.readARC(now); ok {
		s.ARCUsed = models.Some(arc.used)
		// ARC memory is reclaimable: it is added to both free and available
		// before the composition formulas run.
		free += arc.used
		avail += arc.used
	}

	used := fsutil.SatSub(total, avail)
	modified := minU(mi.dirty, fsutil.SatSub(total, used))
	standby := fsutil.SatSub(fsutil.SatSub(fsutil.SatSub(total, free), used), modified)

	s.Total = total
	s.Available = avail
	s.Free = free
	s.Used = used
	s.Modified = modified
	s.Standby = standby
	s.Buffers = mi.buffers
	s.Cached = mi.cached
	s.Dirty = mi.dirty
	s.SwapTotal = mi.swapTotal
	s.SwapUsed = fsutil.SatSub(mi.swapTotal, mi.swapFree)
	s.Zswap = mi.zswap
	s.Zswapped = mi.zswapped
	s.HugePagesTotal = mi.hugePagesTotal
	s.HugePagesFree = mi.hugePagesFree

	z := c.readZram(now)
	s.ZramOrig, s.ZramCompr = z.orig, z.compr
	return s, nil
}

type memInfo struct {
	total, free, available        uint64
	hasAvailable                  bool
	buffers, cached, dirty        uint64
	swapTotal, swapFree           uint64
	zswap, zswapped               uint64
	hasZswapCanon, hasZswappedCan bool
	hugePagesTotal, hugePagesFree uint64
}

// parseMeminfo extracts the tracked /proc/meminfo fields directly from bytes
// without allocating a map or per-line strings. Values ending in kB are
// multiplied by 1024; HugePages_* are plain page counts.
func parseMeminfo(b []byte) memInfo {
	var out memInfo
	for len(b) > 0 {
		var line []byte
		if i := bytes.IndexByte(b, '\n'); i >= 0 {
			line, b = b[:i], b[i+1:]
		} else {
			line, b = b, nil
		}
		colon := bytes.IndexByte(line, ':')
		if colon <= 0 {
			continue
		}
		key := line[:colon]
		rest := line[colon+1:]
		numTok, rest := nextToken(rest)
		v, ok := fsutil.ParseUintBytes(numTok)
		if !ok {
			continue
		}
		unitTok, _ := nextToken(rest)
		isKB := len(unitTok) == 2 && unitTok[0] == 'k' && unitTok[1] == 'B'
		switch string(key) {
		case "MemTotal":
			if isKB {
				v *= 1024
			}
			out.total = v
		case "MemFree":
			if isKB {
				v *= 1024
			}
			out.free = v
		case "MemAvailable":
			if isKB {
				v *= 1024
			}
			out.available, out.hasAvailable = v, true
		case "Buffers":
			if isKB {
				v *= 1024
			}
			out.buffers = v
		case "Cached":
			if isKB {
				v *= 1024
			}
			out.cached = v
		case "Dirty":
			if isKB {
				v *= 1024
			}
			out.dirty = v
		case "SwapTotal":
			if isKB {
				v *= 1024
			}
			out.swapTotal = v
		case "SwapFree":
			if isKB {
				v *= 1024
			}
			out.swapFree = v
		case "Zswap":
			if isKB {
				v *= 1024
			}
			out.zswap, out.hasZswapCanon = v, true
		case "ZSwap":
			if !out.hasZswapCanon {
				if isKB {
					v *= 1024
				}
				out.zswap = v
			}
		case "Zswapped":
			if isKB {
				v *= 1024
			}
			out.zswapped, out.hasZswappedCan = v, true
		case "ZSwapTotal":
			if !out.hasZswappedCan {
				if isKB {
					v *= 1024
				}
				out.zswapped = v
			}
		case "HugePages_Total":
			out.hugePagesTotal = v
		case "HugePages_Free":
			out.hugePagesFree = v
		}
	}
	return out
}

func nextToken(b []byte) (tok, rest []byte) {
	i := 0
	for i < len(b) && (b[i] == ' ' || b[i] == '\t' || b[i] == '\r') {
		i++
	}
	start := i
	for i < len(b) && b[i] != ' ' && b[i] != '\t' && b[i] != '\r' {
		i++
	}
	return b[start:i], b[i:]
}

type zramStats struct{ orig, compr uint64 }

// readZram sums mm_stat fields 0 (orig) and 1 (compr) over cached zram device
// paths, refreshing the device list every probeInterval.
func (c *Collector) readZram(now time.Time) zramStats {
	if c.zramAt.IsZero() || now.Sub(c.zramAt) >= probeInterval {
		dirs, _ := filepath.Glob(filepath.Join(c.sysRoot, "block", "zram*"))
		sort.Strings(dirs)
		c.zramPaths = c.zramPaths[:0]
		for _, d := range dirs {
			c.zramPaths = append(c.zramPaths, filepath.Join(d, "mm_stat"))
		}
		c.zramAt = now
	}
	var out zramStats
	var stack [256]byte
	for _, p := range c.zramPaths {
		b, err := fsutil.ReadInto(p, stack[:])
		if err != nil {
			continue
		}
		t0, rest := nextToken(b)
		t1, rest := nextToken(rest)
		t2, _ := nextToken(rest)
		if len(t2) == 0 {
			continue
		}
		o, ok1 := fsutil.ParseUintBytes(t0)
		cm, ok2 := fsutil.ParseUintBytes(t1)
		if !ok1 || !ok2 {
			continue
		}
		out.orig += o
		out.compr += cm
	}
	return out
}

type arcInfo struct{ used uint64 }

// readARC reads /proc/spl/kstat/zfs/arcstats (name type value per line) and
// returns size - c_min. Absence is cached for probeInterval so non-ZFS hosts
// do not issue an ENOENT open every second.
func (c *Collector) readARC(now time.Time) (arcInfo, bool) {
	if c.arcAbsent && now.Sub(c.arcCheckedAt) < probeInterval {
		return arcInfo{}, false
	}
	b, err := fsutil.ReadInto(filepath.Join(c.procRoot, "spl", "kstat", "zfs", "arcstats"), c.buf)
	if err != nil {
		c.arcAbsent = true
		c.arcCheckedAt = now
		return arcInfo{}, false
	}
	c.arcAbsent = false
	if cap(b) > cap(c.buf) {
		c.buf = b[:cap(b)]
	}
	var size, cmin uint64
	var hasSize, hasMin bool
	for len(b) > 0 {
		var line []byte
		if i := bytes.IndexByte(b, '\n'); i >= 0 {
			line, b = b[:i], b[i+1:]
		} else {
			line, b = b, nil
		}
		f0, rest := nextToken(line)
		_, rest = nextToken(rest)
		f2, rest := nextToken(rest)
		extra, _ := nextToken(rest)
		if len(f2) == 0 || len(extra) != 0 {
			continue
		}
		v, ok := fsutil.ParseUintBytes(f2)
		if !ok {
			continue
		}
		switch string(f0) {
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
