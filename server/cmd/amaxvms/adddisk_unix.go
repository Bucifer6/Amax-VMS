//go:build linux || darwin

package main

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"

	"github.com/Bucifer6/amax-vms/server/internal/media"
)

// unixAccount is the account name, with its user and group numbers, for
// the advice on network and owner-less disks.
func unixAccount(name string) media.ServiceAccount {
	a := media.ServiceAccount{Name: name}
	if out, err := exec.Command("id", "-u", name).Output(); err == nil {
		a.UID = strings.TrimSpace(string(out))
	}
	if out, err := exec.Command("id", "-g", name).Output(); err == nil {
		a.GID = strings.TrimSpace(string(out))
	}
	return a
}

// accountOwns reports whether path belongs to the account acct: on a disk
// with no owners of its own (exFAT, a network share), whether it was
// mounted with the account as owner, so the server can write there.
func accountOwns(acct media.ServiceAccount, path string) bool {
	uid, err := strconv.Atoi(acct.UID)
	if err != nil {
		return false
	}
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == uid
}
