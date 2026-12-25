package memory

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// BenchmarkCollect measures one steady-state 1s tick over a meminfo fixture
// without zram or ZFS ARC.
func BenchmarkCollect(b *testing.B) {
	proc := b.TempDir()
	sys := b.TempDir()
	data, err := os.ReadFile(filepath.Join(fixtureDir, "proc", "meminfo"))
	if err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proc, "meminfo"), data, 0o644); err != nil {
		b.Fatal(err)
	}

	c := New(Options{ProcRoot: proc, SysRoot: sys})
	ctx := context.Background()
	t0 := time.Unix(1000, 0)
	if _, err := c.Collect(ctx, t0); err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		if _, err := c.Collect(ctx, t0.Add(time.Duration(i+1)*time.Second)); err != nil {
			b.Fatal(err)
		}
	}
}
