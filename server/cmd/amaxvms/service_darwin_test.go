package main

import (
	"strings"
	"testing"
)

func TestLaunchdPlist(t *testing.T) {
	p := launchdPlist("/usr/local/amaxvms/amaxvms", "/Library/Application Support/Amax VMS", []string{"serve", "-data", "/Library/Application Support/Amax VMS", "-listen", "a&b"})
	for _, want := range []string{
		"<string>com.amaxvms.server</string>",
		"<string>/usr/local/amaxvms/amaxvms</string>",
		"<string>/Library/Application Support/Amax VMS</string>",
		"<string>a&amp;b</string>",
		"<key>KeepAlive</key>",
		// The server runs as its own account, not as root.
		"<key>UserName</key>\n\t<string>_amaxvms</string>",
		"<key>GroupName</key>\n\t<string>_amaxvms</string>",
	} {
		if !strings.Contains(p, want) {
			t.Errorf("plist lacks %q:\n%s", want, p)
		}
	}
}

func TestPlistArgsReadBack(t *testing.T) {
	args := []string{"serve", "-data", "/Library/Application Support/Amax VMS", "-listen", ":7443", "-log", "a&b's.log"}
	got, err := plistArgs([]byte(launchdPlist("/usr/local/amaxvms/amaxvms", "/x", args)))
	if err != nil || len(got) != len(args)+1 || got[0] != "/usr/local/amaxvms/amaxvms" || got[len(got)-1] != "a&b's.log" {
		t.Errorf("%q %v", got, err)
	}
}

// Restoring a backup in the Admin Tool gives the files to the account
// the service runs as: none for a service installed by a release that
// ran it as root, whose account doesn't exist yet.
func TestPlistString(t *testing.T) {
	p := []byte(launchdPlist("/usr/local/amaxvms/amaxvms", "/x", []string{"serve"}))
	for key, want := range map[string]string{"UserName": "_amaxvms", "GroupName": "_amaxvms", "Label": "com.amaxvms.server", "NumberOfFiles": "", "RunAtLoad": ""} {
		if got, err := plistString(p, key); err != nil || got != want {
			t.Errorf("plistString(%s) = %q, %v; want %q", key, got, err, want)
		}
	}
	old := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>com.amaxvms.server</string>
	<key>ProgramArguments</key>
	<array>
		<string>/usr/local/amaxvms/amaxvms</string>
		<string>serve</string>
	</array>
</dict>
</plist>
`)
	if got, err := plistString(old, "UserName"); err != nil || got != "" {
		t.Errorf("a root service's account: %q, %v", got, err)
	}
}
