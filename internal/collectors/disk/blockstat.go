package disk

import (
	"strconv"
	"strings"
)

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

// parseBlockStat parses one /sys/block/<id>/stat file.
func parseBlockStat(b []byte) (blockStat, bool) {
	f := strings.Fields(string(b))
	if len(f) < 10 {
		return blockStat{}, false
	}
	get := func(i int) uint64 {
		if i >= len(f) {
			return 0
		}
		v, err := strconv.ParseUint(f[i], 10, 64)
		if err != nil {
			return 0
		}
		return v
	}
	return blockStat{
		readIOS:      get(0),
		readSectors:  get(2),
		readTicks:    get(3),
		writeIOS:     get(4),
		writeSectors: get(6),
		writeTicks:   get(7),
		ioTicks:      get(9),
		discardIOS:   get(11),
		discardTicks: get(14),
		flushIOS:     get(15),
		flushTicks:   get(16),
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

func satSub(a, b uint64) uint64 {
	if a >= b {
		return a - b
	}
	return 0
}
