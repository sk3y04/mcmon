package intel

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestPMUDirName(t *testing.T) {
	cases := map[string]string{
		"0000:43:00.0": "xe_0000_43_00.0",
		"0000:63:00.0": "xe_0000_63_00.0",
		"0000:00:02.0": "xe_0000_00_02.0",
	}
	for pdev, want := range cases {
		if got := pmuDirName(pdev); got != want {
			t.Errorf("pmuDirName(%q) = %q, want %q", pdev, got, want)
		}
	}
}

func TestParseEventCode(t *testing.T) {
	for _, s := range []string{"event=0x02", "event=0x2", "0x03", "event=0x03\n"} {
		if _, ok := parseEventCode(s); !ok {
			t.Errorf("parseEventCode(%q) failed", s)
		}
	}
	if v, _ := parseEventCode("event=0x02"); v != 2 {
		t.Errorf("event=0x02 -> %d, want 2", v)
	}
	if _, ok := parseEventCode("bogus"); ok {
		t.Error("parseEventCode(bogus) should fail")
	}
}

func TestDiscoverGTs(t *testing.T) {
	dev := t.TempDir()
	for _, g := range []string{"tile0/gt0", "tile0/gt1", "tile1/gt2"} {
		if err := os.MkdirAll(filepath.Join(dev, g), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	got := discoverGTs(dev)
	if len(got) != 3 || got[0] != 0 || got[1] != 1 || got[2] != 2 {
		t.Fatalf("discoverGTs = %v, want [0 1 2]", got)
	}
	// Unreadable / empty layout falls back to GT0.
	if g := discoverGTs(t.TempDir()); len(g) != 1 || g[0] != 0 {
		t.Fatalf("empty discoverGTs = %v, want [0]", g)
	}
}

// fakePMUSysfs writes a minimal xe PMU tree under a temp sysRoot for 0000:43:00.0.
func fakePMUSysfs(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "bus", "event_source", "devices", pmuDirName("0000:43:00.0"))
	if err := os.MkdirAll(filepath.Join(dir, "events"), 0o755); err != nil {
		t.Fatal(err)
	}
	for rel, body := range map[string]string{
		"type":                       "22\n",
		"events/engine-active-ticks": "event=0x02\n",
		"events/engine-total-ticks":  "event=0x03\n",
	} {
		parts := append([]string{dir}, strings.Split(rel, "/")...)
		if err := os.WriteFile(filepath.Join(parts...), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// mockPerf installs a perf mock: open hands out sequential fds starting at 100
// and records the attrs; read replays a per-fd counter sequence. It returns the
// recorded attrs and a restore func.
func mockPerf(t *testing.T, seqs map[int][]uint64) (recorded *[]unix.PerfEventAttr, restore func()) {
	t.Helper()
	orig := perf
	var attrs []unix.PerfEventAttr
	nextFD := 100
	idx := map[int]int{}
	perf = perfAPI{
		open: func(a *unix.PerfEventAttr, _, _, _, _ int) (int, error) {
			attrs = append(attrs, *a)
			fd := nextFD
			nextFD++
			return fd, nil
		},
		read: func(fd int, b []byte) (int, error) {
			s := seqs[fd]
			i := idx[fd]
			idx[fd]++
			if i >= len(s) {
				return 0, fmt.Errorf("counter sequence exhausted for fd %d", fd)
			}
			binary.NativeEndian.PutUint64(b, s[i])
			return 8, nil
		},
		close: func(int) error { return nil },
	}
	return &attrs, func() { perf = orig }
}

func TestPMUBusyDelta(t *testing.T) {
	const pdev = "0000:43:00.0"
	root := fakePMUSysfs(t)
	devDir := t.TempDir() // no tile/gt layout -> single GT0
	// fds: 100 rcs-active, 101 rcs-total, 102 ccs-active, 103 ccs-total.
	// rcs: Δ500/Δ1000 = 50%; ccs: Δ200/Δ1000 = 20%; sum = 70%.
	seqs := map[int][]uint64{
		100: {1000, 1500},
		101: {10000, 11000},
		102: {2000, 2200},
		103: {10000, 11000},
	}
	attrs, restore := mockPerf(t, seqs)
	defer restore()

	var p pmuState
	first, warn := p.busy(pdev, root, devDir)
	if first.OK || warn != "" {
		t.Fatalf("first sample should prime to None without warning, got %+v warn=%q", first, warn)
	}
	second, warn := p.busy(pdev, root, devDir)
	if !second.OK || second.V != 70 {
		t.Fatalf("second sample busy = %+v, want 70 (warn=%q)", second, warn)
	}
	// config encoding: event code | engine_class<<20 | gt<<60 (gt0), type 22.
	wantCfg := []uint64{0x02, 0x03, 0x02 | (4 << 20), 0x03 | (4 << 20)}
	if len(*attrs) != 4 {
		t.Fatalf("expected 4 perf opens, got %d", len(*attrs))
	}
	for i, a := range *attrs {
		if a.Type != 22 || a.Config != wantCfg[i] {
			t.Errorf("open[%d] type=%d config=%d, want type=22 config=%d", i, a.Type, a.Config, wantCfg[i])
		}
	}
}

func TestPMUBusyDualGT(t *testing.T) {
	const pdev = "0000:43:00.0"
	root := fakePMUSysfs(t)
	devDir := t.TempDir()
	for _, g := range []string{"tile0/gt0", "tile0/gt1"} {
		if err := os.MkdirAll(filepath.Join(devDir, g), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// 2 GTs x 2 classes = 8 fds, opened gt0(rcs,ccs) then gt1(rcs,ccs):
	// 100/101 gt0-rcs, 102/103 gt0-ccs, 104/105 gt1-rcs, 106/107 gt1-ccs.
	// rcs aggregated: Δ(500+500)/Δ(1000+1000) = 50%; ccs: 0%; sum = 50%.
	seqs := map[int][]uint64{
		100: {1000, 1500}, 101: {10000, 11000},
		102: {0, 0}, 103: {0, 1000},
		104: {2000, 2500}, 105: {20000, 21000},
		106: {0, 0}, 107: {0, 1000},
	}
	attrs, restore := mockPerf(t, seqs)
	defer restore()
	var p pmuState
	p.busy(pdev, root, devDir) // prime
	got, _ := p.busy(pdev, root, devDir)
	if !got.OK || got.V != 50 {
		t.Fatalf("dual-GT busy = %+v, want 50", got)
	}
	if len(*attrs) != 8 {
		t.Fatalf("expected 8 perf opens for 2 GTs x 2 classes, got %d", len(*attrs))
	}
	// gt1 renders carry gt<<60 in config.
	if (*attrs)[4].Config != 0x02|(1<<60) {
		t.Errorf("gt1 rcs-active config = %#x, want gt1 bit set", (*attrs)[4].Config)
	}
}

func TestPMUBusyClamped(t *testing.T) {
	const pdev = "0000:43:00.0"
	root := fakePMUSysfs(t)
	devDir := t.TempDir()
	// rcs 80% + ccs 70% = 150% -> clamped to 100.
	seqs := map[int][]uint64{
		100: {0, 800}, 101: {0, 1000},
		102: {0, 700}, 103: {0, 1000},
	}
	_, restore := mockPerf(t, seqs)
	defer restore()
	var p pmuState
	p.busy(pdev, root, devDir)
	got, _ := p.busy(pdev, root, devDir)
	if !got.OK || got.V != 100 {
		t.Fatalf("busy = %+v, want clamped 100", got)
	}
}

func TestPMUBusyPermissionDenied(t *testing.T) {
	const pdev = "0000:43:00.0"
	root := fakePMUSysfs(t)
	devDir := t.TempDir()
	orig := perf
	perf = perfAPI{
		open:  func(*unix.PerfEventAttr, int, int, int, int) (int, error) { return -1, unix.EACCES },
		read:  func(int, []byte) (int, error) { return 0, unix.EACCES },
		close: func(int) error { return nil },
	}
	defer func() { perf = orig }()

	var p pmuState
	got, warn := p.busy(pdev, root, devDir)
	if got.OK {
		t.Fatalf("denied PMU should yield None, got %+v", got)
	}
	if warn == "" || !strings.Contains(warn, "CAP_PERFMON") {
		t.Fatalf("expected a CAP_PERFMON warning, got %q", warn)
	}
	// The warning is one-shot; subsequent calls stay silent and unavailable.
	got2, warn2 := p.busy(pdev, root, devDir)
	if got2.OK || warn2 != "" {
		t.Fatalf("second call should be None and silent, got %+v warn=%q", got2, warn2)
	}
}

func TestPMUBusyNoPMUSilent(t *testing.T) {
	orig := perf
	defer func() { perf = orig }()
	var p pmuState
	// Empty sysRoot: no PMU directory -> unavailable, no warning.
	got, warn := p.busy("0000:43:00.0", t.TempDir(), t.TempDir())
	if got.OK || warn != "" {
		t.Fatalf("missing PMU should be None and silent, got %+v warn=%q", got, warn)
	}
}

func TestPMUBusyCounterRegressionRebases(t *testing.T) {
	const pdev = "0000:43:00.0"
	root := fakePMUSysfs(t)
	devDir := t.TempDir()
	// rcs total regresses on the second sample (10000 -> 9000): skip, rebase;
	// third sample resumes normally.
	seqs := map[int][]uint64{
		100: {1000, 1500, 1600},
		101: {10000, 9000, 9500},
		102: {0, 0, 0}, 103: {0, 0, 0},
	}
	_, restore := mockPerf(t, seqs)
	defer restore()
	var p pmuState
	p.busy(pdev, root, devDir) // prime
	mid, _ := p.busy(pdev, root, devDir)
	if mid.OK {
		t.Fatalf("regressing total should yield None, got %+v", mid)
	}
	// ccs total stays 0 (t<=pt) so only rcs contributes: Δ100/Δ500 = 20%.
	last, _ := p.busy(pdev, root, devDir)
	if !last.OK || last.V != 20 {
		t.Fatalf("after rebase busy = %+v, want 20", last)
	}
}
