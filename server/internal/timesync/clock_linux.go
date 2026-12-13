package timesync

import "syscall"

// staUnsync is the kernel's flag for a clock that no time service keeps.
const staUnsync = 0x0040

// timeError is what adjtimex answers while the clock is not kept in step.
const timeError = 5

// ClockSynced reports whether a time service (chrony, ntpd or
// systemd-timesyncd) keeps this computer's clock in step, as the kernel
// knows it. known is false when it can't be told.
func ClockSynced() (synced, known bool) {
	var tx syscall.Timex
	state, err := syscall.Adjtimex(&tx)
	if err != nil {
		return false, false
	}
	return state != timeError && tx.Status&staUnsync == 0, true
}
