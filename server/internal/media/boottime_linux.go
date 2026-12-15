package media

import (
	"time"

	"golang.org/x/sys/unix"
)

// sinceBoot reads a clock that never jumps and goes on while the
// computer sleeps (Go's own monotonic clock stops then).
func sinceBoot() (time.Duration, bool) {
	var ts unix.Timespec
	if unix.ClockGettime(unix.CLOCK_BOOTTIME, &ts) != nil {
		return 0, false
	}
	return time.Duration(ts.Nano()), true
}
