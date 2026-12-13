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
