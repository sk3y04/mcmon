package process

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// BenchmarkLiveCollect measures one live /proc sweep. It is skipped on hosts
// without /proc.
func BenchmarkLiveCollect(b *testing.B) {
	if _, err := os.Stat("/proc/self/stat"); err != nil {
		b.Skip("no /proc")
	}
	c := New(Options{})
	ctx := context.Background()
	if _, err := c.Collect(ctx, time.Now()); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		if _, err := c.Collect(ctx, time.Now().Add(time.Duration(i+1)*time.Second)); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkFixtureCollect measures steady-state /proc sweeps across 100
// synthetic processes (30 readable, 70 with permission-denied io and maps).
func BenchmarkFixtureCollect(b *testing.B) {
	root := b.TempDir()
	var stat []byte
	stat = append(stat, "cpu  0 0 0 0 0 0 0 0 0 0\n"...)
	for i := range 8 {
		stat = fmt.Appendf(stat, "cpu%d 0 0 0 0 0 0 0 0 0 0\n", i)
	}
	if err := os.WriteFile(filepath.Join(root, "stat"), stat, 0o644); err != nil {
		b.Fatal(err)
	}

	statusBody := []byte("Name:\tworker\nUid:\t1000\t1000\t1000\t1000\nRssAnon:\t4096 kB\nRssFile:\t2048 kB\nRssShmem:\t512 kB\nVmSwap:\t0 kB\n")
	ioBody := []byte("rchar: 10000\nwchar: 5000\nread_bytes: 4096\nwrite_bytes: 2048\n")
	var mapsBody []byte
	for i := range 40 {
		mapsBody = fmt.Appendf(mapsBody, "7f0000%04x000-7f0000%04x000 r-xp 00000000 00:00 0\n", i*2, i*2+1)
	}
	mapsBody = append(mapsBody, "7f0001000000-7f0001010000 r-xp 00000000 08:01 100 /usr/lib/libfoo.so.1\n"...)

	var locked []string
	for pid := 100; pid < 200; pid++ {
		dir := filepath.Join(root, fmt.Sprintf("%d", pid))
		if err := os.MkdirAll(filepath.Join(dir, "task", fmt.Sprintf("%d", pid)), 0o755); err != nil {
			b.Fatal(err)
		}
		pstat := fmt.Appendf(nil, "%d (worker%d) S 1 1 1 0 -1 0 100 0 0 0 50 10 0 0 20 0 1 0 1000 0 0\n", pid, pid)
		if err := os.WriteFile(filepath.Join(dir, "stat"), pstat, 0o644); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "status"), statusBody, 0o644); err != nil {
			b.Fatal(err)
		}
		ioPath := filepath.Join(dir, "io")
		if err := os.WriteFile(ioPath, ioBody, 0o644); err != nil {
			b.Fatal(err)
		}
		mapsPath := filepath.Join(dir, "maps")
		if err := os.WriteFile(mapsPath, mapsBody, 0o644); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "cmdline"), []byte("/usr/bin/worker\x00--flag\x00"), 0o644); err != nil {
			b.Fatal(err)
		}
		if pid >= 130 && os.Geteuid() != 0 {
			if err := os.Chmod(ioPath, 0o000); err != nil {
				b.Fatal(err)
			}
			if err := os.Chmod(mapsPath, 0o000); err != nil {
				b.Fatal(err)
			}
			locked = append(locked, ioPath, mapsPath)
		}
	}
	b.Cleanup(func() {
		for _, p := range locked {
			_ = os.Chmod(p, 0o644)
		}
	})

	c := New(Options{ProcRoot: root, Workers: 2})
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
