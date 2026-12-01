package tui

import (
	"strings"
	"testing"

	"github.com/example/mcmon/internal/models"
)

// zfsFixture installs a raidz2 pool "tank" over sda/sdb/sdc plus a non-member
// nvme0n1. Member rates sum to 4 MiB/s read + 5 MiB/s write; busiest member 20%.
func zfsFixture(t *testing.T) Model {
	t.Helper()
	m := newTestModel(t, 120, 40)
	m.disks = []models.DiskSnapshot{
		{ID: "nvme0n1", Kind: "nvme", BusyPct: 12.5, ReadBps: 1 << 20, WriteBps: 2 << 20,
			CapacityBytes: models.Some(uint64(2 << 40))},
		{ID: "sda", Kind: "hdd", BusyPct: 10, ReadBps: 1 << 20, WriteBps: 1 << 20,
			CapacityBytes: models.Some(uint64(3 << 40))},
		{ID: "sdb", Kind: "hdd", BusyPct: 20, ReadBps: 2 << 20, WriteBps: 1 << 20,
			CapacityBytes: models.Some(uint64(3 << 40))},
		{ID: "sdc", Kind: "hdd", BusyPct: 5, ReadBps: 1 << 20, WriteBps: 3 << 20,
			CapacityBytes: models.Some(uint64(3 << 40))},
	}
	m.zpools = []models.ZFSPool{
		{Name: "tank", State: "ONLINE", Layout: "raidz2", Members: []string{"sda", "sdb", "sdc"}},
	}
	m.dataGen++ // direct data injection must invalidate the derived caches
	return m
}

func findDevice(devs []perfDevice, key string) (perfDevice, bool) {
	for _, d := range devs {
		if d.key == key {
			return d, true
		}
	}
	return perfDevice{}, false
}

func TestZFSCollapsesMembersIntoOneRow(t *testing.T) {
	m := zfsFixture(t)
	devs := m.devices()
	pool, ok := findDevice(devs, "zfs:tank")
	if !ok {
		t.Fatalf("no zfs:tank row; devices=%v", devs)
	}
	if pool.kind != "zfs" || pool.id != "tank" {
		t.Fatalf("pool row kind=%q id=%q, want zfs/tank", pool.kind, pool.id)
	}
	for _, want := range []string{"ZFS tank", "raidz2", "3 disks", "▸"} {
		if !strings.Contains(pool.label, want) {
			t.Errorf("pool label %q missing %q", pool.label, want)
		}
	}
	// Members are hidden by default; the non-member disk stays individual.
	for _, id := range []string{"sda", "sdb", "sdc"} {
		if _, ok := findDevice(devs, "disk:"+id); ok {
			t.Errorf("member disk:%s should be collapsed by default", id)
		}
	}
	if _, ok := findDevice(devs, "disk:nvme0n1"); !ok {
		t.Errorf("non-member nvme0n1 should stay individual")
	}
	// The row value is the summed member read+write rate (9 MiB/s).
	if pool.raw != float64(9<<20) {
		t.Errorf("pool raw=%v, want %v", pool.raw, float64(9<<20))
	}
}

func TestZFSPoolStatsAggregate(t *testing.T) {
	m := zfsFixture(t)
	read, write, busy, capacity, present := m.poolStats("tank")
	if read != float64(4<<20) || write != float64(5<<20) {
		t.Errorf("read=%v write=%v, want 4MiB/5MiB", read, write)
	}
	if busy != 20 {
		t.Errorf("busy=%v, want 20 (busiest member)", busy)
	}
	if capacity != uint64(9<<40) || present != 3 {
		t.Errorf("capacity=%v present=%d, want 9TiB/3", capacity, present)
	}
}

func TestZFSToggleExpandsAndCollapses(t *testing.T) {
	m := zfsFixture(t)
	m.setSelKey("zfs:tank")
	m = press(t, m, "z")
	if !m.expandZFS {
		t.Fatalf("z should expand the pool")
	}
	devs := m.devices()
	for _, id := range []string{"sda", "sdb", "sdc"} {
		if _, ok := findDevice(devs, "disk:"+id); !ok {
			t.Errorf("expanded: member disk:%s missing", id)
		}
	}
	if pool, ok := findDevice(devs, "zfs:tank"); !ok || !strings.Contains(pool.label, "▾") {
		t.Errorf("expanded pool row should show the ▾ marker")
	}
	// Collapsing a selected member jumps the cursor back to the pool row.
	m.setSelKey("disk:sdb")
	m = press(t, m, "z")
	if m.expandZFS {
		t.Fatalf("second z should collapse the pool")
	}
	if m.selKey() != "zfs:tank" {
		t.Errorf("cursor after collapse = %q, want zfs:tank", m.selKey())
	}
	if _, ok := findDevice(m.devices(), "disk:sdb"); ok {
		t.Errorf("collapsed: member disk:sdb should be hidden")
	}
}

func TestZFSDetailRanksDiskIOProcesses(t *testing.T) {
	m := zfsFixture(t)
	m.table.Procs[20] = &models.Process{PID: 20, Name: "dd", Valid: true,
		Usage: models.UsageStats{DiskBps: 50 << 20}}
	m.table.Procs[21] = &models.Process{PID: 21, Name: "rsync", Valid: true,
		Usage: models.UsageStats{DiskBps: 100 << 20}}
	m.table.Procs[22] = &models.Process{PID: 22, Name: "idleproc", Valid: true,
		Usage: models.UsageStats{DiskBps: 0}}
	out := strings.Join(m.zfsDetail(80, 40, "tank"), "\n")
	for _, want := range []string{"ONLINE", "raidz2", "top processes by disk I/O",
		"no per-pool attribution", "rsync", "dd"} {
		if !strings.Contains(out, want) {
			t.Errorf("zfsDetail missing %q\n%s", want, out)
		}
	}
	if strings.Contains(out, "idleproc") {
		t.Errorf("zero-I/O process should be skipped")
	}
	if strings.Index(out, "rsync") > strings.Index(out, "dd") {
		t.Errorf("rsync (100MiB/s) should rank above dd (50MiB/s)")
	}
}

func TestZFSRingCadence(t *testing.T) {
	m := zfsFixture(t)
	m.pushRings("disk", "zfs")
	for _, key := range []string{"zfs:tank", "zfs:tank:read", "zfs:tank:write"} {
		if got := len(m.ringValues(key)); got != 1 {
			t.Errorf("ring %q len=%d, want 1", key, got)
		}
	}
	// A disk-only push must not advance the pool rings.
	m.pushRings("disk")
	if got := len(m.ringValues("zfs:tank")); got != 1 {
		t.Errorf("disk-only push advanced zfs ring to %d, want 1", got)
	}
}

func TestZFSIdlePoolHiddenByFilter(t *testing.T) {
	m := zfsFixture(t)
	// Quiesce every member so the pool aggregate rate is zero.
	for i := range m.disks {
		m.disks[i].ReadBps = 0
		m.disks[i].WriteBps = 0
		m.disks[i].BusyPct = 0
	}
	m.dataGen++
	if !m.devIdle(m.zfsDevice("tank")) {
		t.Fatalf("quiescent pool should be idle")
	}
	m.hideIdle = true
	if _, ok := findDevice(m.devices(), "zfs:tank"); !ok {
		// devices() still lists it; devVisible is what the filter consults.
		t.Logf("pool row present in devices() (filter applied at render)")
	}
	for i, d := range m.devices() {
		if d.key == "zfs:tank" && m.devVisible(i) {
			t.Errorf("idle pool should be hidden when hideIdle is set")
		}
	}
}
