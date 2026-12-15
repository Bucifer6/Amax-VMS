package media

import (
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// getTickCount64 is in kernel32.dll on every Windows since Vista.
// QueryInterruptTime, which counts the same time more finely, is not
// exported by kernel32.dll, so it can't be found there.
var getTickCount64 = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetTickCount64")

// sinceBoot reads a clock that never jumps and goes on while the
// computer sleeps (Go's own monotonic clock stops then): the
// milliseconds since Windows started, sleep and hibernation included.
// Its steps of 10 to 16 ms are far finer than the jumps it is for.
func sinceBoot() (time.Duration, bool) {
	if getTickCount64.Find() != nil {
		return 0, false
	}
	lo, hi, _ := getTickCount64.Call()
	ms := uint64(lo)
	if unsafe.Sizeof(lo) == 4 {
		// On 32-bit Windows the 64-bit answer comes in two halves.
		ms |= uint64(hi) << 32
	}
	return time.Duration(ms) * time.Millisecond, true
}
