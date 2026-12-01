package drmfd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// fakeInfo implements os.FileInfo for a synthetic character device.
type fakeInfo struct {
	name string
	mode os.FileMode
	rdev uint64
}

func (f fakeInfo) Name() string       { return f.name }
func (f fakeInfo) Size() int64        { return 0 }
func (f fakeInfo) Mode() os.FileMode  { return f.mode }
func (f fakeInfo) ModTime() time.Time { return time.Time{} }
func (f fakeInfo) IsDir() bool        { return f.mode.IsDir() }
func (f fakeInfo) Sys() any           { return &syscall.Stat_t{Rdev: f.rdev} }

func charDev(major, minor uint64) os.FileInfo {
	return fakeInfo{name: "dev", mode: os.ModeCharDevice, rdev: major<<8 | minor}
}

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "fdinfo", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// mkProc builds two PIDs: 100 owns two fds of the same DRM client, one socket
// and one non-DRM char device; 101 has an unreadable fd directory.
func mkProc(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	fd := filepath.Join(root, "100", "fd")
	info := filepath.Join(root, "100", "fdinfo")
	if err := os.MkdirAll(fd, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(info, 0o755); err != nil {
		t.Fatal(err)
	}
	links := map[string]string{
		"3": "/dev/dri/renderD128",
		"4": "/dev/dri/renderD128",
		"5": "socket:[12345]",
		"6": "/dev/null",
	}
	for fdName, target := range links {
		if err := os.Symlink(target, filepath.Join(fd, fdName)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(info, "3"), fixture(t, "amdgpu_t0.txt"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(info, "4"), fixture(t, "amdgpu_t0.txt"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(info, "6"), []byte("pos:\t0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// PID 101: fd directory that cannot be listed.
	if err := os.MkdirAll(filepath.Join(root, "101", "fd"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(root, "101", "fd"), 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(root, "101", "fd"), 0o755) })
	return root
}

func TestSweep(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("EACCES case needs a non-root uid")
	}
	proc := mkProc(t)
	var stats int
	s := NewSweeper(SweeperOptions{ProcRoot: proc, Workers: 2, RescanIdle: 1})
	s.Stat = func(name string) (os.FileInfo, error) {
		stats++
		switch filepath.Base(filepath.Dir(filepath.Dir(name))) + "/" + filepath.Base(name) {
		case "100/3", "100/4":
			return charDev(226, 128), nil
		default:
			return charDev(1, 3), nil // /dev/null
		}
	}
	items, err := s.Sweep(context.Background(), time.Unix(0, 0))
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 {
		t.Fatalf("items = %d, want 2 (one per DRM fd)", len(items))
	}
	for _, it := range items {
		if it.PID != 100 || it.Rec.Driver != "amdgpu" {
			t.Fatalf("item = %+v", it)
		}
	}
	// The socket must never be stat'ed: 4 fd links are /dev/*, 2 of them DRM.
	if stats != 3 {
		t.Errorf("stat calls = %d, want 3 (socket skipped)", stats)
	}
	if got := s.EACCESCount(); got != 1 {
		t.Errorf("eacces = %d", got)
	}
	w := s.Warnings()
	if len(w) != 1 {
		t.Fatalf("expected one aggregated warning, got %v", w)
	}
}

func TestSweepRescanIdle(t *testing.T) {
	proc := t.TempDir()
	if err := os.MkdirAll(filepath.Join(proc, "200", "fd"), 0o755); err != nil {
		t.Fatal(err)
	}
	s := NewSweeper(SweeperOptions{ProcRoot: proc, Workers: 1, RescanIdle: 3})
	s.Stat = func(string) (os.FileInfo, error) { return charDev(1, 3), nil }
	ctx := context.Background()
	for i := 0; i < 4; i++ {
		if _, err := s.Sweep(ctx, time.Unix(int64(i), 0)); err != nil {
			t.Fatal(err)
		}
	}
	// No assertion beyond "does not panic": the PID has no DRM fds, so sweeps
	// 2 and 3 skip it and sweep 4 rescans it.
}

// TestDeniedPIDRetriedOnFullRescan is the regression test for the denied
// verdict outliving a PID reuse: the EACCES cache may skip a PID between full
// rescans, but a full rescan must retry it so a new owner of the same PID
// number is not blind forever.
func TestDeniedPIDRetriedOnFullRescan(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("EACCES case needs a non-root uid")
	}
	proc := mkProc(t)
	s := NewSweeper(SweeperOptions{ProcRoot: proc, Workers: 1, RescanIdle: 3})
	s.Stat = func(string) (os.FileInfo, error) { return charDev(226, 128), nil }
	ctx := context.Background()

	// Sweep 1: PID 101's fd/ is unreadable -> denied verdict cached.
	if _, err := s.Sweep(ctx, time.Unix(1, 0)); err != nil {
		t.Fatal(err)
	}
	if s.EACCESCount() != 1 {
		t.Fatalf("EACCES count = %d, want 1", s.EACCESCount())
	}

	// "PID reuse": the new owner's fd/ is readable and holds a DRM client.
	fd := filepath.Join(proc, "101", "fd")
	if err := os.Chmod(fd, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/dev/dri/renderD128", filepath.Join(fd, "3")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(proc, "101", "fdinfo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proc, "101", "fdinfo", "3"), fixture(t, "amdgpu_t0.txt"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Sweep 2: inside the rescan window the cached verdict still skips it.
	items, _ := s.Sweep(ctx, time.Unix(2, 0))
	for _, it := range items {
		if it.PID == 101 {
			t.Fatal("cached verdict must skip between full rescans")
		}
	}
	// Sweep 3: full rescan retries the denied PID and picks it up.
	items, _ = s.Sweep(ctx, time.Unix(3, 0))
	found := false
	for _, it := range items {
		if it.PID == 101 {
			found = true
		}
	}
	if !found {
		t.Fatal("full rescan must retry denied PIDs (PID reuse)")
	}
	if s.EACCESCount() != 0 {
		t.Fatalf("EACCES count after recovery = %d, want 0", s.EACCESCount())
	}
}

func TestSweepMissingProc(t *testing.T) {
	s := NewSweeper(SweeperOptions{ProcRoot: filepath.Join(t.TempDir(), "nope")})
	if _, err := s.Sweep(context.Background(), time.Unix(0, 0)); err == nil {
		t.Fatal("missing proc root must return an error")
	}
}

// TestSweepReadsWholeFdinfo is the regression test for the single 8 KiB Read:
// keys past the first buffer were silently dropped.
func TestSweepReadsWholeFdinfo(t *testing.T) {
	root := t.TempDir()
	pidDir := filepath.Join(root, "4242")
	if err := os.MkdirAll(filepath.Join(pidDir, "fd"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(pidDir, "fdinfo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/dev/dri/renderD129", filepath.Join(pidDir, "fd", "3")); err != nil {
		t.Fatal(err)
	}

	var b strings.Builder
	b.WriteString("pos:\t0\nflags:\t02100002\n")
	b.WriteString("drm-driver:\txe\ndrm-pdev:\t0000:43:00.0\ndrm-client-id:\t7\n")
	for i := 0; b.Len() < 9000; i++ {
		fmt.Fprintf(&b, "padding-key-%05d:\t%d\n", i, i)
	}
	// Past 8 KiB: a short read loses exactly these two lines.
	b.WriteString("drm-memory-vram:\t2048 KiB\ndrm-engine-render:\t1000000 ns\n")
	if err := os.WriteFile(filepath.Join(pidDir, "fdinfo", "3"), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	s := NewSweeper(SweeperOptions{ProcRoot: root, Workers: 1})
	s.Stat = func(string) (os.FileInfo, error) { return charDev(226, 129), nil }
	items, err := s.Sweep(context.Background(), time.Unix(0, 0))
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("items = %d, want 1", len(items))
	}
	rec := items[0].Rec
	if rec.Driver != "xe" || rec.ClientID != 7 {
		t.Fatalf("header lost: %+v", rec)
	}
	if got := rec.Mem["drm-memory-vram"]; got != 2048*1024 {
		t.Fatalf("drm-memory-vram = %d, want %d (tail of the file dropped?)", got, 2048*1024)
	}
	if got := rec.EngineNS["render"]; got != 1000000 {
		t.Fatalf("drm-engine-render = %d, want 1000000", got)
	}
}
