// Package fsutil holds the small file and arithmetic helpers that every
// collector needs. They live in one place because six copies of ReadUint is how
// a signed/unsigned range check drifts apart between packages.
package fsutil

import (
	"bytes"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// ReadInto reads the full contents of path into buf, reusing buf's backing
// array when the file fits. Unlike os.ReadFile it avoids an fstat syscall and
// *os.File allocation on small /proc and /sys files.
func ReadInto(path string, buf []byte) ([]byte, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = unix.Close(fd) }()

	if len(buf) == 0 {
		buf = make([]byte, 512)
	}
	total := 0
	for {
		if total == len(buf) {
			grown := make([]byte, len(buf)*2)
			copy(grown, buf)
			buf = grown
		}
		n, err := unix.Read(fd, buf[total:])
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return nil, err
		}
		if n == 0 {
			return buf[:total], nil
		}
		total += n
	}
}

// ParseUintBytes parses a whole base-10 unsigned integer from b without
// allocating a string.
func ParseUintBytes(b []byte) (uint64, bool) {
	if len(b) == 0 {
		return 0, false
	}
	var v uint64
	for _, c := range b {
		if c < '0' || c > '9' {
			return 0, false
		}
		d := uint64(c - '0')
		if v > (math.MaxUint64-d)/10 {
			return 0, false
		}
		v = v*10 + d
	}
	return v, true
}

// ParseIntBytes parses a whole base-10 signed integer from b without allocating
// a string.
func ParseIntBytes(b []byte) (int64, bool) {
	if len(b) == 0 {
		return 0, false
	}
	neg := false
	switch b[0] {
	case '-':
		neg = true
		b = b[1:]
	case '+':
		b = b[1:]
	}
	u, ok := ParseUintBytes(b)
	if !ok {
		return 0, false
	}
	if neg {
		if u > math.MaxInt64+1 {
			return 0, false
		}
		if u == math.MaxInt64+1 {
			return math.MinInt64, true
		}
		return -int64(u), true
	}
	if u > math.MaxInt64 {
		return 0, false
	}
	return int64(u), true
}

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
	var stack [128]byte
	b, err := ReadInto(path, stack[:])
	if err != nil {
		return "", false
	}
	b = bytes.TrimSpace(b)
	if len(b) == 0 {
		return "", false
	}
	return string(b), true
}

// ReadUint parses a whole base-10 unsigned integer. A value that overflows
// uint64, carries a sign or whitespace in the middle is absent, not zero.
func ReadUint(path string) (uint64, bool) {
	var stack [64]byte
	b, err := ReadInto(path, stack[:])
	if err != nil {
		return 0, false
	}
	return ParseUintBytes(bytes.TrimSpace(b))
}

// ReadInt parses a whole base-10 signed integer. Many sysfs counters use -1 to
// mean "unknown"; callers test the value, not the presence.
func ReadInt(path string) (int64, bool) {
	var stack [64]byte
	b, err := ReadInto(path, stack[:])
	if err != nil {
		return 0, false
	}
	return ParseIntBytes(bytes.TrimSpace(b))
}

// ReadFirstUint parses the first whitespace-separated field of a file, for the
// "value and two counters" shapes like /proc/sys/fs/file-nr.
func ReadFirstUint(path string) (uint64, bool) {
	var stack [128]byte
	b, err := ReadInto(path, stack[:])
	if err != nil {
		return 0, false
	}
	b = bytes.TrimSpace(b)
	if len(b) == 0 {
		return 0, false
	}
	end := 0
	for end < len(b) && b[end] != ' ' && b[end] != '\t' && b[end] != '\n' && b[end] != '\r' {
		end++
	}
	return ParseUintBytes(b[:end])
}

// SatSub returns a-b, or 0 when b > a. A counter that went backwards is a
// reset, never a huge delta.
func SatSub(a, b uint64) uint64 {
	if a >= b {
		return a - b
	}
	return 0
}

var systemBinDirs = []string{
	"/usr/sbin",
	"/sbin",
	"/usr/bin",
	"/bin",
	"/usr/local/sbin",
	"/usr/local/bin",
	"/run/current-system/sw/bin",
}

// LookSystemPath locates an executable in fixed system directories rather than
// searching the caller's PATH.
func LookSystemPath(name string) (string, error) {
	return lookInDirs(name, systemBinDirs)
}

func lookInDirs(name string, dirs []string) (string, error) {
	if name == "" || strings.ContainsRune(name, '/') {
		return "", exec.ErrNotFound
	}
	for _, dir := range dirs {
		p := filepath.Join(dir, name)
		fi, err := os.Stat(p)
		if err != nil || fi.IsDir() || fi.Mode().Perm()&0o111 == 0 {
			continue
		}
		return p, nil
	}
	return "", exec.ErrNotFound
}
