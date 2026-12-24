// Package network implements the interface collector of spec 1.4:
// rx/tx byte deltas, link speed, interface kind and addresses.
package network

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/sk3y04/mcmon/internal/models"

	"github.com/sk3y04/mcmon/internal/fsutil"
)

// addrsShards is how many ticks a full address rotation takes.
const addrsShards = 10

// Options configures the collector.
type Options struct {
	ProcRoot string
	SysRoot  string
}

// Collector samples every network interface once per call.
type Collector struct {
	procRoot, sysRoot string
	prev              map[string]counters
	addrs             map[string][]string
	addrsAt           time.Time
	addrsShard        int
	kinds             map[string]string
	speeds            map[string]models.Opt[uint64]
	staticAt          time.Time
	// addrsFn overrides the netlink address lookup. Tests set it so the
	// 10 s refresh path can be exercised against a fixture root.
	addrsFn  func(name string) []string
	prevAt   time.Time
	primed   bool
	warnings []string
}

// New builds a network collector.
func New(o Options) *Collector {
	proc, sys := o.ProcRoot, o.SysRoot
	if proc == "" {
		proc = "/proc"
	}
	if sys == "" {
		sys = "/sys"
	}
	return &Collector{procRoot: proc, sysRoot: sys, prev: map[string]counters{},
		addrs: map[string][]string{}, kinds: map[string]string{},
		speeds: map[string]models.Opt[uint64]{}}
}

// Name implements collectors.Collector.
func (*Collector) Name() string { return "network" }

// interfaceAddrs returns the sorted addresses of one interface.
func (c *Collector) interfaceAddrs(name string) []string {
	if c.addrsFn != nil {
		return c.addrsFn(name)
	}
	iface, err := net.InterfaceByName(name)
	if err != nil {
		return nil
	}
	addrs, err := iface.Addrs()
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(addrs))
	for _, a := range addrs {
		out = append(out, a.String())
	}
	sort.Strings(out)
	return out
}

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
func (c *Collector) Collect(ctx context.Context, now time.Time) ([]models.NetSnapshot, error) {
	dir := filepath.Join(c.sysRoot, "class", "net")
	ents, err := os.ReadDir(dir)
	if err != nil {
		c.warn("network: %s: %v", dir, err)
		return nil, nil
	}
	elapsed := 0.0
	if c.primed {
		elapsed = now.Sub(c.prevAt).Seconds()
	}
	next := make(map[string]counters, len(ents))
	out := make([]models.NetSnapshot, 0, len(ents))
	live := c.sysRoot == "/sys" || c.addrsFn != nil
	// Each interface address lookup is a full netlink dump, so the 51-interface
	// case cost more than every other collector together. One shard is refreshed
	// per tick: everything is filled on the first tick and re-read every
	// addrsShards seconds.
	firstAddrs := live && c.addrsAt.IsZero()
	// Interface kind (several stat calls) and link speed change rarely.
	refreshStatic := c.staticAt.IsZero() || now.Sub(c.staticAt) >= 5*time.Second
	for i, e := range ents {
		if ctx.Err() != nil {
			break
		}
		name := e.Name()
		if strings.HasPrefix(name, "lo") {
			continue
		}
		cur, ok := readCounters(c.sysRoot, name)
		if !ok {
			continue
		}
		next[name] = cur
		if refreshStatic {
			c.kinds[name] = kindOf(c.sysRoot, name)
			if mbps, ok := fsutil.ReadInt(filepath.Join(dir, name, "speed")); ok && mbps > 0 {
				c.speeds[name] = models.Some(uint64(mbps) * 1_000_000 / 8)
			} else {
				c.speeds[name] = models.None[uint64]()
			}
		}
		n := models.NetSnapshot{
			Name:    name,
			Kind:    c.kinds[name],
			RxTotal: cur.rx,
			TxTotal: cur.tx,
		}
		n.LinkSpeedBps = c.speeds[name]
		if prev, seen := c.prev[name]; seen && elapsed > 0 {
			// A counter that went backwards was reset: report 0, re-base.
			n.RxBps = float64(fsutil.SatSub(cur.rx, prev.rx)) / elapsed
			n.TxBps = float64(fsutil.SatSub(cur.tx, prev.tx)) / elapsed
		}
		if live && (firstAddrs || i%addrsShards == c.addrsShard) {
			// Replace, never append: the cache is rebuilt from scratch on every
			// refresh, otherwise each pass doubles the address list.
			c.addrs[name] = c.interfaceAddrs(name)
		}
		if a := c.addrs[name]; len(a) > 0 {
			n.Addrs = append(n.Addrs, a...)
		}
		out = append(out, n)
	}
	if refreshStatic {
		c.staticAt = now
		for name := range c.kinds {
			if _, ok := next[name]; !ok {
				delete(c.kinds, name)
				delete(c.speeds, name)
			}
		}
	}
	if live {
		c.addrsAt = now
		c.addrsShard = (c.addrsShard + 1) % addrsShards
		// Drop addresses of interfaces that disappeared.
		for name := range c.addrs {
			if _, ok := next[name]; !ok {
				delete(c.addrs, name)
			}
		}
	}
	c.prev, c.prevAt, c.primed = next, now, true
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}
