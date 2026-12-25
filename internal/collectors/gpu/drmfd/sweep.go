package drmfd

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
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
	proc = strings.TrimSuffix(proc, "/")
	if proc == "" {
		proc = "/"
	}
	w := o.Workers
	if w <= 0 {
		w = min(runtime.GOMAXPROCS(0), 4)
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

// EACCESCount reports how many PIDs refused /proc/<pid>/fd in the last sweep,
// used to populate GPUSnapshot.AttributionLimited.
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
func (s *Sweeper) Sweep(ctx context.Context, _ time.Time) ([]Item, error) {
	s.sweeps++
	full := s.sweeps == 1 || s.RescanIdle <= 1 || s.sweeps%s.RescanIdle == 0

	var pids []uint32
	if full {
		var err error
		pids, err = s.pids()
		if err != nil {
			return nil, err
		}
	} else {
		// Between full rescans only PIDs known to hold DRM fds are scanned,
		// skipping os.ReadDir(/proc) and the non-DRM PIDs completely.
		pids = make([]uint32, 0, len(s.hadDRM))
		for pid := range s.hadDRM {
			pids = append(pids, pid)
		}
		slices.Sort(pids)
	}

	var out []Item
	had := make(map[uint32]bool, len(s.hadDRM))
	var denied map[uint32]bool
	reasons := map[string]int{}
	nEACC := 0
	if !full {
		denied = s.denied
		nEACC = len(s.denied)
	} else {
		denied = make(map[uint32]bool, len(s.denied))
	}

	if len(pids) > 0 {
		workers := max(min(s.Workers, len(pids)), 1)
		results := make([]sweepResult, workers)
		var wg sync.WaitGroup
		for w := range workers {
			lo := w * len(pids) / workers
			hi := (w + 1) * len(pids) / workers
			wg.Add(1)
			go func(w int, shard []uint32) {
				defer wg.Done()
				results[w] = s.sweepShard(ctx, shard)
			}(w, pids[lo:hi])
		}
		wg.Wait()

		for _, r := range results {
			out = append(out, r.items...)
			maps.Copy(had, r.had)
			if full {
				maps.Copy(denied, r.denied)
				nEACC += r.nEACC
			}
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
	}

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
	slices.Sort(out)
	return out, nil
}

// sweepShard walks one slice of PIDs. Both maps are per-shard and merged by the
// caller, so no locking is needed here.
func (s *Sweeper) sweepShard(ctx context.Context, pids []uint32) sweepResult {
	res := sweepResult{had: map[uint32]bool{}, denied: map[uint32]bool{}}
	buf := make([]byte, 8192)
	for _, pid := range pids {
		if ctx.Err() != nil {
			return res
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
	pidBase := s.ProcRoot + "/" + strconv.FormatUint(uint64(pid), 10)
	fdDir := pidBase + "/fd"
	ents, err := os.ReadDir(fdDir)
	if err != nil {
		return nil, err
	}
	var out []Item
	infoPrefix := pidBase + "/fdinfo/"
	for _, e := range ents {
		name := e.Name()
		linkPath := fdDir + "/" + name
		target, err := os.Readlink(linkPath)
		if err != nil || !strings.HasPrefix(target, "/dev/") {
			continue // sockets, pipes, anon inodes: never stat them
		}
		st, err := s.stat(linkPath)
		if err != nil {
			continue
		}
		if !isDRMChar(st) {
			continue
		}
		rec, ok := s.readFdinfo(infoPrefix+name, buf)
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

func (s *Sweeper) readFdinfo(path string, buf []byte) (Record, bool) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		return Record{}, false
	}
	defer func() { _ = unix.Close(fd) }()

	total := 0
	for total < len(buf) {
		n, rerr := unix.Read(fd, buf[total:])
		if rerr == unix.EINTR {
			continue
		}
		if rerr != nil {
			if total == 0 {
				return Record{}, false
			}
			s.noteWarning(fmt.Sprintf("fdinfo read: %v", pathErrReason(rerr)))
			return Parse(buf[:total])
		}
		if n == 0 {
			if total == 0 {
				return Record{}, false
			}
			return Parse(buf[:total])
		}
		total += n
	}

	// The 8 KiB scratch buffer filled up: continue reading up to fdinfoLimit.
	full := make([]byte, total, min(total*2, fdinfoLimit))
	copy(full, buf[:total])
	var chunk [8192]byte
	for len(full) < fdinfoLimit {
		rem := fdinfoLimit - len(full)
		dst := chunk[:]
		if rem < len(dst) {
			dst = dst[:rem]
		}
		n, rerr := unix.Read(fd, dst)
		if rerr == unix.EINTR {
			continue
		}
		if rerr != nil {
			s.noteWarning(fmt.Sprintf("fdinfo read: %v", pathErrReason(rerr)))
			break
		}
		if n == 0 {
			break
		}
		full = append(full, dst[:n]...)
	}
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
		return major(sys.Rdev) == 226
	}
	return false
}

func major(rdev uint64) uint32 {
	return uint32((rdev >> 8) & 0xfff)
}

func pathErrReason(err error) string {
	pe := &os.PathError{}
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
}
