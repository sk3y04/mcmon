package process

import (
	"strconv"
)

// statusInfo is the memory subset of /proc/<pid>/status, in bytes.
type statusInfo struct {
	rssAnon  uint64
	rssFile  uint64
	rssShmem uint64
	vmSwap   uint64
}

// parseStatus reads RssAnon/RssFile/RssShmem/VmSwap (values are in kB).
func parseStatus(b []byte) statusInfo {
	var s statusInfo
	for _, line := range splitLines(b) {
		f := fields(line)
		if len(f) < 2 {
			continue
		}
		key := trimColon(f[0])
		v, err := strconv.ParseUint(f[1], 10, 64)
		if err != nil {
			continue
		}
		switch key {
		case "RssAnon":
			s.rssAnon = v * 1024
		case "RssFile":
			s.rssFile = v * 1024
		case "RssShmem":
			s.rssShmem = v * 1024
		case "VmSwap":
			s.vmSwap = v * 1024
		}
	}
	return s
}

// parseStatm returns field 1 (resident pages) times the page size.
func parseStatm(b []byte, pageSize uint64) uint64 {
	f := fields(b)
	if len(f) < 2 {
		return 0
	}
	v, err := strconv.ParseUint(f[1], 10, 64)
	if err != nil {
		return 0
	}
	return v * pageSize
}

func splitLines(b []byte) [][]byte {
	var out [][]byte
	start := 0
	for i := 0; i < len(b); i++ {
		if b[i] == '\n' {
			out = append(out, b[start:i])
			start = i + 1
		}
	}
	if start < len(b) {
		out = append(out, b[start:])
	}
	return out
}

func trimColon(s string) string {
	for len(s) > 0 && s[len(s)-1] == ':' {
		s = s[:len(s)-1]
	}
	return s
}
