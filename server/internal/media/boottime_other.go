//go:build !linux && !darwin && !windows

package media

import "time"

// sinceBoot has no clock that goes on while the computer sleeps here.
func sinceBoot() (time.Duration, bool) { return 0, false }
