package main

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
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

// systemService is the launch daemon, for the Admin Tool.
type systemService struct{}

func elevate([]string) (bool, error) { return false, nil }

func (systemService) State() (svcState, error) {
	if _, err := os.Stat(plistPath); err != nil {
		return svcState{Detail: "not installed"}, nil
	}
	out, err := exec.Command("launchctl", "print", "system/"+launchdLabel).Output()
	if err != nil {
		return svcState{Installed: true, Detail: "stopped"}, nil
	}
	running := strings.Contains(string(out), "state = running")
	detail := "starting"
	if running {
		detail = "running"
	}
	return svcState{Installed: true, Running: running, Detail: detail}, nil
}

func (systemService) Control(action string) error {
	loaded := exec.Command("launchctl", "print", "system/"+launchdLabel).Run() == nil
	switch action {
	case "stop":
		if !loaded {
			return nil
		}
		return runCmd("launchctl", "bootout", "system/"+launchdLabel)
	case "start":
		if loaded {
			return runCmd("launchctl", "kickstart", "system/"+launchdLabel)
		}
		return runCmd("launchctl", "bootstrap", "system", plistPath)
	default:
		if loaded {
			return runCmd("launchctl", "kickstart", "-k", "system/"+launchdLabel)
		}
		return runCmd("launchctl", "bootstrap", "system", plistPath)
	}
}

func (systemService) Definition() (string, []string, error) {
	b, err := os.ReadFile(plistPath)
	if err != nil {
		return "", nil, err
	}
	words, err := plistArgs(b)
	if err != nil {
		return "", nil, err
	}
	if len(words) == 0 {
		return "", nil, errors.New("the service file has no program")
	}
	return words[0], words[1:], nil
}

func (systemService) Apply(exe, dataDir, recDir string, args []string) error {
	if err := stopService(); err != nil {
		return err
	}
	return installService(exe, dataDir, recDir, args)
}

func (systemService) Logs(dataDir string, lines int) (string, error) {
	return tailFile(filepath.Join(dataDir, "amaxvms.log"), lines)
}

func (systemService) Own(string) error { return nil }

// plistArgs reads ProgramArguments from a launchd plist.
func plistArgs(b []byte) ([]string, error) {
	d := xml.NewDecoder(bytes.NewReader(b))
	var words []string
	lastKey, inArgs, depth := "", false, 0
	for {
		tok, err := d.Token()
		if err == io.EOF {
			return words, nil
		}
		if err != nil {
			return nil, err
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			if ee, ok := tok.(xml.EndElement); ok && inArgs && ee.Name.Local == "array" {
				depth--
				if depth == 0 {
					return words, nil
				}
			}
			continue
		}
		switch se.Name.Local {
		case "key":
			var k string
			if err := d.DecodeElement(&k, &se); err != nil {
				return nil, err
			}
			lastKey = k
		case "array":
			if lastKey == "ProgramArguments" {
				inArgs = true
				depth++
			}
		case "string":
			var v string
			if err := d.DecodeElement(&v, &se); err != nil {
				return nil, err
			}
			if inArgs {
				words = append(words, v)
			}
		}
	}
}
