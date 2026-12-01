package process

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// mapping is one file-backed mapping with its size in bytes.
type mapping struct {
	path string
	size uint64
}

// parseMaps extracts the file-backed mappings used by the hybrid PSS formula.
// Anonymous mappings, special paths ("[...]") and deleted files are ignored.
func parseMaps(b []byte) []mapping {
	var out []mapping
	for _, line := range splitLines(b) {
		f := fields(line)
		if len(f) < 6 {
			continue
		}
		path := strings.Join(f[5:], " ")
		if path == "" || strings.HasPrefix(path, "[") || strings.HasSuffix(path, "(deleted)") {
			continue
		}
		dash := strings.IndexByte(f[0], '-')
		if dash <= 0 {
			continue
		}
		start, err1 := strconv.ParseUint(f[0][:dash], 16, 64)
		end, err2 := strconv.ParseUint(f[0][dash+1:], 16, 64)
		if err1 != nil || err2 != nil || end <= start {
			continue
		}
		out = append(out, mapping{path: path, size: end - start})
	}
	return out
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
	at    time.Time
	maps  map[uint32][]mapping
	share map[uint32]float64
	shard int
}

// refreshMaps advances the rolling maps walk.
func (c *Collector) refreshMaps(ctx context.Context, now time.Time, pids []uint32) {
	if c.share.maps == nil {
		c.share = mapsCache{maps: map[uint32][]mapping{}, share: map[uint32]float64{}}
		for i := 0; i < mapsShards; i++ {
			c.scanShard(ctx, pids, i)
		}
		c.recomputeShares(pids)
		c.share.at = now
		return
	}
	if now.Sub(c.share.at) < mapsRefreshInterval/mapsShards {
		return
	}
	c.scanShard(ctx, pids, c.share.shard)
	c.share.shard = (c.share.shard + 1) % mapsShards
	c.recomputeShares(pids)
	c.share.at = now
}

// scanShard reads the maps of the PIDs whose value hashes to this shard
// (pid % mapsShards). Sharding on the PID VALUE, not the slice position, is
// what guarantees every PID is re-read at least every mapsShards ticks even
// while the sorted PID list shifts under insertions and exits.
func (c *Collector) scanShard(ctx context.Context, pids []uint32, shard int) {
	for _, pid := range pids {
		if pid%mapsShards != uint32(shard) {
			continue
		}
		if ctx.Err() != nil {
			return
		}
		b, err := os.ReadFile(filepath.Join(c.procRoot, strconv.FormatUint(uint64(pid), 10), "maps"))
		if err != nil {
			delete(c.share.maps, pid)
			continue
		}
		m := parseMaps(b)
		if len(m) == 0 {
			delete(c.share.maps, pid)
			continue
		}
		c.share.maps[pid] = m
	}
}

// recomputeShares derives the size-weighted harmonic mean share per PID from the
// cached mappings and drops PIDs that no longer exist.
func (c *Collector) recomputeShares(pids []uint32) {
	pathPIDs := make(map[string]int, 4096)
	for _, maps := range c.share.maps {
		seen := make(map[string]bool, len(maps))
		for _, m := range maps {
			if !seen[m.path] {
				seen[m.path] = true
				pathPIDs[m.path]++
			}
		}
	}
	alive := make(map[uint32]bool, len(pids))
	for _, pid := range pids {
		alive[pid] = true
	}
	share := make(map[uint32]float64, len(c.share.maps))
	for pid, maps := range c.share.maps {
		if !alive[pid] {
			delete(c.share.maps, pid)
			continue
		}
		var total, denom float64
		for _, m := range maps {
			n := pathPIDs[m.path]
			if n < 1 {
				n = 1
			}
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
	c.share = mapsCache{maps: map[uint32][]mapping{}, share: map[uint32]float64{}}
	for i := 0; i < mapsShards; i++ {
		c.scanShard(ctx, pids, i)
	}
	c.recomputeShares(pids)
	return c.share.share
}
