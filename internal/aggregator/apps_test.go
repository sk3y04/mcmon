package aggregator

import (
	"reflect"
	"testing"

	"github.com/example/mcmon/internal/models"
)

func tree() map[uint32]*models.Process {
	mk := func(pid uint32, cpu float64, mem uint64, kids ...uint32) *models.Process {
		return &models.Process{PID: pid, Children: kids, Usage: models.UsageStats{CPUPct: cpu, MemoryBytes: mem}}
	}
	return map[uint32]*models.Process{
		1:   mk(1, 0, 0, 100),
		100: mk(100, 1, 10, 101, 102), // launcher (in app)
		101: mk(101, 2, 20),           // child (in app)
		102: mk(102, 3, 30, 103),      // child (in app)
		103: mk(103, 4, 40),           // grandchild NOT in app.pids
	}
}

func TestPrimaryAndMerged(t *testing.T) {
	procs := tree()
	primary, u := AppStats(procs, []uint32{100, 101, 102})
	if !reflect.DeepEqual(primary, []uint32{100}) {
		t.Fatalf("primary=%v", primary)
	}
	// merged subtree includes 103 even though it is not in app.pids
	if u.CPUPct != 10 || u.MemoryBytes != 100 {
		t.Fatalf("usage=%+v", u)
	}
}

func TestDedupeWhenTwoPrimariesShareADescendant(t *testing.T) {
	procs := tree()
	// 100 and 103 both primary (103 is not a DIRECT child of an app pid within the set {100,103}).
	primary, u := AppStats(procs, []uint32{103, 100, 103})
	if !reflect.DeepEqual(primary, []uint32{100, 103}) {
		t.Fatalf("primary=%v", primary)
	}
	if u.MemoryBytes != 100 { // 103 counted once, not twice
		t.Fatalf("usage=%+v", u)
	}
}

func TestPrimaryFallback(t *testing.T) {
	procs := map[uint32]*models.Process{
		5: {PID: 5, Children: []uint32{6}},
		6: {PID: 6, Children: []uint32{5}}, // pathological cycle: every pid is a child of another
	}
	got := PrimaryPIDs(procs, []uint32{5, 6})
	if !reflect.DeepEqual(got, []uint32{5}) {
		t.Fatalf("got=%v", got)
	}
}
