package process

import (
	"bytes"
	"context"
	"os"
	"strconv"
	"time"

	"github.com/sk3y04/mcmon/internal/fsutil"
)

// mapping is one file-backed mapping with its size in bytes.
type mapping struct {
	path string
	size uint64
}

var deletedSuffix = []byte("(deleted)")

// parseMaps extracts the file-backed mappings used by the hybrid PSS formula.
// Anonymous mappings, special paths ("[...]") and deleted files are ignored.
func parseMaps(b []byte) []mapping {
	return parseMapsIntern(b, nil)
}

func parseMapsIntern(b []byte, intern map[string]string) []mapping {
	var out []mapping
	for len(b) > 0 {
		var line []byte
		if i := bytes.IndexByte(b, '\n'); i >= 0 {
			line, b = b[:i], b[i+1:]
		} else {
			line, b = b, nil
		}
		// Field 0: start-end.
		addr, rest := nextField(line)
		if len(addr) == 0 {
			continue
		}
		// Skip fields 1..4 (perms, offset, dev, inode).
		ok := true
		for range 4 {
			var f []byte
			f, rest = nextField(rest)
			if len(f) == 0 {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		pathBytes := trimSpace(rest)
		if len(pathBytes) == 0 || pathBytes[0] == '[' || bytes.HasSuffix(pathBytes, deletedSuffix) {
			continue
		}
		dash := bytes.IndexByte(addr, '-')
		if dash <= 0 {
			continue
		}
		start, ok1 := parseHexUint(addr[:dash])
		end, ok2 := parseHexUint(addr[dash+1:])
		if !ok1 || !ok2 || end <= start {
			continue
		}
		var path string
		if intern != nil {
			if existing, hit := intern[string(pathBytes)]; hit {
				path = existing
			} else {
				path = string(pathBytes)
				intern[path] = path
			}
		} else {
			path = string(pathBytes)
		}
		out = append(out, mapping{path: path, size: end - start})
	}
	return out
}

func nextField(b []byte) (tok, rest []byte) {
	i := 0
	for i < len(b) && isSpace(b[i]) {
		i++
	}
	start := i
	for i < len(b) && !isSpace(b[i]) {
		i++
	}
	return b[start:i], b[i:]
}

func parseHexUint(b []byte) (uint64, bool) {
	if len(b) == 0 || len(b) > 16 {
		return 0, false
	}
	var v uint64
	for _, c := range b {
		var d uint64
		switch {
		case c >= '0' && c <= '9':
			d = uint64(c - '0')
		case c >= 'a' && c <= 'f':
			d = uint64(c-'a') + 10
		case c >= 'A' && c <= 'F':
			d = uint64(c-'A') + 10
		default:
			return 0, false
		}
		v = v<<4 | d
	}
	return v, true
}

const (
	// mapsRefreshInterval is the spec's MAPS_REFRESH_INTERVAL: every PID's maps
	// are re-read at least this often.
	mapsRefreshInterval = 5 * time.Second
	// mapsShards spreads that walk over ticks: one shard per tick, so a full
	// rotation takes mapsRefreshInterval. Reading every map on every tick costs
	// more than the rest of the collector combined on a 1000-PID host.
	mapsShards = 5
)

// mapsCache keeps the per-PID mappings and the derived share divisors.
type mapsCache struct {
	at     time.Time
	maps   map[uint32][]mapping
	share  map[uint32]float64
	denied map[uint32]uint64 // pid -> startTicks when maps returned EACCES
	intern map[string]string
	buf    []byte
	shard  int
}

// refreshMaps advances the rolling maps walk.
func (c *Collector) refreshMaps(ctx context.Context, now time.Time, pids []uint32) {
	if c.share.maps == nil {
		c.share = mapsCache{
			maps:   map[uint32][]mapping{},
			share:  map[uint32]float64{},
			denied: map[uint32]uint64{},
			intern: map[string]string{},
			buf:    make([]byte, 32*1024),
		}
		for i := range mapsShards {
			c.scanShard(ctx, pids, i)
		}
		c.recomputeShares(pids)
		c.share.at = now
		return
	}
	if now.Sub(c.share.at) < mapsRefreshInterval/mapsShards {
		return
	}
	changed := c.scanShard(ctx, pids, c.share.shard)
	c.share.shard = (c.share.shard + 1) % mapsShards
	if changed || c.hasExitedMappedPID(pids) {
		c.recomputeShares(pids)
	}
	c.share.at = now
}

func (c *Collector) hasExitedMappedPID(pids []uint32) bool {
	if len(c.share.maps) == 0 && len(c.share.denied) == 0 {
		return false
	}
	alive := make(map[uint32]bool, len(pids))
	for _, pid := range pids {
		alive[pid] = true
	}
	for pid := range c.share.denied {
		if !alive[pid] {
			delete(c.share.denied, pid)
		}
	}
	for pid := range c.share.maps {
		if !alive[pid] {
			return true
		}
	}
	return false
}

// scanShard reads the maps of the PIDs whose value hashes to this shard
// (pid % mapsShards). Sharding on the PID VALUE, not the slice position, is
// what guarantees every PID is re-read at least every mapsShards ticks even
// while the sorted PID list shifts under insertions and exits.
func (c *Collector) scanShard(ctx context.Context, pids []uint32, shard int) bool {
	changed := false
	for _, pid := range pids {
		if pid%mapsShards != uint32(shard) {
			continue
		}
		if ctx.Err() != nil {
			return changed
		}
		st, hasStatic := c.static[pid]
		if hasStatic {
			if deniedAt, wasDenied := c.share.denied[pid]; wasDenied && deniedAt == st.startTicks {
				continue
			}
		}
		var mapsPath string
		if hasStatic {
			mapsPath = st.base + "/maps"
		} else {
			mapsPath = c.procRoot + "/" + strconv.FormatUint(uint64(pid), 10) + "/maps"
		}
		b, err := fsutil.ReadInto(mapsPath, c.share.buf)
		if err != nil {
			if os.IsPermission(err) && hasStatic {
				c.share.denied[pid] = st.startTicks
			}
			if _, existed := c.share.maps[pid]; existed {
				delete(c.share.maps, pid)
				changed = true
			}
			continue
		}
		delete(c.share.denied, pid)
		if cap(b) > cap(c.share.buf) {
			c.share.buf = b[:cap(b)]
		}
		m := parseMapsIntern(b, c.share.intern)
		if len(m) == 0 {
			if _, existed := c.share.maps[pid]; existed {
				delete(c.share.maps, pid)
				changed = true
			}
			continue
		}
		c.share.maps[pid] = m
		changed = true
	}
	return changed
}

// recomputeShares derives the size-weighted harmonic mean share per PID from the
// cached mappings and drops PIDs that no longer exist.
func (c *Collector) recomputeShares(pids []uint32) {
	alive := make(map[uint32]bool, len(pids))
	for _, pid := range pids {
		alive[pid] = true
	}
	for pid := range c.share.maps {
		if !alive[pid] {
			delete(c.share.maps, pid)
		}
	}
	for pid := range c.share.denied {
		if !alive[pid] {
			delete(c.share.denied, pid)
		}
	}
	pathCap := min(max(len(c.share.intern), len(c.share.maps)*4), 4096)
	pathPIDs := make(map[string]int, pathCap)
	nextIntern := make(map[string]string, pathCap)
	for _, ms := range c.share.maps {
		seen := make(map[string]bool, len(ms))
		for _, m := range ms {
			if !seen[m.path] {
				seen[m.path] = true
				pathPIDs[m.path]++
				nextIntern[m.path] = m.path
			}
		}
	}
	c.share.intern = nextIntern
	share := make(map[uint32]float64, len(c.share.maps))
	for pid, ms := range c.share.maps {
		var total, denom float64
		for _, m := range ms {
			n := max(pathPIDs[m.path], 1)
			total += float64(m.size)
			denom += float64(m.size) / float64(n)
		}
		if denom <= 0 {
			share[pid] = 1
			continue
		}
		s := total / denom
		if s < 1 {
			s = 1
		}
		share[pid] = s
	}
	c.share.share = share
}

// scanShares is the one-pass variant used by tests.
func scanShares(ctx context.Context, procRoot string, pids []uint32) map[uint32]float64 {
	c := &Collector{procRoot: procRoot}
	c.share = mapsCache{
		maps:   map[uint32][]mapping{},
		share:  map[uint32]float64{},
		denied: map[uint32]uint64{},
		intern: map[string]string{},
		buf:    make([]byte, 32*1024),
	}
	for i := range mapsShards {
		c.scanShard(ctx, pids, i)
	}
	c.recomputeShares(pids)
	return c.share.share
}
