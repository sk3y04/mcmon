package drmfd

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Item is one parsed DRM fdinfo record attributed to a PID. The sweep produces
// raw data only; every counter computation lives in Tracker.
type Item struct {
	PID uint32
	Rec Record
}

// SweeperOptions configures the /proc walk.
type SweeperOptions struct {
	ProcRoot   string
	Workers    int
	RescanIdle int
}

// Sweeper walks /proc/<pid>/fd once per cycle for all DRM devices. It is safe
// to call Sweep from one goroutine at a time (the registry does).
type Sweeper struct {
	ProcRoot   string
	Workers    int
	RescanIdle int

	// Stat overrides os.Stat so tests can present synthetic char devices.
	Stat func(name string) (os.FileInfo, error)

	mu       sync.Mutex
	warnings []string
	eacces   int
	hadDRM   map[uint32]bool
	denied   map[uint32]bool
	sweeps   int
}

// NewSweeper returns a sweeper with the spec defaults.
func NewSweeper(o SweeperOptions) *Sweeper {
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
	ri := o.RescanIdle
	if ri <= 0 {
		ri = 3
	}
	return &Sweeper{
		ProcRoot: proc, Workers: w, RescanIdle: ri,
		hadDRM: map[uint32]bool{}, denied: map[uint32]bool{},
	}
}

// Warnings returns and clears the accumulated non-fatal issues.
func (s *Sweeper) Warnings() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.warnings
	s.warnings = nil
	return w
}

// EACCESCount reports how many PIDs refused /proc/<pid>/fd in the last sweep.
// The TUI uses it for the "GPU attribution limited to current user" banner.
func (s *Sweeper) EACCESCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.eacces
}

type sweepResult struct {
	items  []Item
	had    map[uint32]bool
	denied map[uint32]bool
	nEACC  int
	warns  []string
}

// Sweep implements the walk of spec 1.6.1.
func (s *Sweeper) Sweep(ctx context.Context, now time.Time) ([]Item, error) {
	pids, err := s.pids()
	if err != nil {
		return nil, err
	}
	s.sweeps++
	full := s.sweeps == 1 || s.RescanIdle <= 1 || s.sweeps%s.RescanIdle == 0

	// Split the PID list into contiguous shards, one per worker.
	workers := s.Workers
	if workers > len(pids) {
		workers = len(pids)
	}
	if workers < 1 {
		workers = 1
	}
	results := make([]sweepResult, workers)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		lo := w * len(pids) / workers
		hi := (w + 1) * len(pids) / workers
		wg.Add(1)
		go func(w int, shard []uint32) {
			defer wg.Done()
			results[w] = s.sweepShard(ctx, shard, full)
		}(w, pids[lo:hi])
	}
	wg.Wait()

	var out []Item
	had := make(map[uint32]bool, len(pids))
	denied := make(map[uint32]bool, len(pids))
	reasons := map[string]int{}
	nEACC := 0
	for _, r := range results {
		out = append(out, r.items...)
		for p, v := range r.had {
			had[p] = v
		}
		for p, v := range r.denied {
			denied[p] = v
		}
		nEACC += r.nEACC
		for _, w := range r.warns {
			reasons[w]++
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].PID != out[j].PID {
			return out[i].PID < out[j].PID
		}
		return out[i].Rec.ClientID < out[j].Rec.ClientID
	})

	s.mu.Lock()
	s.hadDRM, s.denied, s.eacces = had, denied, nEACC
	if nEACC > 0 {
		s.warnings = append(s.warnings, fmt.Sprintf("drmfd: %d pids unreadable (EACCES) on fd/", nEACC))
	}
	for r, n := range reasons {
		s.warnings = append(s.warnings, fmt.Sprintf("drmfd: %d %s", n, r))
	}
	s.mu.Unlock()
	return out, nil
}

func (s *Sweeper) pids() ([]uint32, error) {
	ents, err := os.ReadDir(s.ProcRoot)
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

// sweepShard walks one slice of PIDs. Both maps are per-shard and merged by the
// caller, so no locking is needed here.
func (s *Sweeper) sweepShard(ctx context.Context, pids []uint32, full bool) sweepResult {
	res := sweepResult{had: map[uint32]bool{}, denied: map[uint32]bool{}}
	buf := make([]byte, 8192) // first chunk; readFdinfo continues past it
	for _, pid := range pids {
		if ctx.Err() != nil {
			return res
		}
		s.mu.Lock()
		prevDenied, wasDenied := s.denied[pid]
		hadBefore := s.hadDRM[pid]
		s.mu.Unlock()
		if wasDenied && !full {
			// Verdict cached between full rescans; still counted for the
			// banner so the UI keeps telling the truth. Full rescans retry
			// the PID so a REUSED pid number (new owner, readable fds) is
			// not skipped forever on the old owner's EACCES.
			res.denied[pid] = prevDenied
			res.nEACC++
			continue
		}
		// Idle PIDs (no DRM fd last sweep) are rescanned only every Nth sweep.
		if !full && !hadBefore {
			continue
		}
		items, err := s.scanPID(pid, buf)
		if err != nil {
			if os.IsPermission(err) {
				res.denied[pid] = true
				res.nEACC++
			} else if !os.IsNotExist(err) {
				res.warns = append(res.warns, fmt.Sprintf("fd readdir failed: %v", pathErrReason(err)))
			}
			continue
		}
		if len(items) > 0 {
			res.had[pid] = true
		}
		res.items = append(res.items, items...)
	}
	return res
}

// scanPID returns the DRM fdinfo records of one process.
func (s *Sweeper) scanPID(pid uint32, buf []byte) ([]Item, error) {
	fdDir := filepath.Join(s.ProcRoot, strconv.FormatUint(uint64(pid), 10), "fd")
	ents, err := os.ReadDir(fdDir)
	if err != nil {
		return nil, err
	}
	var out []Item
	for _, e := range ents {
		target, err := os.Readlink(filepath.Join(fdDir, e.Name()))
		if err != nil || !strings.HasPrefix(target, "/dev/") {
			continue // sockets, pipes, anon inodes: never stat them
		}
		st, err := s.stat(filepath.Join(fdDir, e.Name()))
		if err != nil {
			continue
		}
		if !isDRMChar(st) {
			continue
		}
		rec, ok := s.readFdinfo(pid, e.Name(), buf)
		if !ok {
			continue
		}
		out = append(out, Item{PID: pid, Rec: rec})
	}
	return out, nil
}

func (s *Sweeper) stat(name string) (os.FileInfo, error) {
	if s.Stat != nil {
		return s.Stat(name)
	}
	return os.Stat(name)
}

// fdinfoLimit bounds one fdinfo read. A client with many engine keys can exceed
// 8 KiB, and a short read used to drop everything past the buffer.
const fdinfoLimit = 64 << 10

func (s *Sweeper) readFdinfo(pid uint32, fd string, buf []byte) (Record, bool) {
	f, err := os.Open(filepath.Join(s.ProcRoot, strconv.FormatUint(uint64(pid), 10), "fdinfo", fd))
	if err != nil {
		return Record{}, false
	}
	defer f.Close()
	n, err := f.Read(buf)
	if n <= 0 {
		return Record{}, false
	}
	if err == io.EOF || err == nil && n < len(buf) {
		return Parse(buf[:n])
	}
	// The buffer filled up: read the rest instead of truncating the record.
	rest, rerr := io.ReadAll(io.LimitReader(f, fdinfoLimit))
	if rerr != nil {
		s.noteWarning(fmt.Sprintf("fdinfo read: %v", pathErrReason(rerr)))
	}
	full := make([]byte, 0, n+len(rest))
	full = append(full, buf[:n]...)
	full = append(full, rest...)
	if len(full) >= fdinfoLimit {
		s.noteWarning("fdinfo larger than 64 KiB, truncated")
	}
	return Parse(full)
}

// noteWarning records a warning for the next Warnings() call.
func (s *Sweeper) noteWarning(msg string) {
	s.mu.Lock()
	s.warnings = append(s.warnings, "drmfd: "+msg)
	s.mu.Unlock()
}

// isDRMChar reports whether st is a character device with DRM's major (226).
func isDRMChar(st os.FileInfo) bool {
	if st == nil || st.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	if sys, ok := st.Sys().(*syscall.Stat_t); ok {
		return major(uint64(sys.Rdev)) == 226
	}
	return false
}

func major(rdev uint64) uint32 {
	return uint32((rdev >> 8) & 0xfff)
}

func pathErrReason(err error) string {
	if pe, ok := err.(*os.PathError); ok {
		return pe.Err.Error()
	}
	return err.Error()
}
