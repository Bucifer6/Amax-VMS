//go:build !linux

package timesync

// ClockSynced reports whether a time service keeps this computer's clock
// in step. On this system it can't be told, so known is false.
func ClockSynced() (synced, known bool) {
	return false, false
}
