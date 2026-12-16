//go:build !linux

package main

import "os/exec"

// dieWithParent does nothing here: only Linux can kill a child when its
// parent ends.
func dieWithParent(*exec.Cmd) {}
