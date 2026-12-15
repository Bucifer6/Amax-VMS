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

// The installer runs install on an upgrade. For a daemon an earlier
// release ran as root, that keeps its settings, read from its plist, and
// writes a plist that runs it as the server's own account.
func TestUpgradeMovesARootDaemonAndKeepsItsSettings(t *testing.T) {
	old := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>com.amaxvms.server</string>
	<key>ProgramArguments</key>
	<array>
		<string>/usr/local/amaxvms/amaxvms</string>
		<string>serve</string>
		<string>-data</string>
		<string>/Volumes/Data/Amax VMS</string>
		<string>-listen</string>
		<string>:8443</string>
		<string>-retention-days</string>
		<string>90</string>
		<string>-recordings</string>
		<string>/Volumes/Video/amaxvms</string>
		<string>-log</string>
		<string>/Volumes/Data/Amax VMS/amaxvms.log</string>
	</array>
	<key>RunAtLoad</key>
	<true/>
</dict>
</plist>
`)
	if owner, err := plistString(old, "UserName"); err != nil || owner != "" {
		t.Fatalf("the old daemon's account: %q %v", owner, err)
	}
	words, err := plistArgs(old)
	if err != nil || len(words) < 2 || words[1] != "serve" {
		t.Fatalf("old arguments %q %v", words, err)
	}
	prev := words[1:]
	fs, _, _, _, _, _, _ := installFlags()
	if err := fs.Parse(nil); err != nil {
		t.Fatal(err)
	}
	args := reinstallArgs(fs, prev, parseServiceArgs("", prev).DataDir, "")
	c := parseServiceArgs(words[0], args)
	if c.DataDir != "/Volumes/Data/Amax VMS" || c.RecordingsDir != "/Volumes/Video/amaxvms" || c.Listen != ":8443" || c.RetentionDays != 90 {
		t.Fatalf("settings after the upgrade %+v", c)
	}
	p := []byte(launchdPlist(words[0], c.DataDir, append(args, "-log", c.DataDir+"/amaxvms.log")))
	if owner, err := plistString(p, "UserName"); err != nil || owner != serviceUser {
		t.Errorf("the upgraded daemon runs as %q, %v", owner, err)
	}
	got, err := plistArgs(p)
	if err != nil || strings.Count(strings.Join(got, " "), "-log") != 1 {
		t.Errorf("upgraded arguments %q %v", got, err)
	}
}
