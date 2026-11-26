package process

import "bytes"

// statusInfo is the memory subset of /proc/<pid>/status, in bytes.
type statusInfo struct {
	rssAnon  uint64
	rssFile  uint64
	rssShmem uint64
	vmSwap   uint64
}

// parseStatus reads RssAnon/RssFile/RssShmem/VmSwap (values are in kB) by prefix,
// without splitting the file into a slice of lines and fields.
func parseStatus(b []byte) statusInfo {
	var s statusInfo
	for len(b) > 0 {
		var line []byte
		if i := bytes.IndexByte(b, '\n'); i >= 0 {
			line, b = b[:i], b[i+1:]
		} else {
			line, b = b, nil
		}
		v, ok := statusValue(line)
		if !ok {
			continue
		}
		switch {
		case bytes.HasPrefix(line, []byte("RssAnon:")):
			s.rssAnon = v * 1024
		case bytes.HasPrefix(line, []byte("RssFile:")):
			s.rssFile = v * 1024
		case bytes.HasPrefix(line, []byte("RssShmem:")):
			s.rssShmem = v * 1024
		case bytes.HasPrefix(line, []byte("VmSwap:")):
			s.vmSwap = v * 1024
		}
	}
	return s
}

// statusValue returns the first integer of a "Key:\t value kB" line.
func statusValue(line []byte) (uint64, bool) {
	c := bytes.IndexByte(line, ':')
	if c < 0 {
		return 0, false
	}
	i := c + 1
	for i < len(line) && isSpace(line[i]) {
		i++
	}
	start := i
	for i < len(line) && line[i] >= '0' && line[i] <= '9' {
		i++
	}
	if start == i {
		return 0, false
	}
	return parseUint(line[start:i])
}

// parseStatm returns field 1 (resident pages) times the page size.
func parseStatm(b []byte, pageSize uint64) uint64 {
	field := 0
	for i := 0; i < len(b); {
		for i < len(b) && isSpace(b[i]) {
			i++
		}
		start := i
		for i < len(b) && !isSpace(b[i]) {
			i++
		}
		if start == i {
			break
		}
		if field == 1 {
			v, ok := parseUint(b[start:i])
			if !ok {
				return 0
			}
			return v * pageSize
		}
		field++
	}
	return 0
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
