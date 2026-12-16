//go:build !linux

package media

import "os/exec"

// dieWithServer does nothing here: only Linux can have a process killed
// when the one that started it dies. The service manager stops what the
// service left (systemd's and launchd's do).
func dieWithServer(*exec.Cmd) {}
