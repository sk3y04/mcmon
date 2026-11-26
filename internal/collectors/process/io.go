package process

import "bytes"

// ioInfo is the disk accounting of /proc/<pid>/io.
type ioInfo struct {
	readBytes  uint64
	writeBytes uint64
	ok         bool
}

// parseIO reads read_bytes and write_bytes by name (never by position, so
// kernels that add fields keep working), without allocating.
func parseIO(b []byte) ioInfo {
	var out ioInfo
	for len(b) > 0 {
		var line []byte
		if i := bytes.IndexByte(b, '\n'); i >= 0 {
			line, b = b[:i], b[i+1:]
		} else {
			line, b = b, nil
		}
		switch {
		case bytes.HasPrefix(line, []byte("read_bytes:")):
			if v, ok := statusValue(line); ok {
				out.readBytes, out.ok = v, true
			}
		case bytes.HasPrefix(line, []byte("write_bytes:")):
			if v, ok := statusValue(line); ok {
				out.writeBytes, out.ok = v, true
			}
		}
	}
	return out
}
