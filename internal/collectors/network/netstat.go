package network

import (
	"os"
	"path/filepath"
	"strings"
)

// counters are the two byte counters of an interface.
type counters struct{ rx, tx uint64 }

// readCounters reads rx_bytes/tx_bytes for one interface.
func readCounters(sysRoot, name string) (counters, bool) {
	base := filepath.Join(sysRoot, "class/net", name, "statistics")
	rx, ok1 := readUint(filepath.Join(base, "rx_bytes"))
	tx, ok2 := readUint(filepath.Join(base, "tx_bytes"))
	if !ok1 && !ok2 {
		return counters{}, false
	}
	return counters{rx: rx, tx: tx}, true
}

func readString(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func readUint(path string) (uint64, bool) {
	s := readString(path)
	if s == "" {
		return 0, false
	}
	var v uint64
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
		v = v*10 + uint64(s[i]-'0')
	}
	return v, true
}

func readInt(path string) (int64, bool) {
	s := readString(path)
	if s == "" {
		return 0, false
	}
	neg := false
	if s[0] == '-' {
		neg, s = true, s[1:]
	}
	if s == "" {
		return 0, false
	}
	var v int64
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
		v = v*10 + int64(s[i]-'0')
	}
	if neg {
		v = -v
	}
	return v, true
}

func satSub(a, b uint64) uint64 {
	if a >= b {
		return a - b
	}
	return 0
}
