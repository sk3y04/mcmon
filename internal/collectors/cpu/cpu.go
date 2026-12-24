// Package cpu implements the CPU collector of spec 1.1: /proc/stat deltas,
// cpufreq, caches, RAPL and the process/thread counters.
package cpu

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/sk3y04/mcmon/internal/models"
)

// Options configures the collector. Empty roots default to /proc and /sys.
type Options struct {
	ProcRoot string
	SysRoot  string
}

// Collector samples the CPU domain once per call.
type Collector struct {
	procRoot, sysRoot string
	prev              map[string]times
	warnings          []string
	rapl              raplState
	raplWarned        bool
	countsAt          time.Time
	procs, threads    int
	staticAt          time.Time
	stat              cpuStatic
	powercapOK        *bool
	// readDir is os.ReadDir; tests swap it to exercise the error paths.
	readDir func(string) ([]os.DirEntry, error)
}

// cpuStatic groups the fields that only change on hot-plug/reconfiguration.
type cpuStatic struct {
	name                  string
	sockets               int
	l1, l2, l3, l4        models.Opt[uint64]
	base                  models.Opt[float64]
	governor, driver, epp models.Opt[string]
	virt                  models.Opt[string]
	isVM                  bool
}

// staticInterval bounds how often the slow sysfs tree walks (caches, sockets,
// cpuinfo) are repeated.
const staticInterval = 30 * time.Second

// countsInterval bounds how often the process/thread census is refreshed.
const countsInterval = 5 * time.Second

// New builds a CPU collector.
func New(o Options) *Collector {
	proc, sys := o.ProcRoot, o.SysRoot
	if proc == "" {
		proc = "/proc"
	}
	if sys == "" {
		sys = "/sys"
	}
	return &Collector{procRoot: proc, sysRoot: sys, prev: map[string]times{}, readDir: os.ReadDir}
}

// Name implements collectors.Collector.
func (*Collector) Name() string { return "cpu" }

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
func (c *Collector) Collect(ctx context.Context, now time.Time) (models.CPUSnapshot, error) {
	s := models.CPUSnapshot{At: now}

	b, err := os.ReadFile(filepath.Join(c.procRoot, "stat"))
	if err != nil {
		c.warn("cpu: stat: %v", err)
		return s, nil
	}
	stats := parseStat(b)
	if len(stats) == 0 {
		c.warn("cpu: stat: no cpu lines")
		return s, nil
	}

	// Per-thread percentages, ordered by CPU index.
	type thread struct {
		idx  int
		util float64
		kern float64
	}
	var threads []thread
	var overall *times
	next := make(map[string]times, len(stats))
	for i := range stats {
		l := &stats[i]
		next[l.name] = l.t
		util, kern := 0.0, 0.0
		if prev, ok := c.prev[l.name]; ok {
			util, kern = pct(prev, l.t)
		}
		if l.name == "cpu" {
			s.UtilizationPct, s.KernelPct = util, kern
			t := l.t
			overall = &t
			continue
		}
		idx, err := strconv.Atoi(l.name[3:])
		if err != nil {
			continue // cpu<N> is the only shape; skip a malformed line
		}
		threads = append(threads, thread{idx: idx, util: util, kern: kern})
	}
	if overall == nil {
		c.warn("cpu: stat: aggregate line missing")
	}
	c.prev = next
	sort.Slice(threads, func(i, j int) bool { return threads[i].idx < threads[j].idx })
	s.LogicalCPUs = len(threads)
	s.PerThreadPct = make([]float64, len(threads))
	s.PerThreadKernel = make([]float64, len(threads))
	for i, t := range threads {
		s.PerThreadPct[i] = t.util
		s.PerThreadKernel[i] = t.kern
	}

	// /proc/cpuinfo is tens of KiB on a many-core host: read it at most once per
	// Collect, and only when the static fields are due or cpufreq cannot answer.
	var ciBytes []byte
	if c.staticAt.IsZero() || now.Sub(c.staticAt) >= staticInterval {
		c.stat = cpuStatic{}
		var err error
		ciBytes, err = os.ReadFile(filepath.Join(c.procRoot, "cpuinfo"))
		if err == nil {
			info := parseCPUInfo(ciBytes)
			c.stat.name = prettyModel(info.model)
			f := readFreq(c.sysRoot, info)
			c.stat.base, c.stat.governor, c.stat.driver, c.stat.epp = f.base, f.governor, f.driver, f.epp
			c.stat.virt, c.stat.isVM = virtualization(info, c.procRoot)
		} else {
			c.warn("cpu: cpuinfo: %v", err)
		}
		c.stat.sockets = readSockets(c.sysRoot)
		cs := readCaches(c.sysRoot)
		c.stat.l1, c.stat.l2, c.stat.l3, c.stat.l4 = cs.l1, cs.l2, cs.l3, cs.l4
		c.staticAt = now
	}
	// Fast path: cpufreq sysfs answers the frequency question without parsing
	// /proc/cpuinfo again.
	if khz, ok := maxScalingCurFreq(c.sysRoot); ok {
		s.FreqMHz, s.FreqSource = models.Some(float64(khz)/1000), "cpufreq"
	} else {
		if ciBytes == nil {
			var err error
			ciBytes, err = os.ReadFile(filepath.Join(c.procRoot, "cpuinfo"))
			if err != nil {
				ciBytes = nil
				c.warn("cpu: cpuinfo: %v", err)
			}
		}
		if ciBytes != nil {
			f := readFreq(c.sysRoot, parseCPUInfo(ciBytes))
			s.FreqMHz, s.FreqSource = f.mhz, f.source
		}
	}
	s.Name = c.stat.name
	s.Sockets = c.stat.sockets
	s.BaseFreqMHz, s.Governor, s.ScalingDriver, s.EPP = c.stat.base, c.stat.governor, c.stat.driver, c.stat.epp
	s.Virtualization, s.IsVM = c.stat.virt, c.stat.isVM
	s.L1Bytes, s.L2Bytes, s.L3Bytes, s.L4Bytes = c.stat.l1, c.stat.l2, c.stat.l3, c.stat.l4
	s.TempC, s.PerThreadTempC = readTemps(c.sysRoot, s.LogicalCPUs)
	s.PowerW = c.rapl.power(c.sysRoot, now)
	if !s.PowerW.OK && !c.raplWarned {
		c.raplWarned = true
		if c.hasPowercap() {
			c.warn("cpu: RAPL energy_uj unreadable (needs root/CAP_SYS_ADMIN); power_w is null")
		}
	}

	// Counting threads walks every /proc/<pid>/task directory; it changes
	// slowly, so it is refreshed every few ticks while utilisation stays 1 Hz.
	if c.countsAt.IsZero() || now.Sub(c.countsAt) >= countsInterval {
		if procs, threads, ok := c.countProcs(ctx); ok {
			c.procs, c.threads = procs, threads
		}
		c.countsAt = now
	}
	s.Processes, s.Threads = c.procs, c.threads
	// /proc/sys/fs/file-nr: "<allocated>	<free>	<max>".
	if v, ok := readFirstUint(filepath.Join(c.procRoot, "sys", "fs", "file-nr")); ok {
		s.Handles = models.Some(v)
	}
	s.UptimeSeconds = c.uptime()
	s.LoadAvg = readLoadAvg(filepath.Join(c.procRoot, "loadavg"))
	return s, nil
}

// virtualisation derives the CPU feature name, the "KVM / " prefix and the VM
// flag without D-Bus (spec 1.1 `[D]`).
func virtualization(ci cpuInfo, procRoot string) (models.Opt[string], bool) {
	var name string
	switch {
	case ci.flags["vmx"]:
		name = "Intel VT-x"
	case ci.flags["svm"]:
		name = "AMD-V"
	}
	if name != "" && procRoot == "/proc" {
		if _, err := os.Stat("/dev/kvm"); err == nil {
			name = "KVM / " + name
		}
	}
	if name == "" {
		return models.None[string](), ci.flags["hypervisor"]
	}
	return models.Some(name), ci.flags["hypervisor"]
}

// hasPowercap probes the RAPL tree once: it decides whether a null power_w is
// a permission problem worth warning about or simply absent hardware.
func (c *Collector) hasPowercap() bool {
	if c.powercapOK == nil {
		v := hasPackagePowercap(c.sysRoot)
		c.powercapOK = &v
	}
	return *c.powercapOK
}

// countProcs counts numeric /proc entries and their threads. ok is false when
// /proc itself could not be read, so the caller keeps the previous census
// instead of reporting zero processes.
func (c *Collector) countProcs(ctx context.Context) (procs, threads int, ok bool) {
	ents, err := c.readDir(c.procRoot)
	if err != nil {
		c.warn("cpu: proc: %v", err)
		return 0, 0, false
	}
	for _, e := range ents {
		if ctx.Err() != nil {
			return procs, threads, true
		}
		if !e.IsDir() || !allDigits(e.Name()) {
			continue
		}
		procs++
		tasks, err := os.ReadDir(filepath.Join(c.procRoot, e.Name(), "task"))
		if err != nil {
			threads++
			continue
		}
		n := 0
		for _, t := range tasks {
			if allDigits(t.Name()) {
				n++
			}
		}
		if n == 0 {
			n = 1
		}
		threads += n
	}
	return procs, threads, true
}

// uptime reads /proc/uptime (same value as CLOCK_BOOTTIME) so the collector
// stays testable against a fixture root.
func (c *Collector) uptime() uint64 {
	if b, err := os.ReadFile(filepath.Join(c.procRoot, "uptime")); err == nil {
		f := strings.Fields(string(b))
		if len(f) > 0 {
			if v, err := strconv.ParseFloat(f[0], 64); err == nil && v >= 0 {
				return uint64(v)
			}
		}
	}
	return bootTimeSeconds()
}

func readLoadAvg(path string) [3]models.Opt[float64] {
	var out [3]models.Opt[float64]
	b, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	f := strings.Fields(string(b))
	for i := 0; i < 3 && i < len(f); i++ {
		if v, err := strconv.ParseFloat(f[i], 64); err == nil {
			out[i] = models.Some(v)
		}
	}
	return out
}
