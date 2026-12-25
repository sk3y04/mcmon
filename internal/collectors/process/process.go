package process

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sk3y04/mcmon/internal/fsutil"
	"github.com/sk3y04/mcmon/internal/models"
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

// procStatic caches the process fields that only change when a PID is reused
// or calls execve: cmdline, exe, thread count, and its prebuilt /proc/<pid>
// base path. Re-read whenever starttime or comm changes (execve preserves
// starttime on Linux).
type procStatic struct {
	startTicks uint64
	comm       string
	cmd        []string
	exe        string
	tasks      uint32
	base       string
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
	ioDenied  bool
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
		w = min(runtime.GOMAXPROCS(0), 4)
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

// Name implements collectors.Collector.
func (*Collector) Name() string { return "process" }

// StartTicks reads field 22 (starttime) of <procRoot>/<pid>/stat. It is the
// PID-reuse guard: a caller about to signal a PID re-reads this immediately
// before kill(2) and compares it with the value captured when the user chose
// the process. ok is false when the PID exited or stat is unreadable.
func StartTicks(procRoot string, pid uint32) (uint64, bool) {
	var stack [512]byte
	b, err := fsutil.ReadInto(procRoot+"/"+strconv.FormatUint(uint64(pid), 10)+"/stat", stack[:])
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

	workers := max(min(c.workers, len(pids)), 1)
	parts := make([]map[uint32]*models.Process, workers)
	next := make([]map[uint32]prevStat, workers)
	var wg sync.WaitGroup
	for w := range workers {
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
		maps.Copy(out, parts[w])
		maps.Copy(prev, next[w])
	}
	c.attachChildren(out)
	c.updateStatic(out)
	c.prev, c.prevAt, c.primed = prev, now, true

	if c.shortPIDs > 0 {
		c.warn("process: %d pids vanished between readdir and read", c.shortPIDs)
	}
	if c.eaccesIO > 0 {
		c.warn("process: disk io unreadable (EACCES) for %d pids; their disk_bps is 0", c.eaccesIO)
	}
	return out, nil
}

func (c *Collector) sampleShard(ctx context.Context, pids []uint32, now time.Time) (out map[uint32]*models.Process, next map[uint32]prevStat) {
	out = make(map[uint32]*models.Process, len(pids))
	next = make(map[uint32]prevStat, len(pids))
	buf := make([]byte, 8192)
	var short, eacces int
	for _, pid := range pids {
		if ctx.Err() != nil {
			break
		}
		p, st, deniedIO, ok := c.samplePID(pid, now, &buf)
		if !ok {
			short++
			continue
		}
		if deniedIO {
			eacces++
		}
		out[pid] = p
		next[pid] = st
	}
	if short > 0 || eacces > 0 {
		c.mu.Lock()
		c.shortPIDs += short
		c.eaccesIO += eacces
		c.mu.Unlock()
	}
	return out, next
}

// samplePID reads one process using a worker-local scratch buffer. ok is false
// when the PID exited mid-scan.
func (c *Collector) samplePID(pid uint32, now time.Time, buf *[]byte) (proc *models.Process, stat prevStat, deniedIO, ok bool) {
	cached, hasCached := c.static[pid]
	var base string
	if hasCached {
		base = cached.base
	} else {
		base = c.procRoot + "/" + strconv.FormatUint(uint64(pid), 10)
	}
	b, err := fsutil.ReadInto(base+"/stat", *buf)
	if err != nil {
		return nil, prevStat{}, false, false
	}
	if cap(b) > cap(*buf) {
		*buf = b[:cap(b)]
	}
	si, parsed := parseStat(b)
	if !parsed {
		return nil, prevStat{}, false, false
	}
	p := &models.Process{
		PID:        pid,
		Parent:     si.ppid,
		Name:       si.comm,
		State:      si.state,
		StartTicks: si.starttime,
	}
	if hasCached && cached.startTicks == si.starttime && cached.comm == si.comm {
		p.Cmd, p.Exe, p.TaskCount = cached.cmd, cached.exe, cached.tasks
	} else {
		p.Cmd = readCmdlineInto(base, buf)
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
		stt := readStatusInto(base, c.pageSize, buf)
		share := c.share.share[pid]
		if share < 1 {
			share = 1
		}
		st.mem = stt.rssAnon + stt.rssShmem + uint64(float64(stt.rssFile)/share)
		st.swap = stt.vmSwap
		if seen && prev.ioDenied {
			// Permission on /proc/<pid>/io is owned by the same process until
			// PID reuse (startTicks change), so skip retrying open(2) while
			// preserving the warning count.
			st.ioDenied = true
			deniedIO = true
		} else {
			io, ioErr := readIOInto(base, buf)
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
				if ioErr != nil && os.IsPermission(ioErr) {
					st.ioDenied = true
					deniedIO = true
				}
			}
		}
	} else {
		st.mem, st.swap, st.diskBps = prev.mem, prev.swap, prev.diskBps
		st.readBytes, st.writeBytes, st.ioAt, st.ioDenied = prev.readBytes, prev.writeBytes, prev.ioAt, prev.ioDenied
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
	return p, st, deniedIO, true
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
	pctCap := float64(c.ncpu) * 100
	if pctCap <= 0 {
		pctCap = 100
	}
	if pct > pctCap {
		pct = pctCap
	}
	if c.cpuScale == "machine" && c.ncpu > 0 {
		pct /= float64(c.ncpu)
	}
	return pct
}

// updateStatic updates c.static in place, preserving cached base paths for
// live PIDs and pruning PIDs that exited.
func (c *Collector) updateStatic(procs map[uint32]*models.Process) {
	for pid := range c.static {
		if _, alive := procs[pid]; !alive {
			delete(c.static, pid)
		}
	}
	for pid, p := range procs {
		if cur, ok := c.static[pid]; ok {
			if cur.startTicks == p.StartTicks && cur.comm == p.Name {
				continue
			}
			c.static[pid] = procStatic{
				startTicks: p.StartTicks,
				comm:       p.Name,
				cmd:        p.Cmd,
				exe:        p.Exe,
				tasks:      p.TaskCount,
				base:       cur.base,
			}
			continue
		}
		c.static[pid] = procStatic{
			startTicks: p.StartTicks,
			comm:       p.Name,
			cmd:        p.Cmd,
			exe:        p.Exe,
			tasks:      p.TaskCount,
			base:       c.procRoot + "/" + strconv.FormatUint(uint64(pid), 10),
		}
	}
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
			slices.Sort(p.Children)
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
	slices.Sort(out)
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
		n := max(runtime.NumCPU(), 1)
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

func readCmdlineInto(base string, buf *[]byte) []string {
	b, err := fsutil.ReadInto(base+"/cmdline", *buf)
	if err != nil || len(b) == 0 {
		return nil
	}
	if cap(b) > cap(*buf) {
		*buf = b[:cap(b)]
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

// readStatusInto falls back to statm when status is unreadable (spec 1.10).
func readStatusInto(base string, pageSize uint64, buf *[]byte) statusInfo {
	b, err := fsutil.ReadInto(base+"/status", *buf)
	if err == nil {
		if cap(b) > cap(*buf) {
			*buf = b[:cap(b)]
		}
		return parseStatus(b)
	}
	st, err := fsutil.ReadInto(base+"/statm", *buf)
	if err != nil {
		return statusInfo{}
	}
	if cap(st) > cap(*buf) {
		*buf = st[:cap(st)]
	}
	return statusInfo{rssAnon: parseStatm(st, pageSize)}
}

func readIOInto(base string, buf *[]byte) (ioInfo, error) {
	b, err := fsutil.ReadInto(base+"/io", *buf)
	if err != nil {
		return ioInfo{}, err
	}
	if cap(b) > cap(*buf) {
		*buf = b[:cap(b)]
	}
	return parseIO(b), nil
}
