package process

import (
	"context"
	"fmt"
	"github.com/example/mcmon/internal/fsutil"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/example/mcmon/internal/models"
)

// clockTicks is sysconf(_SC_CLK_TCK) for the Linux userspace ABI on every
// architecture this monitor targets (x86_64, arm64, riscv64, loongarch64).
// Alpha and MIPS use 1024 and are out of scope.
const clockTicks = 100

// Options configures the process collector.
type Options struct {
	ProcRoot string
	Workers  int
	CPUScale string // "machine" (default) or "core"
}

// procStatic caches the process fields that only change when a PID is reused:
// cmdline, exe and thread count. They are re-read when starttime changes.
type procStatic struct {
	startTicks uint64
	cmd        []string
	exe        string
	tasks      uint32
	pidStr     string
}

// prevStat is the previous sample of one PID. It keeps the previous memory and
// disk values too, because those files are read on alternate ticks (see
// memRotate) while the CPU counters are read every tick.
type prevStat struct {
	utime, stime          uint64
	readBytes, writeBytes uint64
	startTicks            uint64
	at                    time.Time
	// ioAt is when readBytes/writeBytes were last READ, not the last sample
	// time: the io counters advance only every memRotate ticks, so the disk
	// rate must divide by now-ioAt, never by now-at (which would overstate
	// the rate by the rotation factor).
	ioAt      time.Time
	mem, swap uint64
	diskBps   float64
}

// memRotate is the number of ticks over which /proc/<pid>/{status,io} are
// re-read. Reading them every tick costs more than the rest of the collector on
// a 1000-PID host; rates stay exact because the disk delta is divided by the
// time since the previous io READ (prevStat.ioAt), not the nominal interval.
const memRotate = 2

// Collector samples every process once per call.
type Collector struct {
	procRoot  string
	workers   int
	cpuScale  string
	pageSize  uint64
	prev      map[uint32]prevStat
	static    map[uint32]procStatic
	prevAt    time.Time
	primed    bool
	share     mapsCache
	tick      uint64
	ncpu      int
	ncpuAt    time.Time
	warnings  []string
	mu        sync.Mutex
	shortPIDs int
	eaccesIO  int
}

// New builds a process collector.
func New(o Options) *Collector {
	proc := o.ProcRoot
	if proc == "" {
		proc = "/proc"
	}
	w := o.Workers
	if w <= 0 {
		w = runtime.GOMAXPROCS(0)
		if w > 4 {
			w = 4
		}
	}
	if w < 1 {
		w = 1
	}
	scale := o.CPUScale
	if scale != "core" {
		scale = "machine"
	}
	proc = strings.TrimSuffix(proc, "/")
	if proc == "" {
		proc = "/"
	}
	return &Collector{
		procRoot: proc, workers: w, cpuScale: scale,
		pageSize: uint64(os.Getpagesize()),
		prev:     map[uint32]prevStat{},
		static:   map[uint32]procStatic{},
	}
}

func (*Collector) Name() string { return "process" }

// StartTicks reads field 22 (starttime) of <procRoot>/<pid>/stat. It is the
// PID-reuse guard: a caller about to signal a PID re-reads this immediately
// before kill(2) and compares it with the value captured when the user chose
// the process. ok is false when the PID exited or stat is unreadable.
func StartTicks(procRoot string, pid uint32) (uint64, bool) {
	b, err := os.ReadFile(procRoot + "/" + strconv.FormatUint(uint64(pid), 10) + "/stat")
	if err != nil {
		return 0, false
	}
	si, ok := parseStat(b)
	if !ok {
		return 0, false
	}
	return si.starttime, true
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
func (c *Collector) Collect(ctx context.Context, now time.Time) (map[uint32]*models.Process, error) {
	pids, err := c.listPIDs()
	if err != nil {
		c.warn("process: proc: %v", err)
		return map[uint32]*models.Process{}, nil
	}
	c.ncpu = c.cpuCount(now)
	c.refreshMaps(ctx, now, pids)
	c.tick++
	c.shortPIDs, c.eaccesIO = 0, 0

	workers := c.workers
	if workers > len(pids) {
		workers = len(pids)
	}
	if workers < 1 {
		workers = 1
	}
	parts := make([]map[uint32]*models.Process, workers)
	next := make([]map[uint32]prevStat, workers)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		lo := w * len(pids) / workers
		hi := (w + 1) * len(pids) / workers
		wg.Add(1)
		go func(w int, shard []uint32) {
			defer wg.Done()
			parts[w], next[w] = c.sampleShard(ctx, shard, now)
		}(w, pids[lo:hi])
	}
	wg.Wait()

	out := make(map[uint32]*models.Process, len(pids))
	prev := make(map[uint32]prevStat, len(pids))
	for w := range parts {
		for pid, p := range parts[w] {
			out[pid] = p
		}
		for pid, s := range next[w] {
			prev[pid] = s
		}
	}
	c.attachChildren(out)
	c.rebuildStatic(out)
	c.prev, c.prevAt, c.primed = prev, now, true

	if c.shortPIDs > 0 {
		c.warn("process: %d pids vanished between readdir and read", c.shortPIDs)
	}
	if c.eaccesIO > 0 {
		c.warn("process: disk io unreadable (EACCES) for %d pids; their disk_bps is 0", c.eaccesIO)
	}
	return out, nil
}

func (c *Collector) sampleShard(ctx context.Context, pids []uint32, now time.Time) (map[uint32]*models.Process, map[uint32]prevStat) {
	out := make(map[uint32]*models.Process, len(pids))
	next := make(map[uint32]prevStat, len(pids))
	for _, pid := range pids {
		if ctx.Err() != nil {
			return out, next
		}
		p, st, ok := c.samplePID(pid, now)
		if !ok {
			c.noteVanished()
			continue
		}
		out[pid] = p
		next[pid] = st
	}
	return out, next
}

// samplePID reads one process. ok is false when the PID exited mid-scan.
func (c *Collector) samplePID(pid uint32, now time.Time) (*models.Process, prevStat, bool) {
	// Paths are built by concatenation: filepath.Join's Clean() shows up in the
	// profile when it runs three times per PID per tick.
	var base string
	if cached, ok := c.static[pid]; ok {
		base = c.procRoot + "/" + cached.pidStr
	} else {
		base = c.procRoot + "/" + strconv.FormatUint(uint64(pid), 10)
	}
	b, err := os.ReadFile(base + "/stat")
	if err != nil {
		return nil, prevStat{}, false
	}
	si, ok := parseStat(b)
	if !ok {
		return nil, prevStat{}, false
	}
	p := &models.Process{
		PID:        pid,
		Parent:     si.ppid,
		Name:       si.comm,
		State:      si.state,
		StartTicks: si.starttime,
	}
	if cached, ok := c.static[pid]; ok && cached.startTicks == si.starttime {
		p.Cmd, p.Exe, p.TaskCount = cached.cmd, cached.exe, cached.tasks
	} else {
		p.Cmd = readCmdline(base)
		p.Exe = readExe(base)
		p.TaskCount = c.taskCount(base)
	}

	st := prevStat{utime: si.utime, stime: si.stime, startTicks: si.starttime, at: now}
	prev, seen := c.prev[pid]
	if seen && prev.startTicks != si.starttime {
		// PID reuse: forget the old counters so no corrupt delta is produced.
		seen = false
	}

	// status/io rotate: each PID is re-read every memRotate ticks.
	if !seen || (pid+uint32(c.tick))%memRotate == 0 {
		stt := readStatus(base, c.pageSize)
		share := c.share.share[pid]
		if share < 1 {
			share = 1
		}
		st.mem = stt.rssAnon + stt.rssShmem + uint64(float64(stt.rssFile)/share)
		st.swap = stt.vmSwap
		io := readIO(base)
		if io.ok {
			st.readBytes, st.writeBytes = io.readBytes, io.writeBytes
			st.ioAt = now
			if seen && !prev.ioAt.IsZero() {
				// Divide by the time since the last io READ: the byte delta
				// spans memRotate ticks, not one.
				if dt := now.Sub(prev.ioAt).Seconds(); dt > 0 {
					st.diskBps = float64(fsutil.SatSub(io.readBytes, prev.readBytes)+fsutil.SatSub(io.writeBytes, prev.writeBytes)) / dt
				}
			}
		} else {
			// io unreadable: carry the previous baseline AND its timestamp so
			// the next successful read still divides by the true elapsed time.
			st.readBytes, st.writeBytes, st.ioAt, st.diskBps = prev.readBytes, prev.writeBytes, prev.ioAt, prev.diskBps
			if _, err := os.Stat(base + "/io"); err != nil && os.IsPermission(err) {
				c.noteEACCESIO()
			}
		}
	} else {
		st.mem, st.swap, st.diskBps = prev.mem, prev.swap, prev.diskBps
		st.readBytes, st.writeBytes, st.ioAt = prev.readBytes, prev.writeBytes, prev.ioAt
	}
	p.Usage.MemoryBytes = st.mem
	p.Usage.SwapBytes = st.swap
	p.Usage.DiskBps = st.diskBps

	if seen {
		if dt := now.Sub(prev.at).Seconds(); dt > 0 {
			p.Usage.CPUPct = c.cpuPct(si, prev, dt)
			p.Valid = true
		}
	}
	return p, st, true
}

// cpuPct implements spec 1.10: jiffies → ms → percent of one core, capped at
// ncpu*100, then normalised to the machine scale unless --cpu-scale=core.
func (c *Collector) cpuPct(si statInfo, prev prevStat, elapsed float64) float64 {
	if elapsed <= 0 {
		return 0
	}
	dJiffies := fsutil.SatSub(si.utime, prev.utime) + fsutil.SatSub(si.stime, prev.stime)
	if dJiffies == 0 {
		return 0
	}
	ms := float64(dJiffies) * 1000 / clockTicks
	pct := ms / (elapsed * 1000) * 100
	max := float64(c.ncpu) * 100
	if max <= 0 {
		max = 100
	}
	if pct > max {
		pct = max
	}
	if c.cpuScale == "machine" && c.ncpu > 0 {
		pct /= float64(c.ncpu)
	}
	return pct
}

// rebuildStatic keeps the static cache to the PIDs seen in this sample.
func (c *Collector) rebuildStatic(procs map[uint32]*models.Process) {
	next := make(map[uint32]procStatic, len(procs))
	for pid, p := range procs {
		next[pid] = procStatic{startTicks: p.StartTicks, cmd: p.Cmd, exe: p.Exe,
			tasks: p.TaskCount, pidStr: strconv.FormatUint(uint64(pid), 10)}
	}
	c.static = next
}

func (c *Collector) attachChildren(procs map[uint32]*models.Process) {
	for _, p := range procs {
		if p.Parent == 0 {
			continue
		}
		if parent, ok := procs[p.Parent]; ok {
			parent.Children = append(parent.Children, p.PID)
		}
	}
	for _, p := range procs {
		if len(p.Children) > 1 {
			sort.Slice(p.Children, func(i, j int) bool { return p.Children[i] < p.Children[j] })
		}
	}
}

func (c *Collector) listPIDs() ([]uint32, error) {
	ents, err := os.ReadDir(c.procRoot)
	if err != nil {
		return nil, err
	}
	out := make([]uint32, 0, len(ents))
	for _, e := range ents {
		if !e.IsDir() {
			continue
		}
		v, err := strconv.ParseUint(e.Name(), 10, 32)
		if err != nil {
			continue
		}
		out = append(out, uint32(v))
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out, nil
}

// ncpuRefresh bounds how often the logical-CPU census is re-read: it changes
// only on CPU hot-plug, and /proc/stat is already parsed by the cpu collector.
const ncpuRefresh = 5 * time.Second

// cpuCount returns the cached logical-CPU count, refreshing it at most every
// ncpuRefresh.
func (c *Collector) cpuCount(now time.Time) int {
	if c.ncpu == 0 || now.Sub(c.ncpuAt) >= ncpuRefresh {
		c.ncpu = c.countCPUs()
		c.ncpuAt = now
	}
	return c.ncpu
}

// countCPUs counts cpuN lines so process percentages can be normalised.
func (c *Collector) countCPUs() int {
	b, err := os.ReadFile(filepath.Join(c.procRoot, "stat"))
	if err != nil {
		n := runtime.NumCPU()
		if n < 1 {
			n = 1
		}
		return n
	}
	n := 0
	for _, line := range splitLines(b) {
		if len(line) > 3 && strings.HasPrefix(string(line), "cpu") && line[3] >= '0' && line[3] <= '9' {
			n++
		}
	}
	if n == 0 {
		n = 1
	}
	return n
}

func readCmdline(base string) []string {
	b, err := os.ReadFile(base + "/cmdline")
	if err != nil || len(b) == 0 {
		return nil
	}
	var out []string
	start := 0
	for i := 0; i <= len(b); i++ {
		if i == len(b) || b[i] == 0 {
			if i > start {
				out = append(out, string(b[start:i]))
			}
			start = i + 1
		}
	}
	return out
}

func readExe(base string) string {
	t, err := os.Readlink(base + "/exe")
	if err != nil {
		return ""
	}
	return t
}

func (c *Collector) taskCount(base string) uint32 {
	ents, err := os.ReadDir(base + "/task")
	if err != nil {
		return 1
	}
	n := uint32(0)
	for _, e := range ents {
		if _, err := strconv.ParseUint(e.Name(), 10, 32); err == nil {
			n++
		}
	}
	if n == 0 {
		n = 1
	}
	return n
}

// readStatus falls back to statm when status is unreadable (spec 1.10).
func readStatus(base string, pageSize uint64) statusInfo {
	b, err := os.ReadFile(base + "/status")
	if err == nil {
		return parseStatus(b)
	}
	st, err := os.ReadFile(base + "/statm")
	if err != nil {
		return statusInfo{}
	}
	return statusInfo{rssAnon: parseStatm(st, pageSize)}
}

func readIO(base string) ioInfo {
	b, err := os.ReadFile(base + "/io")
	if err != nil {
		return ioInfo{}
	}
	return parseIO(b)
}

// noteVanished and noteEACCESIO are called from worker goroutines.
func (c *Collector) noteVanished() {
	c.mu.Lock()
	c.shortPIDs++
	c.mu.Unlock()
}

func (c *Collector) noteEACCESIO() {
	c.mu.Lock()
	c.eaccesIO++
	c.mu.Unlock()
}
