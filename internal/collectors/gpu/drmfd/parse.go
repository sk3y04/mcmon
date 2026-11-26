// Package drmfd parses /proc/<pid>/fdinfo/<fd> records for DRM clients and
// turns successive samples into per-engine busy percentages. It is shared by
// the amd and intel collectors. It has no dependency on any vendor package.
//
// Clean-room implementation of the algorithm documented in
// https://docs.kernel.org/gpu/drm-usage-stats.html
package drmfd

import (
	"bytes"
	"strconv"
)

// Record is one parsed fdinfo file.
type Record struct {
	Driver      string
	PDev        string // lower-case "0000:03:00.0"
	ClientID    uint64
	HasClientID bool
	// EngineNS: drm-engine-<name>: <n> ns          (amdgpu, i915)
	EngineNS map[string]uint64
	// EngineCap: drm-engine-capacity-<name>: <n>   (i915 video, xe vcs/vecs/ccs)
	EngineCap map[string]uint64
	// Cycles / TotalCycles: drm-cycles-<cls>, drm-total-cycles-<cls> (xe)
	Cycles      map[string]uint64
	TotalCycles map[string]uint64
	// Mem: every memory key, value converted to BYTES. Keys are the full
	// fdinfo key, e.g. "drm-memory-vram", "drm-total-vram0", "drm-total-local0".
	Mem map[string]uint64
}

var memPrefixes = [][]byte{
	[]byte("drm-memory-"), []byte("drm-total-"), []byte("drm-resident-"),
	[]byte("drm-shared-"), []byte("drm-active-"), []byte("drm-purgeable-"),
}

var (
	kEngineCap   = []byte("drm-engine-capacity-")
	kEngine      = []byte("drm-engine-")
	kTotalCycles = []byte("drm-total-cycles-")
	kCycles      = []byte("drm-cycles-")
)

// Parse parses one fdinfo buffer. ok is false when the buffer has no
// "drm-driver" line (i.e. the fd is not a DRM client). Parse allocates maps
// lazily and never uses regexp or fmt.
func Parse(buf []byte) (rec Record, ok bool) {
	for len(buf) > 0 {
		var line []byte
		if i := bytes.IndexByte(buf, '\n'); i >= 0 {
			line, buf = buf[:i], buf[i+1:]
		} else {
			line, buf = buf, nil
		}
		c := bytes.IndexByte(line, ':') // split at FIRST ':'
		if c <= 0 {
			continue
		}
		key := line[:c]
		val := bytes.TrimLeft(line[c+1:], " \t")
		val = bytes.TrimRight(val, " \t\r")
		switch {
		case bytes.Equal(key, []byte("drm-driver")):
			rec.Driver = string(val)
			ok = true
		case bytes.Equal(key, []byte("drm-pdev")):
			rec.PDev = string(bytes.ToLower(val))
		case bytes.Equal(key, []byte("drm-client-id")):
			if n, err := strconv.ParseUint(string(val), 10, 64); err == nil {
				rec.ClientID, rec.HasClientID = n, true
			}
		case bytes.HasPrefix(key, kEngineCap):
			if n, _, e := num(val); e {
				rec.EngineCap = put(rec.EngineCap, string(key[len(kEngineCap):]), n)
			}
		case bytes.HasPrefix(key, kEngine):
			if n, _, e := num(val); e {
				rec.EngineNS = put(rec.EngineNS, string(key[len(kEngine):]), n)
			}
		case bytes.HasPrefix(key, kTotalCycles):
			if n, _, e := num(val); e {
				rec.TotalCycles = put(rec.TotalCycles, string(key[len(kTotalCycles):]), n)
			}
		case bytes.HasPrefix(key, kCycles):
			if n, _, e := num(val); e {
				rec.Cycles = put(rec.Cycles, string(key[len(kCycles):]), n)
			}
		default:
			for _, p := range memPrefixes {
				if bytes.HasPrefix(key, p) {
					if n, unit, e := num(val); e {
						rec.Mem = put(rec.Mem, string(key), n*unitMul(unit))
					}
					break
				}
			}
		}
	}
	return rec, ok
}

func put(m map[string]uint64, k string, v uint64) map[string]uint64 {
	if m == nil {
		m = make(map[string]uint64, 8)
	}
	m[k] = v
	return m
}

// num parses "<digits>[ <unit>]".
func num(v []byte) (n uint64, unit string, ok bool) {
	i := 0
	for i < len(v) && v[i] >= '0' && v[i] <= '9' {
		i++
	}
	if i == 0 {
		return 0, "", false
	}
	n, err := strconv.ParseUint(string(v[:i]), 10, 64)
	if err != nil {
		return 0, "", false
	}
	return n, string(bytes.TrimSpace(v[i:])), true
}

func unitMul(u string) uint64 {
	switch u {
	case "KiB":
		return 1 << 10
	case "MiB":
		return 1 << 20
	case "GiB":
		return 1 << 30
	default: // "", "B", "bytes", "ns"
		return 1
	}
}
