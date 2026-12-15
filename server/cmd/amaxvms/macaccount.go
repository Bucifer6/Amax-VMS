package main

import (
	"errors"
	"strconv"
	"strings"
)

// The macOS service runs as a hidden system account of its own. These
// helpers choose its number; they live outside service_darwin.go so their
// tests run on every system.

// Hidden system accounts on macOS have numbers below 500, which keeps
// them off the login window. The server's account takes the first free
// one from systemIDFirst, clear of the low numbers macOS uses for itself.
const (
	systemIDFirst = 300
	systemIDLast  = 499
)

// dsclIDs reads the output of "dscl . -list /Users UniqueID" or
// "dscl . -list /Groups PrimaryGroupID": a name and a number on each line.
// Lines it can't read are skipped.
func dsclIDs(out string) map[string]int {
	ids := map[string]int{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) != 2 {
			continue
		}
		if n, err := strconv.Atoi(f[1]); err == nil {
			ids[f[0]] = n
		}
	}
	return ids
}

// freeSystemID picks a number no account and no group has, so the
// account and its group can share it.
func freeSystemID(users, groups map[string]int) (int, error) {
	taken := map[int]bool{}
	for _, n := range users {
		taken[n] = true
	}
	for _, n := range groups {
		taken[n] = true
	}
	for n := systemIDFirst; n <= systemIDLast; n++ {
		if !taken[n] {
			return n, nil
		}
	}
	return 0, errors.New("there is no free number for the server's account below 500")
}
