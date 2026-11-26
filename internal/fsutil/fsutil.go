// Package fsutil holds the small file and arithmetic helpers that every
// collector needs. They live in one place because six copies of ReadUint is how
// a signed/unsigned range check drifts apart between packages.
package fsutil

import (
	"os"
	"strconv"
	"strings"
)

// ReadString returns the whitespace-trimmed contents of path, or "" when the
// file cannot be read. Use it for optional identity files (vendor, model,
// governor) where an empty value is the natural "absent".
func ReadString(path string) string {
	s, _ := ReadTrimmed(path)
	return s
}

// ReadTrimmed returns the whitespace-trimmed contents of path. ok is false when
// the file is unreadable or holds nothing but whitespace.
func ReadTrimmed(path string) (string, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	s := strings.TrimSpace(string(b))
	if s == "" {
		return "", false
	}
	return s, true
}

// ReadUint parses a whole base-10 unsigned integer. A value that overflows
// uint64, carries a sign or whitespace in the middle is absent, not zero.
func ReadUint(path string) (uint64, bool) {
	s, ok := ReadTrimmed(path)
	if !ok {
		return 0, false
	}
	v, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

// ReadInt parses a whole base-10 signed integer. Many sysfs counters use -1 to
// mean "unknown"; callers test the value, not the presence.
func ReadInt(path string) (int64, bool) {
	s, ok := ReadTrimmed(path)
	if !ok {
		return 0, false
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

// ReadFirstUint parses the first whitespace-separated field of a file, for the
// "value and two counters" shapes like /proc/sys/fs/file-nr.
func ReadFirstUint(path string) (uint64, bool) {
	s, ok := ReadTrimmed(path)
	if !ok {
		return 0, false
	}
	f := strings.Fields(s)
	if len(f) == 0 {
		return 0, false
	}
	v, err := strconv.ParseUint(f[0], 10, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

// SatSub returns a-b, or 0 when b > a. A counter that went backwards is a
// reset, never a huge delta.
func SatSub(a, b uint64) uint64 {
	if a >= b {
		return a - b
	}
	return 0
}
