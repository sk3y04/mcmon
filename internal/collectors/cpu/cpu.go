// Package cpu implements the CPU collector of spec 1.1: /proc/stat deltas,
// cpufreq, caches, RAPL and the process/thread counters.
package cpu

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"time"

	"github.com/sk3y04/mcmon/internal/fsutil"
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
	prevOverall       times
	prevOverallOK     bool
	prevCPU           map[int]times
	statBuf           []byte
	warnings          []string
	rapl              raplState
	raplWarned        bool
	temps             tempCache
	freqPaths         []string
	countsAt          time.Time
	procs, threads    int
	hwInit            bool
	hwLogical         int
	policyAt          time.Time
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

// policyInterval bounds how often mutable cpufreq policy files (governor, EPP,
// policy list) are re-read. Hardware-immutable fields (model, virt, caches,
// sockets) are read once at startup and on logical CPU count changes.
const policyInterval = 30 * time.Second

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
	return &Collector{
		procRoot: proc,
		sysRoot:  sys,
		prevCPU:  map[int]times{},
		statBuf:  make([]byte, 4096),
		readDir:  os.ReadDir,
	}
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

	b, err := fsutil.ReadInto(filepath.Join(c.procRoot, "stat"), c.statBuf)
	if err != nil {
		c.warn("cpu: stat: %v", err)
		return s, nil
	}
	if cap(b) > cap(c.statBuf) {
		c.statBuf = b[:cap(b)]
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
	threads := make([]thread, 0, len(stats))
	hasOverall := false
	seenCPU := make(map[int]times, len(stats))
	for i := range stats {
		l := &stats[i]
		if l.idx < 0 {
			if c.prevOverallOK {
				s.UtilizationPct, s.KernelPct = pct(c.prevOverall, l.t)
			}
			c.prevOverall, c.prevOverallOK = l.t, true
			hasOverall = true
			continue
		}
		util, kern := 0.0, 0.0
		if prev, ok := c.prevCPU[l.idx]; ok {
			util, kern = pct(prev, l.t)
		}
		seenCPU[l.idx] = l.t
		threads = append(threads, thread{idx: l.idx, util: util, kern: kern})
	}
	if !hasOverall {
		c.warn("cpu: stat: aggregate line missing")
	}
	c.prevCPU = seenCPU
	sort.Slice(threads, func(i, j int) bool { return threads[i].idx < threads[j].idx })
	s.LogicalCPUs = len(threads)
	s.PerThreadPct = make([]float64, len(threads))
	s.PerThreadKernel = make([]float64, len(threads))
	for i, t := range threads {
		s.PerThreadPct[i] = t.util
		s.PerThreadKernel[i] = t.kern
	}

	// Hardware-immutable metadata is read once at startup; topology-derived
	// fields (sockets, caches) refresh only when the logical CPU count changes.
	var ciInfo *cpuInfo
	if !c.hwInit {
		if ciBytes, err := os.ReadFile(filepath.Join(c.procRoot, "cpuinfo")); err == nil {
			info := parseCPUInfo(ciBytes)
			ciInfo = &info
			c.stat.name = prettyModel(info.model)
			c.stat.virt, c.stat.isVM = virtualization(info, c.procRoot)
		} else {
			c.warn("cpu: cpuinfo: %v", err)
		}
		c.stat.base, c.stat.driver = readFreqStatic(c.sysRoot)
		c.hwInit = true
	}
	topologyChanged := c.hwLogical != s.LogicalCPUs
	if topologyChanged {
		c.stat.sockets = readSockets(c.sysRoot)
		cs := readCaches(c.sysRoot)
		c.stat.l1, c.stat.l2, c.stat.l3, c.stat.l4 = cs.l1, cs.l2, cs.l3, cs.l4
		c.hwLogical = s.LogicalCPUs
	}
	if topologyChanged || c.policyAt.IsZero() || now.Sub(c.policyAt) >= policyInterval {
		c.stat.governor, c.stat.epp = readFreqPolicy(c.sysRoot)
		c.freqPaths = discoverScalingCurPaths(c.sysRoot)
		c.policyAt = now
	}

	// Fast path: cached cpufreq policy paths answer frequency without globbing
	// sysfs or parsing /proc/cpuinfo again.
	if khz, ok := maxScalingCurFreqPaths(c.freqPaths); ok {
		s.FreqMHz, s.FreqSource = models.Some(float64(khz)/1000), "cpufreq"
	} else {
		if ciInfo == nil {
			if ciBytes, err := os.ReadFile(filepath.Join(c.procRoot, "cpuinfo")); err == nil {
				info := parseCPUInfo(ciBytes)
				ciInfo = &info
			} else {
				c.warn("cpu: cpuinfo: %v", err)
			}
		}
		if ciInfo != nil {
			s.FreqMHz, s.FreqSource = freqFromCPUInfo(*ciInfo)
		}
	}
	s.Name = c.stat.name
	s.Sockets = c.stat.sockets
	s.BaseFreqMHz, s.Governor, s.ScalingDriver, s.EPP = c.stat.base, c.stat.governor, c.stat.driver, c.stat.epp
	s.Virtualization, s.IsVM = c.stat.virt, c.stat.isVM
	s.L1Bytes, s.L2Bytes, s.L3Bytes, s.L4Bytes = c.stat.l1, c.stat.l2, c.stat.l3, c.stat.l4
	s.TempC, s.PerThreadTempC = c.temps.read(c.sysRoot, s.LogicalCPUs)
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

// hasPowercap reports whether any package RAPL domain exists, reusing the
// discovery done by raplState.power when available.
func (c *Collector) hasPowercap() bool {
	if c.rapl.discovered {
		return c.rapl.hasPackage
	}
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
	var stack [128]byte
	if b, err := fsutil.ReadInto(filepath.Join(c.procRoot, "uptime"), stack[:]); err == nil {
		tok, _ := nextToken(b)
		if len(tok) > 0 {
			whole, _, _ := bytes.Cut(tok, []byte("."))
			if v, ok := fsutil.ParseUintBytes(whole); ok {
				return v
			}
			if v, err := strconv.ParseFloat(string(tok), 64); err == nil && v >= 0 {
				return uint64(v)
			}
		}
	}
	return bootTimeSeconds()
}

func readLoadAvg(path string) [3]models.Opt[float64] {
	var out [3]models.Opt[float64]
	var stack [128]byte
	b, err := fsutil.ReadInto(path, stack[:])
	if err != nil {
		return out
	}
	rest := b
	for i := range 3 {
		var tok []byte
		tok, rest = nextToken(rest)
		if len(tok) == 0 {
			break
		}
		if v, err := strconv.ParseFloat(string(tok), 64); err == nil {
			out[i] = models.Some(v)
		}
	}
	return out
}
