package timesync

import (
	"errors"
	"testing"
	"time"
)

// The server's zone is given by its IANA name, which Go doesn't give for
// this computer's own zone ("Local").
func TestZoneName(t *testing.T) {
	env, link, file, valid := zoneEnv, zoneLink, zoneFile, zoneValidate
	t.Cleanup(func() { zoneEnv, zoneLink, zoneFile, zoneValidate = env, link, file, valid })
	known := map[string]bool{"Europe/London": true, "America/New_York": true, "Asia/Tokyo": true}
	zoneValidate = func(name string) bool { return known[name] }
	none := errors.New("none")
	set := func(tz, ln, f string) {
		zoneEnv = func() string { return tz }
		zoneLink = func() (string, error) {
			if ln == "" {
				return "", none
			}
			return ln, nil
		}
		zoneFile = func() ([]byte, error) {
			if f == "" {
				return nil, none
			}
			return []byte(f), nil
		}
	}

	if time.Local.String() != "Local" {
		t.Skipf("this computer's zone is named %q already", time.Local)
	}
	for _, c := range []struct{ tz, link, file, want string }{
		{"", "/usr/share/zoneinfo/Europe/London", "", "Europe/London"},
		{"", "../usr/share/zoneinfo/posix/Asia/Tokyo", "", "Asia/Tokyo"},
		{"", "/var/db/timezone/zoneinfo/America/New_York", "", "America/New_York"},
		{":America/New_York", "/usr/share/zoneinfo/Europe/London", "", "America/New_York"},
		{"/usr/share/zoneinfo/Asia/Tokyo", "", "", "Asia/Tokyo"},
		{"", "", "Europe/London\n", "Europe/London"},
		{"EST5EDT,M3.2.0,M11.1.0", "", "", "Local"},
		{"", "/etc/alternatives/localtime", "", "Local"},
		{"", "", "", "Local"},
	} {
		set(c.tz, c.link, c.file)
		if got := ZoneName(time.Local); got != c.want {
			t.Errorf("TZ %q, link %q, file %q: %q, want %q", c.tz, c.link, c.file, got, c.want)
		}
	}

	// A zone that isn't this computer's keeps its own name.
	set("", "/usr/share/zoneinfo/Europe/London", "")
	if got := ZoneName(time.UTC); got != "UTC" {
		t.Errorf("UTC: %q", got)
	}
	if loc, err := time.LoadLocation("Asia/Tokyo"); err == nil {
		if got := ZoneName(loc); got != "Asia/Tokyo" {
			t.Errorf("Tokyo: %q", got)
		}
	}
}
