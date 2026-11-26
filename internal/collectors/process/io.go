package process

import "strconv"

// ioInfo is the disk accounting of /proc/<pid>/io.
type ioInfo struct {
	readBytes  uint64
	writeBytes uint64
	ok         bool
}

// parseIO reads read_bytes and write_bytes by line name (never by position, so
// kernels that add fields keep working).
func parseIO(b []byte) ioInfo {
	var out ioInfo
	for _, line := range splitLines(b) {
		f := fields(line)
		if len(f) != 2 {
			continue
		}
		v, err := strconv.ParseUint(f[1], 10, 64)
		if err != nil {
			continue
		}
		switch trimColon(f[0]) {
		case "read_bytes":
			out.readBytes, out.ok = v, true
		case "write_bytes":
			out.writeBytes, out.ok = v, true
		}
	}
	return out
}
