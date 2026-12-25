package disk

import "github.com/sk3y04/mcmon/internal/fsutil"

// blockStat mirrors the fields of /sys/block/<id>/stat that the spec pins
// (1-based proc field numbers in comments).
type blockStat struct {
	readIOS      uint64 // 1
	readSectors  uint64 // 3
	readTicks    uint64 // 4
	writeIOS     uint64 // 5
	writeSectors uint64 // 7
	writeTicks   uint64 // 8
	ioTicks      uint64 // 10
	discardIOS   uint64 // 12
	discardTicks uint64 // 15
	flushIOS     uint64 // 16
	flushTicks   uint64 // 17
}

// parseBlockStat parses one /sys/block/<id>/stat file without string allocations.
func parseBlockStat(b []byte) (blockStat, bool) {
	var vals [17]uint64
	count := 0
	i := 0
	for i < len(b) && count < len(vals) {
		for i < len(b) && (b[i] == ' ' || b[i] == '\t' || b[i] == '\n' || b[i] == '\r') {
			i++
		}
		start := i
		for i < len(b) && b[i] != ' ' && b[i] != '\t' && b[i] != '\n' && b[i] != '\r' {
			i++
		}
		if i == start {
			break
		}
		if v, ok := fsutil.ParseUintBytes(b[start:i]); ok {
			vals[count] = v
		}
		count++
	}
	if count < 10 {
		return blockStat{}, false
	}
	return blockStat{
		readIOS:      vals[0],
		readSectors:  vals[2],
		readTicks:    vals[3],
		writeIOS:     vals[4],
		writeSectors: vals[6],
		writeTicks:   vals[7],
		ioTicks:      vals[9],
		discardIOS:   vals[11],
		discardTicks: vals[14],
		flushIOS:     vals[15],
		flushTicks:   vals[16],
	}, true
}

// ignoredPrefixes are matched against name[:k] for k = 2..4 (spec 1.3).
var ignoredPrefixes = map[string]bool{
	"loop": true, "ram": true, "zram": true, "fd": true,
	"md": true, "dm": true, "zd": true,
}

// isIgnored reports whether a /sys/block entry must be skipped.
func isIgnored(name string) bool {
	for k := 2; k <= 4 && k <= len(name); k++ {
		if ignoredPrefixes[name[:k]] {
			return true
		}
	}
	return false
}
