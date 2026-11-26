package disk

import (
	"os"
	"path/filepath"
	"strings"
)

// readMounts maps a block device name (e.g. "nvme0n1p2") to its mount points,
// read from <ProcRoot>/self/mountinfo. Only /dev sources are kept.
func readMounts(procRoot string) map[string][]string {
	out := map[string][]string{}
	b, err := os.ReadFile(filepath.Join(procRoot, "self/mountinfo"))
	if err != nil {
		return out
	}
	for _, line := range strings.Split(string(b), "\n") {
		// Fields: id parent maj:min root mountpoint options [optional...] - fstype source superopts
		sep := strings.Index(line, " - ")
		if sep < 0 {
			continue
		}
		left := strings.Fields(line[:sep])
		right := strings.Fields(line[sep+3:])
		if len(left) < 5 || len(right) < 2 {
			continue
		}
		mountPoint, fstype, source := left[4], right[0], right[1]
		if !strings.HasPrefix(source, "/dev") {
			continue
		}
		if fstype == "autofs" || strings.HasPrefix(fstype, "fuse.") {
			continue
		}
		dev := filepath.Base(source)
		out[dev] = append(out[dev], mountPoint)
	}
	return out
}

// mountsFor matches a mount source name to a /sys/block id: an exact match, or
// a partition of the device ("nvme0n1p2" -> "nvme0n1", "sda1" -> "sda").
func mountsFor(id string, mounts map[string][]string) []string {
	var out []string
	for dev, pts := range mounts {
		if dev == id || strings.HasPrefix(dev, id+"p") || (isDigitSuffix(dev, id)) {
			out = append(out, pts...)
		}
	}
	return out
}

// isDigitSuffix reports whether dev == id followed by digits (sda1 -> sda,
// mmcblk0p1 is covered by the "p" rule above).
func isDigitSuffix(dev, id string) bool {
	if len(dev) <= len(id) || !strings.HasPrefix(dev, id) {
		return false
	}
	for _, c := range dev[len(id):] {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}
