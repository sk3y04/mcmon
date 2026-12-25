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

	"github.com/sk3y04/mcmon/internal/fsutil"
	"github.com/sk3y04/mcmon/internal/models"
)

// mountsInterval bounds how often /proc/self/mountinfo is re-parsed.
const mountsInterval = 5 * time.Second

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
	mounts            map[string][]string
	mountsAt          time.Time
	statBuf           [256]byte
	warnings          []string
	// static caches the identity of each device (vendor, model, kind,
	// capacity). These never change for a live device, and re-reading them on
	// every tick cost more than the counters themselves.
	static map[string]diskStatic
}

// diskStatic is the per-device information that only changes on hot-plug.
type diskStatic struct {
	model    models.Opt[string]
	kind     string
	capacity models.Opt[uint64]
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
	return &Collector{procRoot: proc, sysRoot: sys, prev: map[string]blockStat{},
		static: map[string]diskStatic{}}
}

// Name implements collectors.Collector.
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
	if c.mountsAt.IsZero() || now.Sub(c.mountsAt) >= mountsInterval {
		c.mounts = readMounts(c.procRoot)
		c.mountsAt = now
	}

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
		dev := filepath.Join(root, id)
		bs, ok := c.readBlockStat(filepath.Join(dev, "stat"))
		if !ok {
			continue
		}
		next[id] = bs

		d := models.DiskSnapshot{ID: id}
		st, known := c.static[id]
		if !known {
			st = readDiskStatic(dev, id)
			c.static[id] = st
		}
		d.Model, d.Kind, d.CapacityBytes = st.model, st.kind, st.capacity
		if ms := mountsFor(id, c.mounts); len(ms) > 0 {
			sort.Strings(ms)
			d.Mounts = ms
		}

		if prev, seen := c.prev[id]; seen && elapsed > 0 {
			d.ReadBps = float64(fsutil.SatSub(bs.readSectors, prev.readSectors)) * 512 / elapsed
			d.WriteBps = float64(fsutil.SatSub(bs.writeSectors, prev.writeSectors)) * 512 / elapsed
			d.BusyPct = busyPct(fsutil.SatSub(bs.ioTicks, prev.ioTicks), elapsed)

			ticks := fsutil.SatSub(bs.readTicks, prev.readTicks) + fsutil.SatSub(bs.writeTicks, prev.writeTicks) +
				fsutil.SatSub(bs.discardTicks, prev.discardTicks) + fsutil.SatSub(bs.flushTicks, prev.flushTicks)
			ios := fsutil.SatSub(bs.readIOS, prev.readIOS) + fsutil.SatSub(bs.writeIOS, prev.writeIOS) +
				fsutil.SatSub(bs.discardIOS, prev.discardIOS) + fsutil.SatSub(bs.flushIOS, prev.flushIOS)
			if ios > 0 {
				d.ResponseMs = float64(ticks) / float64(ios)
			}
		}
		d.ReadTotal = bs.readSectors * 512
		d.WriteTotal = bs.writeSectors * 512
		out = append(out, d)
	}
	// Drop identities of devices that disappeared.
	for id := range c.static {
		if _, ok := next[id]; !ok {
			delete(c.static, id)
		}
	}
	c.prev, c.prevAt, c.primed = next, now, true
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// readDiskStatic reads the identity files of one device.
func readDiskStatic(dev, id string) diskStatic {
	var st diskStatic
	if v := fsutil.ReadString(filepath.Join(dev, "device", "vendor")); v != "" {
		st.model = models.Some(strings.TrimSpace(v + " " + fsutil.ReadString(filepath.Join(dev, "device", "model"))))
	} else if m := fsutil.ReadString(filepath.Join(dev, "device", "model")); m != "" {
		st.model = models.Some(strings.TrimSpace(m))
	}
	if st.model.OK && st.model.V == "" {
		st.model = models.None[string]()
	}
	st.kind = kindOf(dev, id)
	if v, ok := fsutil.ReadUint(filepath.Join(dev, "size")); ok {
		st.capacity = models.Some(v * 512)
	}
	return st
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
	if v, ok := fsutil.ReadUint(filepath.Join(devDir, "queue", "rotational")); ok {
		if v == 0 {
			return "ssd"
		}
		return "hdd"
	}
	return "unknown"
}

func (c *Collector) readBlockStat(path string) (blockStat, bool) {
	b, err := fsutil.ReadInto(path, c.statBuf[:])
	if err != nil {
		return blockStat{}, false
	}
	return parseBlockStat(b)
}
