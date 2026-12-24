package intel

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/sk3y04/mcmon/internal/models"
)

// xe exposes no sysfs busy counter, so device utilisation comes from the xe PMU
// (perf_event_open): engine-active-ticks / engine-total-ticks give
// busy% = Δactive*100/Δtotal in the GPU clock domain, the same ratio the DRM
// fdinfo cycle counters use. Reading the PMU needs CAP_PERFMON (or
// perf_event_paranoid <= 1); without it the reader stays unavailable and the
// collector falls back to the per-process fdinfo sum (spec §1.5.4). This is the
// device-level counter the v1 spec deferred; it reports true device busy even
// for workloads owned by other users, which fdinfo attribution cannot see.

// perfAPI abstracts the perf syscalls so tests can inject failures and counter
// sequences without privilege.
type perfAPI struct {
	open  func(*unix.PerfEventAttr, int, int, int, int) (int, error)
	read  func(int, []byte) (int, error)
	close func(int) error
}

var perf = perfAPI{open: unix.PerfEventOpen, read: unix.Read, close: unix.Close}

// Engine classes summed for the headline utilisation, matching MapXe's
// GPUPct = rcs + ccs (render + compute). COPY/VIDEO classes are not part of the
// "GPU busy" figure.
var pmuClasses = []uint32{0, 4} // DRM_ENGINE_CLASS_RENDER, DRM_ENGINE_CLASS_COMPUTE

// pmuDirName maps a PCI address to the xe PMU directory name: the colons become
// underscores, the function dot is kept (xe_0000:43:00.0 -> xe_0000_43_00.0).
func pmuDirName(pdev string) string {
	return "xe_" + strings.ReplaceAll(strings.ToLower(pdev), ":", "_")
}

// parseEventCode reads a PMU event alias value such as "event=0x02".
func parseEventCode(s string) (uint64, bool) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "event=")
	v, err := strconv.ParseUint(s, 0, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

func readEventCode(path string) (uint64, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	return parseEventCode(string(b))
}

// discoverGTs lists the GT indices a device exposes (tile*/gt* in sysfs). A
// dual-GT part (e.g. Arc Pro B60: gt0 + gt1) must aggregate both, or busy is
// undercounted. Falls back to {0} when the layout is unreadable.
func discoverGTs(devDir string) []uint32 {
	seen := map[uint32]bool{}
	matches, _ := filepath.Glob(filepath.Join(devDir, "tile*", "gt*"))
	for _, m := range matches {
		base := filepath.Base(m) // "gtN"
		n, err := strconv.ParseUint(strings.TrimPrefix(base, "gt"), 10, 32)
		if err == nil {
			seen[uint32(n)] = true
		}
	}
	if len(seen) == 0 {
		return []uint32{0}
	}
	gts := make([]uint32, 0, len(seen))
	for g := range seen {
		gts = append(gts, g)
	}
	slices.Sort(gts)
	return gts
}

// pmuEngine holds one (GT, engine class) active/total counter pair + baseline.
type pmuEngine struct {
	gt, class           uint32
	activeFd, totalFd   int
	lastActive, lastTot uint64
	primed              bool
}

// pmuState is the per-device PMU reader. fds stay open across samples; each
// sample diffs the cumulative counters against the previous one.
type pmuState struct {
	engines     []*pmuEngine
	opened      bool
	unavailable bool
	warn        string // one-shot message, consumed by the collector
}

func isPermErr(err error) bool {
	return errors.Is(err, unix.EACCES) || errors.Is(err, unix.EPERM)
}

// openPerfEvent opens one device-wide PMU counter (pid=-1, cpu=0). Per the xe
// PMU format: engine class in config bits 20-27, GT index in bits 60-63.
func openPerfEvent(typ uint32, code uint64, class, gt uint32) (int, error) {
	attr := unix.PerfEventAttr{
		Type:   typ,
		Size:   uint32(unsafe.Sizeof(unix.PerfEventAttr{})),
		Config: code | (uint64(class) << 20) | (uint64(gt) << 60),
	}
	return perf.open(&attr, -1, 0, -1, 0)
}

// open discovers the PMU and opens a counter pair per (GT, engine class). A
// missing PMU is silent (e.g. a kernel without xe PMU support); a permission
// denial on the first counter sets a one-shot warning to grant CAP_PERFMON.
// Later counters that fail (an absent compute engine or GT) are skipped.
func (p *pmuState) open(pdev, sysRoot, devDir string) {
	dir := filepath.Join(sysRoot, "bus", "event_source", "devices", pmuDirName(pdev))
	tb, err := os.ReadFile(filepath.Join(dir, "type"))
	if err != nil {
		p.unavailable = true
		return
	}
	typ, err := strconv.ParseUint(strings.TrimSpace(string(tb)), 10, 32)
	if err != nil {
		p.unavailable = true
		return
	}
	activeCode, okA := readEventCode(filepath.Join(dir, "events", "engine-active-ticks"))
	totalCode, okT := readEventCode(filepath.Join(dir, "events", "engine-total-ticks"))
	if !okA || !okT {
		p.unavailable = true
		return
	}
	first := true
	for _, gt := range discoverGTs(devDir) {
		for _, class := range pmuClasses {
			afd, err := openPerfEvent(uint32(typ), activeCode, class, gt)
			if err != nil {
				if first {
					p.unavailable = true
					if isPermErr(err) {
						p.warn = fmt.Sprintf("%s: xe PMU busy counter needs CAP_PERFMON (perf_event_open: %v); utilisation falls back to the per-process sum", pdev, err)
					}
					return
				}
				continue
			}
			tfd, err := openPerfEvent(uint32(typ), totalCode, class, gt)
			if err != nil {
				_ = perf.close(afd)
				if first {
					p.unavailable = true
					if isPermErr(err) {
						p.warn = fmt.Sprintf("%s: xe PMU busy counter needs CAP_PERFMON (perf_event_open: %v); utilisation falls back to the per-process sum", pdev, err)
					}
					return
				}
				continue
			}
			p.engines = append(p.engines, &pmuEngine{gt: gt, class: class, activeFd: afd, totalFd: tfd})
			first = false
		}
	}
	if len(p.engines) == 0 {
		p.unavailable = true
	}
}

func readCounter(fd int) (uint64, bool) {
	var b [8]byte
	n, err := perf.read(fd, b[:])
	if err != nil || n != 8 {
		return 0, false
	}
	return binary.NativeEndian.Uint64(b[:]), true
}

func clampPct(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

// busy returns the device busy% summed over the render+compute engines, with
// each class's active/total ticks aggregated across all GTs, or None on the
// first sample / when unavailable. warn is a one-shot message for the collector
// to surface (empty once consumed or when silently unavailable).
func (p *pmuState) busy(pdev, sysRoot, devDir string) (pct models.Opt[float64], warn string) {
	if p.unavailable {
		return models.None[float64](), ""
	}
	if !p.opened {
		p.open(pdev, sysRoot, devDir)
		p.opened = true
		if p.unavailable {
			w := p.warn
			p.warn = ""
			return models.None[float64](), w
		}
	}
	// Aggregate Δactive and Δtotal per engine class across GTs, so a dual-GT
	// part contributes both tiles rather than only GT0.
	type acc struct {
		dA, dT uint64
		ok     bool
	}
	perClass := map[uint32]*acc{}
	readFailed := false
	for _, e := range p.engines {
		a, aok := readCounter(e.activeFd)
		t, tok := readCounter(e.totalFd)
		if !aok || !tok {
			// A GPU reset / driver wedge can invalidate a perf fd. Drop the
			// whole reader and re-open it on the next sample rather than keep
			// reading dead counters (which would pin utilisation at 0).
			readFailed = true
			break
		}
		if !e.primed {
			e.lastActive, e.lastTot, e.primed = a, t, true
			continue
		}
		pa, pt := e.lastActive, e.lastTot
		e.lastActive, e.lastTot = a, t
		if a < pa || t <= pt { // counter regression / zero interval: rebase
			continue
		}
		c := perClass[e.class]
		if c == nil {
			c = &acc{}
			perClass[e.class] = c
		}
		c.dA += a - pa
		c.dT += t - pt
		c.ok = true
	}
	if readFailed {
		p.close()
		return models.None[float64](), ""
	}
	var sum float64
	found := false
	for _, class := range pmuClasses {
		c := perClass[class]
		if c == nil || !c.ok || c.dT == 0 {
			continue
		}
		sum += clampPct(float64(c.dA) * 100 / float64(c.dT))
		found = true
	}
	if !found {
		return models.None[float64](), ""
	}
	return models.Some(clampPct(sum)), ""
}

// close releases the PMU fds (called on collector teardown / re-discovery).
func (p *pmuState) close() {
	for _, e := range p.engines {
		_ = perf.close(e.activeFd)
		_ = perf.close(e.totalFd)
	}
	p.engines = nil
	p.opened = false
}
