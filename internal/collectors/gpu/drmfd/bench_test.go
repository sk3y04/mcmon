package drmfd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// BenchmarkSweep measures steady-state DRM fdinfo sweeps over 120 synthetic
// PIDs (3 DRM clients, 80 non-DRM processes, 37 EACCES PIDs) using the default
// idle rescan cadence.
func BenchmarkSweep(b *testing.B) {
	root := b.TempDir()
	fdinfoData, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "fdinfo", "amdgpu_t0.txt"))
	if err != nil {
		b.Fatal(err)
	}
	var locked []string
	for pid := 100; pid < 220; pid++ {
		fdDir := filepath.Join(root, fmt.Sprintf("%d", pid), "fd")
		infoDir := filepath.Join(root, fmt.Sprintf("%d", pid), "fdinfo")
		if err := os.MkdirAll(fdDir, 0o755); err != nil {
			b.Fatal(err)
		}
		if err := os.MkdirAll(infoDir, 0o755); err != nil {
			b.Fatal(err)
		}
		switch {
		case pid < 103:
			for _, pair := range [][2]string{
				{"3", "/dev/dri/renderD128"},
				{"4", "/dev/dri/renderD128"},
				{"5", "socket:[1001]"},
				{"6", "/dev/null"},
			} {
				if err := os.Symlink(pair[1], filepath.Join(fdDir, pair[0])); err != nil {
					b.Fatal(err)
				}
			}
			for _, name := range []string{"3", "4"} {
				if err := os.WriteFile(filepath.Join(infoDir, name), fdinfoData, 0o644); err != nil {
					b.Fatal(err)
				}
			}
		case pid < 183:
			for _, pair := range [][2]string{
				{"0", "/dev/null"},
				{"1", "pipe:[2001]"},
				{"2", "socket:[2002]"},
				{"3", "/dev/urandom"},
			} {
				if err := os.Symlink(pair[1], filepath.Join(fdDir, pair[0])); err != nil {
					b.Fatal(err)
				}
			}
		default:
			if os.Geteuid() != 0 {
				if err := os.Chmod(fdDir, 0o000); err != nil {
					b.Fatal(err)
				}
				locked = append(locked, fdDir)
			}
		}
	}
	b.Cleanup(func() {
		for _, p := range locked {
			_ = os.Chmod(p, 0o755)
		}
	})

	s := NewSweeper(SweeperOptions{ProcRoot: root, Workers: 2, RescanIdle: 3})
	s.Stat = func(name string) (os.FileInfo, error) {
		if strings.HasSuffix(name, "/100/fd/3") || strings.HasSuffix(name, "/100/fd/4") ||
			strings.HasSuffix(name, "/101/fd/3") || strings.HasSuffix(name, "/101/fd/4") ||
			strings.HasSuffix(name, "/102/fd/3") || strings.HasSuffix(name, "/102/fd/4") {
			return charDev(226, 128), nil
		}
		return charDev(1, 3), nil
	}
	ctx := context.Background()
	t0 := time.Unix(1000, 0)
	if _, err := s.Sweep(ctx, t0); err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		if _, err := s.Sweep(ctx, t0.Add(time.Duration(i+1)*time.Second)); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkParse measures parsing a single DRM fdinfo file.
func BenchmarkParse(b *testing.B) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "fdinfo", "amdgpu_t0.txt"))
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, ok := Parse(data); !ok {
			b.Fatal("parse failed")
		}
	}
}
