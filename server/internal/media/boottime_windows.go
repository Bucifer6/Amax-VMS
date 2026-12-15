package media

import (
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var queryInterruptTime = windows.NewLazySystemDLL("kernel32.dll").NewProc("QueryInterruptTime")

// sinceBoot reads a clock that never jumps and goes on while the
// computer sleeps (Go's own monotonic clock stops then): the interrupt
// time, in 100 ns steps, which Windows 10 and later give.
func sinceBoot() (time.Duration, bool) {
	if queryInterruptTime.Find() != nil {
		return 0, false
	}
	var t uint64
	queryInterruptTime.Call(uintptr(unsafe.Pointer(&t)))
	return time.Duration(t) * 100, true
}
