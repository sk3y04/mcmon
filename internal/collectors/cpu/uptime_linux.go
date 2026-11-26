//go:build linux

package cpu

import "golang.org/x/sys/unix"

// bootTimeSeconds is the fallback uptime source when <ProcRoot>/uptime is
// unreadable (spec 1.1 names clock_gettime(CLOCK_BOOTTIME)).
func bootTimeSeconds() uint64 {
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_BOOTTIME, &ts); err != nil {
		return 0
	}
	if ts.Sec <= 0 {
		return 0
	}
	return uint64(ts.Sec)
}
