//go:build linux || darwin

package main

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

// giveTree gives a folder and everything in it to the service's account,
// as installing the service does for its data and recordings folders.
func giveTree(dir string) error { return chownTree(serviceUser, serviceUser, dir) }

// chownTree gives dir and everything in it to user and group. A folder
// that is the user's already is left as it is: chown -R changes a folder
// after everything in it, so the whole of it was given before, and going
// through every recording again would hold up each upgrade, which
// installs the service again, for minutes on a large disk.
func chownTree(user, group, dir string) error {
	if uid, err := accountUID(user); err == nil && ownedBy(dir, uid) {
		return nil
	}
	return runCmd("chown", "-R", user+":"+group, dir)
}

// accountUID returns the user number of an account.
func accountUID(name string) (int, error) {
	out, err := exec.Command("id", "-u", name).Output()
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(out)))
}

// ownedBy reports whether path belongs to the user numbered uid.
func ownedBy(path string, uid int) bool {
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == uid
}
