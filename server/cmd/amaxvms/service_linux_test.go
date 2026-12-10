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
	} {
		if !strings.Contains(unit, want) {
			t.Errorf("unit lacks %q:\n%s", want, unit)
		}
	}
}
