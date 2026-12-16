package media

import (
	"os/exec"
	"syscall"
)

// dieWithServer has the system kill cmd's process when the server dies.
// The signal comes when the thread that started it ends; Go ends a thread
// only when a goroutine locked to it returns, which the server's never
// does, so it comes when the server dies.
func dieWithServer(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
}
