package disk

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// BenchmarkCollect measures one steady-state 1s disk tick over a sys/block
// fixture with mountinfo.
func BenchmarkCollect(b *testing.B) {
	sys := b.TempDir()
	proc := b.TempDir()

	err := filepath.Walk(filepath.Join(fixtureDir, "sys"), func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return err
		}
		rel, err := filepath.Rel(filepath.Join(fixtureDir, "sys"), p)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		out := filepath.Join(sys, rel)
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return err
		}
		return os.WriteFile(out, data, 0o644)
	})
	if err != nil {
		b.Fatal(err)
	}
	statData, err := os.ReadFile(filepath.Join(fixtureDir, "sys", "block", "nvme0n1", "stat_t0"))
	if err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sys, "block", "nvme0n1", "stat"), statData, 0o644); err != nil {
		b.Fatal(err)
	}
	mountData, err := os.ReadFile(filepath.Join(fixtureDir, "proc", "self", "mountinfo"))
	if err != nil {
		b.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(proc, "self"), 0o755); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proc, "self", "mountinfo"), mountData, 0o644); err != nil {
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
