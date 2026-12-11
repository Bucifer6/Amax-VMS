package main

import (
	"errors"
	"fmt"
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const (
	launchdLabel = "com.amaxvms.server"
	plistPath    = "/Library/LaunchDaemons/" + launchdLabel + ".plist"
)

func defaultServiceDataDir() string { return "/Library/Application Support/Amax VMS" }
func serviceBinDir() string         { return "/usr/local/amaxvms" }
func runningAsService() bool        { return false }
func runService([]string) error     { return errors.New("not a Windows service") }

func logHint(dataDir string) string {
	return "Its log: " + filepath.Join(dataDir, "amaxvms.log")
}

func checkAdmin() error {
	if os.Geteuid() != 0 {
		return errors.New("installing a service needs an administrator: run it with sudo")
	}
	return nil
}

func stopService() error {
	if _, err := os.Stat(plistPath); err != nil {
		return nil
	}
	// Not loaded is fine too.
	_ = exec.Command("launchctl", "bootout", "system/"+launchdLabel).Run()
	return nil
}

func installService(exe, dataDir, recDir string, args []string) error {
	for _, d := range []string{dataDir, recDir} {
		if d == "" {
			continue
		}
		if err := os.Chmod(d, 0o700); err != nil {
			return err
		}
	}
	args = append(args, "-log", filepath.Join(dataDir, "amaxvms.log"))
	if err := os.WriteFile(plistPath, []byte(launchdPlist(exe, dataDir, args)), 0o644); err != nil {
		return err
	}
	return runCmd("launchctl", "bootstrap", "system", plistPath)
}

func removeService() error {
	if _, err := os.Stat(plistPath); errors.Is(err, os.ErrNotExist) {
		return errors.New("the service is not installed")
	}
	_ = exec.Command("launchctl", "bootout", "system/"+launchdLabel).Run()
	return os.Remove(plistPath)
}

// launchdPlist is the launch daemon definition: started at boot, and
// started again if it stops.
func launchdPlist(exe, dataDir string, args []string) string {
	var b strings.Builder
	for _, a := range append([]string{exe}, args...) {
		fmt.Fprintf(&b, "\t\t<string>%s</string>\n", html.EscapeString(a))
	}
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>%s</string>
	<key>ProgramArguments</key>
	<array>
%s	</array>
	<key>WorkingDirectory</key>
	<string>%s</string>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<true/>
	<key>SoftResourceLimits</key>
	<dict>
		<key>NumberOfFiles</key>
		<integer>65536</integer>
	</dict>
</dict>
</plist>
`, launchdLabel, b.String(), html.EscapeString(dataDir))
}
