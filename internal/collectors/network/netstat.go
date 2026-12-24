package network

import (
	"path/filepath"

	"github.com/sk3y04/mcmon/internal/fsutil"
)

// counters are the two byte counters of an interface.
type counters struct{ rx, tx uint64 }

// readCounters reads rx_bytes/tx_bytes for one interface.
func readCounters(sysRoot, name string) (counters, bool) {
	base := filepath.Join(sysRoot, "class", "net", name, "statistics")
	rx, ok1 := fsutil.ReadUint(filepath.Join(base, "rx_bytes"))
	tx, ok2 := fsutil.ReadUint(filepath.Join(base, "tx_bytes"))
	if !ok1 && !ok2 {
		return counters{}, false
	}
	return counters{rx: rx, tx: tx}, true
}
