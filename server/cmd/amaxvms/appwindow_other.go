//go:build !linux

package main

import "os/exec"

// runAsDesktopUser is for Linux, where sudo runs the tool as root and
// Chrome and Edge won't open a window as root. Elsewhere the window runs
// as the tool does, and the profile goes in the usual cache folder.
func runAsDesktopUser(c *exec.Cmd) string { return "" }
