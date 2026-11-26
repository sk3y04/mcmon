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

// mapsCache caches the per-PID file-share divisor of the hybrid PSS formula.
// It is refreshed at most every mapsRefreshInterval because the maps walk reads
// every process.
type mapsCache struct {
	at    time.Time
	share map[uint32]float64
}

const mapsRefreshInterval = 5 * time.Second

// refresh recomputes the cache when it is older than the refresh interval.
func (c *Collector) refreshMaps(ctx context.Context, now time.Time, pids []uint32) {
	if !c.share.at.IsZero() && now.Sub(c.share.at) < mapsRefreshInterval {
		return
	}
	c.share = mapsCache{at: now, share: scanShares(ctx, c.procRoot, pids)}
}

// scanShares computes, for every PID, the size-weighted harmonic mean number of
// processes sharing its file-backed mappings (spec 1.10), never below 1.
func scanShares(ctx context.Context, procRoot string, pids []uint32) map[uint32]float64 {
	perPID := make(map[uint32][]mapping, len(pids))
	pathPIDs := make(map[string]int, 4096)
	for _, pid := range pids {
		if ctx.Err() != nil {
			break
		}
		b, err := os.ReadFile(filepath.Join(procRoot, strconv.FormatUint(uint64(pid), 10), "maps"))
		if err != nil {
			continue
		}
		maps := parseMaps(b)
		if len(maps) == 0 {
			continue
		}
		perPID[pid] = maps
		seen := make(map[string]bool, len(maps))
		for _, m := range maps {
			if !seen[m.path] {
				seen[m.path] = true
				pathPIDs[m.path]++
			}
		}
	}
	out := make(map[uint32]float64, len(perPID))
	for pid, maps := range perPID {
		var total, denom float64
		for _, m := range maps {
			share := pathPIDs[m.path]
			if share < 1 {
				share = 1
			}
			total += float64(m.size)
			denom += float64(m.size) / float64(share)
		}
		if denom <= 0 {
			out[pid] = 1
			continue
		}
		s := total / denom
		if s < 1 {
			s = 1
		}
		out[pid] = s
	}
	return out
}
