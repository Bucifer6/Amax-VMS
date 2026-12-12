//go:build !windows

package main

import "errors"

// tray is the Windows notification-area icon; other systems show the
// server's state in the Admin Tool.
func tray([]string) error {
	return errors.New("the tray icon is on Windows only for now; use amaxvms admin")
}
