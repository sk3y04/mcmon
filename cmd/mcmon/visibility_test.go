package main

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/example/mcmon/internal/collectors/process"
)

// mkProcRoot builds the smallest /proc tree the process collector accepts.
func mkProcRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	write := func(rel, body string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("stat", "cpu  10 0 10 80 0 0 0 0 0 0\ncpu0 10 0 10 80 0 0 0 0 0 0\n")
	write("1/stat", "1 (init) S 0 1 1 0 -1 0 100 0 0 0 10 5 0 0 20 0 1 0 500 0 0\n")
	write("1/status", "Name:\tinit\nRssAnon:\t10 kB\nRssFile:\t5 kB\nRssShmem:\t0 kB\nVmSwap:\t0 kB\n")
	write("1/io", "read_bytes: 100\nwrite_bytes: 50\n")
	write("1/cmdline", "/sbin/init\x00")
	return root
}

// TestProcessTableIdlesWhenHidden is the regression test for sampling the
// process table at full rate while no tab displays it.
func TestProcessTableIdlesWhenHidden(t *testing.T) {
	visible := &atomic.Bool{}
	p := &processTable{
		proc:   process.New(process.Options{ProcRoot: mkProcRoot(t), Workers: 1}),
		active: visible,
	}
	ctx := context.Background()
	t0 := time.Unix(1000, 0)

	first, err := p.Collect(ctx, t0)
	if err != nil {
		t.Fatal(err)
	}
	if !first.At.Equal(t0) {
		t.Fatalf("first collect At = %v, want %v", first.At, t0)
	}

	cached, err := p.Collect(ctx, t0.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if !cached.At.Equal(t0) {
		t.Fatalf("hidden table was re-sampled after 1 s (At = %v)", cached.At)
	}

	refreshed, err := p.Collect(ctx, t0.Add(idleRefresh+time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if !refreshed.At.After(t0) {
		t.Fatalf("table never refreshed while hidden: At = %v", refreshed.At)
	}

	visible.Store(true)
	live, err := p.Collect(ctx, t0.Add(idleRefresh+2*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if !live.At.Equal(t0.Add(idleRefresh + 2*time.Second)) {
		t.Fatalf("visible table was not sampled on this tick: At = %v", live.At)
	}
}

// TestAlwaysSampleWithoutVisibilityKeepsOldBehaviour guards the nil hook.
func TestAlwaysSampleWithoutVisibilityKeepsOldBehaviour(t *testing.T) {
	p := &processTable{proc: process.New(process.Options{ProcRoot: mkProcRoot(t), Workers: 1})}
	ctx := context.Background()
	t0 := time.Unix(2000, 0)
	if _, err := p.Collect(ctx, t0); err != nil {
		t.Fatal(err)
	}
	second, err := p.Collect(ctx, t0.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if !second.At.Equal(t0.Add(time.Second)) {
		t.Fatalf("without a visibility hook every tick must sample, At = %v", second.At)
	}
}
