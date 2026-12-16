package timesync

import (
	"os"
	"strings"
	"time"
)

// The places this computer's zone name is read from; tests replace them.
var (
	zoneEnv      = func() string { return os.Getenv("TZ") }
	zoneLink     = func() (string, error) { return os.Readlink("/etc/localtime") }
	zoneFile     = func() ([]byte, error) { return os.ReadFile("/etc/timezone") }
	zoneValidate = func(name string) bool { _, err := time.LoadLocation(name); return err == nil }
)

// ZoneName is loc's IANA name, such as "Europe/London". Go names this
// computer's own zone "Local", so for it the name is read where Linux and
// macOS keep it: TZ, the /etc/localtime link into the zone database, or
// /etc/timezone. Where none gives a known name, such as on Windows, it
// stays "Local".
func ZoneName(loc *time.Location) string {
	if loc != time.Local {
		return loc.String()
	}
	if name := time.Local.String(); name != "Local" {
		return name
	}
	if name := zoneFromPath(strings.TrimPrefix(zoneEnv(), ":")); name != "" {
		return name
	}
	if link, err := zoneLink(); err == nil {
		if name := zoneFromPath(link); name != "" {
			return name
		}
	}
	if b, err := zoneFile(); err == nil {
		if name := zoneFromPath(strings.TrimSpace(string(b))); name != "" {
			return name
		}
	}
	return "Local"
}

// zoneFromPath reads a zone name from a TZ value or a path into the zone
// database (".../zoneinfo/Europe/London"); empty when it names no known
// zone.
func zoneFromPath(s string) string {
	if i := strings.LastIndex(s, "zoneinfo/"); i >= 0 {
		s = s[i+len("zoneinfo/"):]
	}
	// "posix/" and "right/" are copies of the database with other leap
	// second rules; the name after them is the zone's.
	s = strings.TrimPrefix(strings.TrimPrefix(s, "posix/"), "right/")
	if s == "" || s == "Local" || strings.HasPrefix(s, "/") || !zoneValidate(s) {
		return ""
	}
	return s
}
