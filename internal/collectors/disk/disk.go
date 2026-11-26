// Package disk implements the block-device collector of spec 1.3:
// /sys/block/*/stat deltas, busy %, response time, capacity, kind and mounts.
package disk

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/example/mcmon/internal/models"
)

// Options configures the collector.
type Options struct {
	ProcRoot string
	SysRoot  string
}

// Collector samples every block device once per call.
type Collector struct {
	procRoot, sysRoot string
	prev              map[string]blockStat
	prevAt            time.Time
	primed            bool
	warnings          []string
}

// New builds a disk collector.
func New(o Options) *Collector {
	proc, sys := o.ProcRoot, o.SysRoot
	if proc == "" {
		proc = "/proc"
	}
	if sys == "" {
		sys = "/sys"
	}
	return &Collector{procRoot: proc, sysRoot: sys, prev: map[string]blockStat{}}
}

func (*Collector) Name() string { return "disk" }

// TakeWarnings implements collectors.Warner.
func (c *Collector) TakeWarnings() []string {
	w := c.warnings
	c.warnings = nil
	return w
}

func (c *Collector) warn(format string, args ...any) {
	c.warnings = append(c.warnings, fmt.Sprintf(format, args...))
}

// Collect implements collectors.Collector.
func (c *Collector) Collect(ctx context.Context, now time.Time) ([]models.DiskSnapshot, error) {
	root := filepath.Join(c.sysRoot, "block")
	ents, err := os.ReadDir(root)
	if err != nil {
		c.warn("disk: %s: %v", root, err)
		return nil, nil
	}
	elapsed := 0.0
	if c.primed {
		elapsed = now.Sub(c.prevAt).Seconds()
	}
	mounts := readMounts(c.procRoot)

	next := make(map[string]blockStat, len(ents))
	out := make([]models.DiskSnapshot, 0, len(ents))
	for _, e := range ents {
		if ctx.Err() != nil {
			break
		}
		id := e.Name()
		if isIgnored(id) {
			continue
		}
		// /sys/block entries are symlinks on sysfs, so IsDir() is not enough.
		if st, err := os.Stat(filepath.Join(root, id)); err != nil || !st.IsDir() {
			continue
		}
		bs, ok := readBlockStat(filepath.Join(root, id, "stat"))
		if !ok {
			continue
		}
		next[id] = bs

		dev := filepath.Join(root, id)
		d := models.DiskSnapshot{ID: id}
		if v := readString(filepath.Join(dev, "device/vendor")); v != "" {
			d.Model = models.Some(strings.TrimSpace(v + " " + readString(filepath.Join(dev, "device/model"))))
		} else if m := readString(filepath.Join(dev, "device/model")); m != "" {
			d.Model = models.Some(strings.TrimSpace(m))
		}
		if d.Model.OK && d.Model.V == "" {
			d.Model = models.None[string]()
		}
		d.Kind = kindOf(dev, id)
		if v, ok := readUint(filepath.Join(dev, "size")); ok {
			d.CapacityBytes = models.Some(v * 512)
		}
		if ms := mountsFor(id, mounts); len(ms) > 0 {
			sort.Strings(ms)
			d.Mounts = ms
		}

		if prev, seen := c.prev[id]; seen && elapsed > 0 {
			d.ReadBps = float64(satSub(bs.readSectors, prev.readSectors)) * 512 / elapsed
			d.WriteBps = float64(satSub(bs.writeSectors, prev.writeSectors)) * 512 / elapsed
			d.BusyPct = busyPct(satSub(bs.ioTicks, prev.ioTicks), elapsed)

			ticks := satSub(bs.readTicks, prev.readTicks) + satSub(bs.writeTicks, prev.writeTicks) +
				satSub(bs.discardTicks, prev.discardTicks) + satSub(bs.flushTicks, prev.flushTicks)
			ios := satSub(bs.readIOS, prev.readIOS) + satSub(bs.writeIOS, prev.writeIOS) +
				satSub(bs.discardIOS, prev.discardIOS) + satSub(bs.flushIOS, prev.flushIOS)
			if ios > 0 {
				d.ResponseMs = float64(ticks) / float64(ios)
			}
		}
		d.ReadTotal = bs.readSectors * 512
		d.WriteTotal = bs.writeSectors * 512
		out = append(out, d)
	}
	c.prev, c.prevAt, c.primed = next, now, true
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// busyPct clamps Δio_ticks (ms per second / 10 = percent) to 100.
func busyPct(dTicks uint64, elapsed float64) float64 {
	if elapsed <= 0 {
		return 0
	}
	v := float64(dTicks) / (elapsed * 10)
	if v > 100 {
		return 100
	}
	return v
}

// kindOf derives the media type from the name prefix, falling back to the
// rotational flag (spec 1.3 `[D]`).
func kindOf(devDir, id string) string {
	switch {
	case strings.HasPrefix(id, "nvme"):
		return "nvme"
	case strings.HasPrefix(id, "mmc"):
		return "mmc"
	case strings.HasPrefix(id, "fd"):
		return "floppy"
	case strings.HasPrefix(id, "sr"):
		return "optical"
	}
	if v, ok := readUint(filepath.Join(devDir, "queue/rotational")); ok {
		if v == 0 {
			return "ssd"
		}
		return "hdd"
	}
	return "unknown"
}

func readBlockStat(path string) (blockStat, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return blockStat{}, false
	}
	return parseBlockStat(b)
}

func readString(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func readUint(path string) (uint64, bool) {
	s := readString(path)
	if s == "" {
		return 0, false
	}
	var v uint64
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
		v = v*10 + uint64(s[i]-'0')
	}
	return v, true
}
