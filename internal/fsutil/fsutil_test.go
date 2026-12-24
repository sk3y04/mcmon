package fsutil

import (
	"os"
	"path/filepath"
	"testing"
)

func write(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestReadUint(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		body string
		want uint64
		ok   bool
	}{
		{"123\n", 123, true},
		{" 0 ", 0, true},
		{"18446744073709551615\n", 1<<64 - 1, true},
		{"18446744073709551616\n", 0, false}, // overflow is absent, not a wrapped value
		{"-1\n", 0, false},
		{"12 34\n", 0, false}, // two fields is not one integer
		{"\n", 0, false},
		{"abc\n", 0, false},
	}
	for i, c := range cases {
		p := write(t, dir, "v"+string(rune('a'+i)), c.body)
		got, ok := ReadUint(p)
		if ok != c.ok || got != c.want {
			t.Errorf("ReadUint(%q) = %d,%v want %d,%v", c.body, got, ok, c.want, c.ok)
		}
	}
	if _, ok := ReadUint(filepath.Join(dir, "missing")); ok {
		t.Error("missing file must be absent")
	}
}

func TestReadInt(t *testing.T) {
	dir := t.TempDir()
	for _, c := range []struct {
		body string
		want int64
		ok   bool
	}{
		{"-1\n", -1, true},
		{"2500\n", 2500, true},
		{"+5\n", 5, true},
		{"1.5\n", 0, false},
	} {
		p := write(t, dir, "i"+c.body, c.body)
		got, ok := ReadInt(p)
		if ok != c.ok || got != c.want {
			t.Errorf("ReadInt(%q) = %d,%v want %d,%v", c.body, got, ok, c.want, c.ok)
		}
	}
}

func TestReadTrimmed(t *testing.T) {
	dir := t.TempDir()
	if s, ok := ReadTrimmed(write(t, dir, "s", "  Battlemage G21 [Arc Pro B60]  \n")); !ok || s != "Battlemage G21 [Arc Pro B60]" {
		t.Fatalf("ReadTrimmed = %q,%v", s, ok)
	}
	if s, ok := ReadTrimmed(write(t, dir, "e", " \n\t ")); ok || s != "" {
		t.Fatalf("whitespace-only must be absent, got %q,%v", s, ok)
	}
	if ReadString(filepath.Join(dir, "missing")) != "" {
		t.Fatal("missing file must read as the empty string")
	}
}

func TestReadFirstUint(t *testing.T) {
	dir := t.TempDir()
	p := write(t, dir, "file-nr", "1234\t0\t9223372036854775807\n")
	if v, ok := ReadFirstUint(p); !ok || v != 1234 {
		t.Fatalf("ReadFirstUint = %d,%v", v, ok)
	}
	if _, ok := ReadFirstUint(write(t, dir, "empty", "\n")); ok {
		t.Fatal("empty file must be absent")
	}
}

func TestSatSub(t *testing.T) {
	if got := SatSub(10, 4); got != 6 {
		t.Fatalf("SatSub(10,4) = %d", got)
	}
	if got := SatSub(4, 10); got != 0 {
		t.Fatalf("SatSub(4,10) = %d, want 0 (counter reset, not a huge delta)", got)
	}
	if got := SatSub(7, 7); got != 0 {
		t.Fatalf("SatSub(7,7) = %d", got)
	}
}

func TestLookInDirs(t *testing.T) {
	dir := t.TempDir()
	nonExec := write(t, dir, "plain", "#!/bin/sh\n")
	if _, err := lookInDirs("plain", []string{dir}); err == nil {
		t.Fatalf("non-executable %s should be skipped", nonExec)
	}
	bin := write(t, dir, "tool", "#!/bin/sh\n")
	if err := os.Chmod(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := lookInDirs("tool", []string{t.TempDir(), dir})
	if err != nil || got != bin {
		t.Fatalf("lookInDirs(tool) = %q, %v; want %q", got, err, bin)
	}
	if _, err := lookInDirs("../tool", []string{dir}); err == nil {
		t.Fatal("path traversal name must be rejected")
	}
}
