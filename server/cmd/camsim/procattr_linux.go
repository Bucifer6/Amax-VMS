package main

import (
	"os/exec"
	"syscall"
)

// dieWithParent has Linux kill MediaMTX when camsim ends without a chance
// to stop it (kill -9, a crash).
func dieWithParent(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
}
