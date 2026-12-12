//go:build !windows

package main

// hideConsole is for Windows, where the tool starts with a console window.
func hideConsole() {}
