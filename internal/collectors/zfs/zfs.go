// Package zfs reports the topology of imported ZFS pools: which whole-disk
// block devices back each pool. The Performance tab uses it to collapse a
// pool's member disks into one row. Topology changes rarely (import/export,
// vdev add/remove), so main runs this collector on a slow cadence, separate
// from the 1 Hz disk counters.
//
// The authoritative source is `zpool status -P`, which prints full vdev paths.
// The command runner is injectable (Options.StatusFn) so the parser and the
// member resolution are tested against fixtures, never a live pool.
package zfs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/sk3y04/mcmon/internal/fsutil"
	"github.com/sk3y04/mcmon/internal/models"
)

// statusTimeout bounds a zpool query so a stuck pool never blocks the runner.
const statusTimeout = 5 * time.Second

// zpoolReprobeInterval bounds how often a host WITHOUT the zpool binary is
// re-probed. Once `zpool` is known-missing there is no point exec-ing it every
// 10 s; re-check occasionally so a later install is still picked up.
const zpoolReprobeInterval = 5 * time.Minute

// Options configures the collector.
type Options struct {
	SysRoot string
	// StatusFn overrides the zpool invocation (tests). nil runs
	// `zpool status -P` against the live host.
	StatusFn func(ctx context.Context) (string, error)
	// EvalFn overrides symlink resolution (tests). nil uses
	// filepath.EvalSymlinks. It lets a fixture /dev/disk/by-id tree stand in
	// for the real one.
	EvalFn func(path string) (string, error)
}

// Collector samples ZFS pool topology.
type Collector struct {
	sysRoot   string
	statusFn  func(ctx context.Context) (string, error)
	evalFn    func(path string) (string, error)
	warnings  []string
	warned    map[string]bool
	missingAt time.Time // when zpool was last seen absent
}

// New builds a ZFS topology collector.
func New(o Options) *Collector {
	root := o.SysRoot
	if root == "" {
		root = "/sys"
	}
	fn := o.StatusFn
	if fn == nil {
		fn = zpoolStatus
	}
	eval := o.EvalFn
	if eval == nil {
		eval = filepath.EvalSymlinks
	}
	return &Collector{sysRoot: root, statusFn: fn, evalFn: eval, warned: map[string]bool{}}
}

// Name implements collectors.Collector.
func (c *Collector) Name() string { return "zfs" }

// TakeWarnings implements collectors.Warner.
func (c *Collector) TakeWarnings() []string {
	w := c.warnings
	c.warnings = nil
	return w
}

func (c *Collector) warnOnce(key, format string, args ...any) {
	if c.warned[key] {
		return
	}
	c.warned[key] = true
	c.warnings = append(c.warnings, fmt.Sprintf(format, args...))
}

// zpoolStatus runs the real command. -P prints full vdev paths so members can
// be resolved to kernel block names.
func zpoolStatus(ctx context.Context) (string, error) {
	bin, err := fsutil.LookSystemPath("zpool")
	if err != nil {
		return "", err
	}
	cctx, cancel := context.WithTimeout(ctx, statusTimeout)
	defer cancel()
	out, err := exec.CommandContext(cctx, bin, "status", "-P").Output()
	return string(out), err
}

// Collect implements collectors.Collector. A host without ZFS (no zpool binary,
// or no imported pools) yields an empty slice, not an error: the Performance
// tab then simply lists disks individually.
func (c *Collector) Collect(ctx context.Context, now time.Time) ([]models.ZFSPool, error) {
	if !c.missingAt.IsZero() && now.Sub(c.missingAt) < zpoolReprobeInterval {
		return nil, nil // zpool known-missing; skip the exec until re-probe
	}
	out, err := c.statusFn(ctx)
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			c.missingAt = now
			c.warnOnce("zpool", "zfs: zpool not available (%v)", err)
			return nil, nil
		}
		// zpool exits non-zero on a faulted pool but still prints usable
		// topology; only bail when there is nothing to parse.
		if strings.TrimSpace(out) == "" {
			c.warnOnce("status", "zfs: zpool status failed (%v)", err)
			return nil, nil
		}
	}
	c.missingAt = time.Time{}
	if strings.Contains(out, "no pools available") {
		return nil, nil
	}

	raw := parseZpoolStatus(out)
	pools := make([]models.ZFSPool, 0, len(raw))
	for _, r := range raw {
		if r.name == "" {
			continue
		}
		members := make([]string, 0, len(r.leaves))
		seen := map[string]bool{}
		for _, leaf := range r.leaves {
			id := c.resolveMember(leaf)
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			members = append(members, id)
		}
		sort.Strings(members)
		layout := r.layout
		if layout == "" {
			if len(members) > 1 {
				layout = "stripe"
			} else {
				layout = "single"
			}
		}
		pools = append(pools, models.ZFSPool{
			Name: r.name, State: r.state, Layout: layout, Members: members,
		})
	}
	sort.Slice(pools, func(i, j int) bool { return pools[i].Name < pools[j].Name })
	return pools, nil
}

// rawPool is one parsed `pool:` block before member resolution.
type rawPool struct {
	name   string
	state  string
	layout string
	leaves []string
}

// parseZpoolStatus extracts pools, their state, top-level vdev layout and leaf
// vdev paths from `zpool status -P` output. It is pure so tests drive it with
// fixture text. Leaf vdevs are the config rows whose NAME is an absolute path;
// raidz/mirror groups and the pool row itself are not leaves.
func parseZpoolStatus(out string) []rawPool {
	var pools []rawPool
	var cur *rawPool
	inConfig := false
	for line := range strings.SplitSeq(out, "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, "pool:"):
			pools = append(pools, rawPool{name: strings.TrimSpace(strings.TrimPrefix(trimmed, "pool:"))})
			cur = &pools[len(pools)-1]
			inConfig = false
		case cur == nil:
			continue
		case strings.HasPrefix(trimmed, "state:"):
			cur.state = strings.TrimSpace(strings.TrimPrefix(trimmed, "state:"))
		case trimmed == "config:":
			inConfig = true
		case strings.HasPrefix(trimmed, "errors:"):
			inConfig = false
		case !inConfig:
			continue
		default:
			fields := strings.Fields(trimmed)
			if len(fields) < 2 {
				continue
			}
			name := fields[0]
			if name == "NAME" || name == cur.name {
				continue
			}
			if strings.HasPrefix(name, "/") {
				cur.leaves = append(cur.leaves, name)
			} else if cur.layout == "" {
				cur.layout = vdevLayout(name)
			}
		}
	}
	return pools
}

// vdevLayout reduces a top-level vdev name to its redundancy class:
// "raidz2-0" -> "raidz2", "mirror-0" -> "mirror".
func vdevLayout(name string) string {
	if i := strings.LastIndexByte(name, '-'); i > 0 && allDigits(name[i+1:]) {
		return name[:i]
	}
	return name
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// resolveMember maps a vdev path (possibly a /dev/disk/by-id symlink to a
// partition) to the whole-disk kernel name the disk collector reports.
func (c *Collector) resolveMember(path string) string {
	resolved, err := c.evalFn(path)
	if err != nil {
		resolved = path
	}
	return c.wholeDisk(filepath.Base(resolved))
}

// wholeDisk returns name if it is a whole disk present under sysRoot/block,
// otherwise strips a partition suffix. Partitions never appear in /sys/block,
// so a name absent from it is a partition (sda1, nvme0n1p1).
func (c *Collector) wholeDisk(name string) string {
	if name == "" {
		return ""
	}
	if _, err := os.Stat(filepath.Join(c.sysRoot, "block", name)); err == nil {
		return name
	}
	return stripPartition(name)
}

// stripPartition removes a trailing partition suffix: "nvme0n1p1" -> "nvme0n1",
// "mmcblk0p1" -> "mmcblk0", "sda1" -> "sda". Bare-digit stripping only applies
// to letter-stem disks (sd/hd/vd), so nvme0n1 / md0 / zram0 keep their trailing
// digit; wholeDisk additionally short-circuits any name present in /sys/block.
func stripPartition(name string) string {
	if i := strings.LastIndexByte(name, 'p'); i > 0 && allDigits(name[i+1:]) &&
		name[i-1] >= '0' && name[i-1] <= '9' {
		return name[:i]
	}
	j := len(name)
	for j > 0 && name[j-1] >= '0' && name[j-1] <= '9' {
		j--
	}
	if j > 0 && j < len(name) && allLetters(name[:j]) {
		return name[:j]
	}
	return name
}

func allLetters(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') {
			return false
		}
	}
	return true
}
