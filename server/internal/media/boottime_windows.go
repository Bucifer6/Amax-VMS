package media

import (
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// queryInterruptTime is the interrupt time, in 100 ns steps, sleep and
// hibernation included. Windows 10 and later have it in KernelBase.dll;
// kernel32.dll does not export it.
var queryInterruptTime = windows.NewLazySystemDLL("kernelbase.dll").NewProc("QueryInterruptTime")

// getTickCount64 counts the same time in milliseconds, in steps of 10 to
// 16 ms, and is in kernel32.dll on every Windows since Vista.
var getTickCount64 = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetTickCount64")

// sinceBoot reads a clock that never jumps and goes on while the
// computer sleeps (Go's own monotonic clock stops then): the interrupt
// time where Windows has it, else the tick count.
func sinceBoot() (time.Duration, bool) {
	if d, ok := interruptTime(); ok {
		return d, true
	}
	return tickCount()
}

// interruptTime reads QueryInterruptTime.
func interruptTime() (time.Duration, bool) {
	if queryInterruptTime.Find() != nil {
		return 0, false
	}
	var t uint64
	queryInterruptTime.Call(uintptr(unsafe.Pointer(&t)))
	return time.Duration(t) * 100, true
}

// tickCount reads GetTickCount64.
func tickCount() (time.Duration, bool) {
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
