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
	} {
		if !strings.Contains(p, want) {
			t.Errorf("plist lacks %q:\n%s", want, p)
		}
	}
}
