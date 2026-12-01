package models

// ZFSPool is the topology of one imported ZFS pool: which whole-disk block
// devices back it. It is a Performance-tab grouping aid (the member disks of a
// pool collapse into a single selectable row) and is deliberately NOT part of
// the --dump-json Dump contract, which stays byte-stable.
//
// Members are whole-disk kernel names ("sda", "nvme0n1") matching
// DiskSnapshot.ID, not the partition paths ZFS actually opens ("sda1"): the
// disk collector enumerates /sys/block, which lists whole disks only.
type ZFSPool struct {
	Name    string   `json:"name"`
	State   string   `json:"state"`  // ONLINE, DEGRADED, FAULTED, ...
	Layout  string   `json:"layout"` // raidz2, mirror, stripe, ... (top-level vdev)
	Members []string `json:"members"`
}
