package media

import (
	"testing"
	"time"
)

// Windows 10 and later have the fine clock, and the tick count, its
// fallback, counts the same time: both go on while the computer sleeps.
func TestWindowsClocksSinceBoot(t *testing.T) {
	fine, ok := interruptTime()
	if !ok {
		t.Fatal("QueryInterruptTime was not found in KernelBase.dll")
	}
	coarse, ok := tickCount()
	if !ok {
		t.Fatal("GetTickCount64 was not found in kernel32.dll")
	}
	if d := fine - coarse; d < -100*time.Millisecond || d > 100*time.Millisecond {
		t.Errorf("interrupt time %v and tick count %v differ by %v", fine, coarse, d)
	}
	if fine <= 0 {
		t.Errorf("interrupt time %v", fine)
	}
}
