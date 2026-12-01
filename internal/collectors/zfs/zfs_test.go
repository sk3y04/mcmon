package zfs

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/example/mcmon/internal/models"
)

// statusFixture is a realistic `zpool status -P` document: a raidz2 of eight
// by-id leaves plus a two-way nvme mirror. Paths are not resolved here; the
// parser test only reads structure.
const statusFixture = `  pool: tank
 state: ONLINE
status: Some supported features are not enabled on the pool.
action: Enable all features using 'zpool upgrade'.
config:

	NAME                                            STATE     READ WRITE CKSUM
	tank                                            ONLINE       0     0     0
	  raidz2-0                                      ONLINE       0     0     0
	    /dev/disk/by-id/ata-MB3000GCWDB_Z1Y2B264-part1  ONLINE       0     0     0
	    /dev/disk/by-id/ata-ST33000651NS_Z297B36J-part1 ONLINE       0     0     0
	    /dev/disk/by-id/ata-ST33000651NS_Z295VNA1-part1 ONLINE       0     0     0
	    /dev/disk/by-id/ata-MB3000GCWDB_Z1Z5T2F3-part1  ONLINE       0     0     0
	    /dev/disk/by-id/ata-ST33000651NS_Z295Y11P-part1 ONLINE       0     0     0
	    /dev/disk/by-id/ata-MB3000GCWDB_Z1Y2B2BR-part1  ONLINE       0     0     0
	    /dev/disk/by-id/ata-SEAGATE_Z295HVQY-part1      ONLINE       0     0     0
	    /dev/disk/by-id/ata-SEAGATE_Z2955SWM-part1      ONLINE       0     0     0

errors: No known data errors
  pool: fast
 state: ONLINE
config:

	NAME                      STATE     READ WRITE CKSUM
	fast                      ONLINE       0     0     0
	  mirror-0                ONLINE       0     0     0
	    /dev/nvme0n1p1        ONLINE       0     0     0
	    /dev/nvme1n1p1        ONLINE       0     0     0

errors: No known data errors
`

func TestParseZpoolStatus(t *testing.T) {
	pools := parseZpoolStatus(statusFixture)
	if len(pools) != 2 {
		t.Fatalf("parsed %d pools, want 2: %+v", len(pools), pools)
	}
	tank := pools[0]
	if tank.name != "tank" || tank.state != "ONLINE" || tank.layout != "raidz2" {
		t.Fatalf("tank = %+v", tank)
	}
	if len(tank.leaves) != 8 {
		t.Fatalf("tank has %d leaves, want 8", len(tank.leaves))
	}
	for _, l := range tank.leaves {
		if !strings.HasPrefix(l, "/dev/disk/by-id/") {
			t.Fatalf("leaf %q is not a full path", l)
		}
	}
	fast := pools[1]
	if fast.name != "fast" || fast.layout != "mirror" || len(fast.leaves) != 2 {
		t.Fatalf("fast = %+v", fast)
	}
}

func TestStripPartition(t *testing.T) {
	cases := map[string]string{
		"sda1":      "sda",
		"sdj12":     "sdj",
		"nvme0n1p1": "nvme0n1",
		"nvme1n1p3": "nvme1n1",
		"mmcblk0p1": "mmcblk0",
		"vda1":      "vda",
		"sda":       "sda",
		"nvme0n1":   "nvme0n1",
	}
	for in, want := range cases {
		if got := stripPartition(in); got != want {
			t.Errorf("stripPartition(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestVdevLayout(t *testing.T) {
	cases := map[string]string{
		"raidz2-0":  "raidz2",
		"raidz1-3":  "raidz1",
		"mirror-0":  "mirror",
		"mirror-12": "mirror",
		"raidz2":    "raidz2",
	}
	for in, want := range cases {
		if got := vdevLayout(in); got != want {
			t.Errorf("vdevLayout(%q) = %q, want %q", in, got, want)
		}
	}
}

// mkBlock creates sysRoot/block/<name> directories so wholeDisk can recognise
// whole disks. Partitions are deliberately absent, as in real /sys/block.
func mkBlock(t *testing.T, names ...string) string {
	t.Helper()
	root := t.TempDir()
	for _, n := range names {
		if err := os.MkdirAll(filepath.Join(root, "block", n), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestWholeDisk(t *testing.T) {
	root := mkBlock(t, "sda", "sdb", "nvme0n1", "nvme1n1", "zram0", "md0")
	c := New(Options{SysRoot: root})
	cases := map[string]string{
		"sda":       "sda", // whole disk present
		"sda1":      "sda", // partition -> parent
		"nvme0n1p1": "nvme0n1",
		"zram0":     "zram0", // whole disk, digits must NOT be stripped
		"md0":       "md0",   // whole disk, digits must NOT be stripped
		"sdx1":      "sdx",   // parent absent -> best-effort strip
	}
	for in, want := range cases {
		if got := c.wholeDisk(in); got != want {
			t.Errorf("wholeDisk(%q) = %q, want %q", in, got, want)
		}
	}
}

// blockStatus builds a zpool-status document whose leaf paths point at a
// fixture /dev/disk/by-id tree, so the full symlink->partition->whole-disk
// chain is exercised hermetically.
func blockStatus(t *testing.T, byID map[string]string) string {
	t.Helper()
	var b strings.Builder
	b.WriteString("  pool: tank\n state: ONLINE\nconfig:\n\n")
	b.WriteString("\tNAME        STATE     READ WRITE CKSUM\n")
	b.WriteString("\ttank        ONLINE       0     0     0\n")
	b.WriteString("\t  raidz2-0  ONLINE       0     0     0\n")
	for id := range byID {
		b.WriteString("\t    " + id + "  ONLINE       0     0     0\n")
	}
	b.WriteString("\nerrors: No known data errors\n")
	return b.String()
}

func TestCollectResolvesByIDMembers(t *testing.T) {
	// Fixture /dev tree: by-id symlinks -> partitions; whole disks live only
	// in the fixture /sys/block.
	dev := t.TempDir()
	byIDDir := filepath.Join(dev, "disk", "by-id")
	if err := os.MkdirAll(byIDDir, 0o755); err != nil {
		t.Fatal(err)
	}
	leaves := []string{"sda1", "sdb1", "sdc1", "sdd1", "sde1", "sdf1", "sdg1", "sdh1"}
	byID := map[string]string{}
	for i, part := range leaves {
		target := filepath.Join(dev, part)
		if err := os.WriteFile(target, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(byIDDir, "ata-disk"+string(rune('0'+i))+"-part1")
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		byID[link] = part
	}
	sysRoot := mkBlock(t, "sda", "sdb", "sdc", "sdd", "sde", "sdf", "sdg", "sdh", "sdj", "nvme0n1")

	status := blockStatus(t, byID)
	c := New(Options{
		SysRoot:  sysRoot,
		StatusFn: func(context.Context) (string, error) { return status, nil },
	})
	pools, err := c.Collect(context.Background(), time.Now())
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if len(pools) != 1 {
		t.Fatalf("got %d pools, want 1: %+v", len(pools), pools)
	}
	got := pools[0]
	want := models.ZFSPool{
		Name: "tank", State: "ONLINE", Layout: "raidz2",
		Members: []string{"sda", "sdb", "sdc", "sdd", "sde", "sdf", "sdg", "sdh"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("pool = %+v, want %+v", got, want)
	}
	if w := c.TakeWarnings(); len(w) != 0 {
		t.Fatalf("unexpected warnings: %v", w)
	}
}

func TestCollectNoPools(t *testing.T) {
	c := New(Options{StatusFn: func(context.Context) (string, error) {
		return "no pools available\n", nil
	}})
	pools, err := c.Collect(context.Background(), time.Now())
	if err != nil || len(pools) != 0 {
		t.Fatalf("no-pools host: pools=%v err=%v, want empty/nil", pools, err)
	}
	if w := c.TakeWarnings(); len(w) != 0 {
		t.Fatalf("no-pools host should not warn: %v", w)
	}
}

func TestCollectZpoolMissingDegrades(t *testing.T) {
	c := New(Options{StatusFn: func(context.Context) (string, error) {
		return "", exec.ErrNotFound
	}})
	pools, err := c.Collect(context.Background(), time.Now())
	if err != nil || len(pools) != 0 {
		t.Fatalf("missing zpool: pools=%v err=%v, want empty/nil", pools, err)
	}
	w := c.TakeWarnings()
	if len(w) != 1 || !strings.Contains(w[0], "zpool not available") {
		t.Fatalf("want one 'zpool not available' warning, got %v", w)
	}
	// The warning is one-shot: a second failing Collect does not repeat it.
	_, _ = c.Collect(context.Background(), time.Now())
	if w := c.TakeWarnings(); len(w) != 0 {
		t.Fatalf("warning repeated: %v", w)
	}
}

// TestZpoolMissingLatched pins the exec latch: a host without zpool must not
// spawn the (failing) command every cadence tick; it is re-probed only after
// zpoolReprobeInterval, and a later install is picked up then.
func TestZpoolMissingLatched(t *testing.T) {
	calls := 0
	c := New(Options{StatusFn: func(context.Context) (string, error) {
		calls++
		return "", exec.ErrNotFound
	}})
	t0 := time.Unix(1000, 0)
	_, _ = c.Collect(context.Background(), t0)
	_, _ = c.Collect(context.Background(), t0.Add(10*time.Second))
	_, _ = c.Collect(context.Background(), t0.Add(20*time.Second))
	if calls != 1 {
		t.Fatalf("zpool exec'd %d times while known-missing, want 1", calls)
	}
	_, _ = c.Collect(context.Background(), t0.Add(zpoolReprobeInterval+time.Second))
	if calls != 2 {
		t.Fatalf("re-probe after the interval did not happen: calls = %d", calls)
	}
}

func TestCollectFaultedPoolStillParses(t *testing.T) {
	// zpool exits non-zero on a faulted pool but prints topology; keep it.
	c := New(Options{StatusFn: func(context.Context) (string, error) {
		return statusFixture, errors.New("exit status 1")
	}})
	pools, err := c.Collect(context.Background(), time.Now())
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if len(pools) != 2 {
		t.Fatalf("faulted-but-printed topology dropped: %d pools", len(pools))
	}
}
