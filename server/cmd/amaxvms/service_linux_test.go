package main

import (
	"strings"
	"testing"
)

func TestSystemdUnit(t *testing.T) {
	unit := systemdUnit("/opt/amaxvms/amaxvms", "/srv/cctv 100%", serviceArgs("/srv/cctv 100%", ":7443", 30, 0))
	for _, want := range []string{
		`ExecStart=/opt/amaxvms/amaxvms serve -data "/srv/cctv 100%%" -listen :7443 -retention-days 30`,
		"User=amaxvms",
		"WorkingDirectory=/srv/cctv 100%%",
		`ReadWritePaths="/srv/cctv 100%%"`,
		"Restart=on-failure",
		"WantedBy=multi-user.target",
		// Started once the clock is set, where the system says when that is.
		"After=network-online.target time-sync.target",
	} {
		if !strings.Contains(unit, want) {
			t.Errorf("unit lacks %q:\n%s", want, unit)
		}
	}
}

func TestSystemdUnitRecordingsDisk(t *testing.T) {
	unit := systemdUnit("/opt/amaxvms/amaxvms", "/var/lib/amaxvms", nil, "/mnt/video")
	if !strings.Contains(unit, "ReadWritePaths=/var/lib/amaxvms /mnt/video\n") {
		t.Errorf("recordings disk not writable:\n%s", unit)
	}
}

func TestUnitExecReadsBack(t *testing.T) {
	args := []string{"serve", "-data", "/srv/amax data", "-listen", ":7443", "-recordings", `/mnt/50% "video"`}
	exe, got, err := unitExec(systemdUnit("/opt/amaxvms/amaxvms", "/srv/amax data", args, "/mnt/video"))
	if err != nil || exe != "/opt/amaxvms/amaxvms" || strings.Join(got, "|") != strings.Join(args, "|") {
		t.Errorf("%q %q %v", exe, got, err)
	}
}

// A line break in a path given to the service can't add lines to its
// definition, and the path reads back as it was.
func TestSystemdQuoteEscapesControlCharacters(t *testing.T) {
	evil := "/var/lib/amaxvms/x\nExecStartPre=+/var/lib/amaxvms/x.sh"
	args := []string{"serve", "-data", "/var/lib/amaxvms", "-recordings", evil + "\r\t\x7f"}
	unit := systemdUnit("/opt/amaxvms/amaxvms", "/var/lib/amaxvms", args, evil)
	for _, l := range strings.Split(unit, "\n") {
		if strings.HasPrefix(l, "ExecStartPre") || strings.Contains(l, "\r") {
			t.Errorf("unit has a line of its own: %q\n%s", l, unit)
		}
	}
	exe, got, err := unitExec(unit)
	if err != nil || exe != "/opt/amaxvms/amaxvms" || strings.Join(got, "|") != strings.Join(args, "|") {
		t.Errorf("read back %q %q %v", exe, got, err)
	}
}
