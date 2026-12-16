package media

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// mountHints is what mountWarning knows of the server's mounts beyond a
// volume's path (sections 14.5 and 14.7 of
// docs/product/recording-disks-design.md).
type mountHints struct {
	// udisks are the mount points udisks2 mounted on Linux
	// (uhelper=udisks2): a desktop's, for the person signed in.
	udisks map[string]bool
	// macAutomount: macOS mounts external disks without anyone logging
	// in (AutomountDisksWithoutUserLogin).
	macAutomount bool
}

// Where the hints come from; tests replace them.
var (
	// utabFile is where libmount keeps the options it adds to a mount,
	// such as uhelper=udisks2, which /proc/self/mounts does not show.
	utabFile = "/run/mount/utab"
	// macAutomountSet reads AutomountDisksWithoutUserLogin.
	macAutomountSet = func() bool {
		out, err := exec.Command("/usr/bin/defaults", "read",
			"/Library/Preferences/SystemConfiguration/autodiskmount", "AutomountDisksWithoutUserLogin").Output()
		if err != nil {
			return false // not set
		}
		v := strings.ToLower(strings.TrimSpace(string(out)))
		return v == "1" || v == "true" || v == "yes"
	}
)

// readMountHints reads the hints for goos.
func readMountHints(goos string) mountHints {
	var h mountHints
	switch goos {
	case "linux":
		h.udisks = udisksMounts(utabFile)
	case "darwin":
		h.macAutomount = macAutomountSet()
	}
	return h
}

// udisksMounts lists the mount points that a utab file (lines of
// KEY=value fields, such as "SRC=/dev/sdb1 TARGET=/media/sam/USB ROOT=/
// OPTS=uhelper=udisks2") says udisks2 mounted.
func udisksMounts(file string) map[string]bool {
	f, err := os.Open(file)
	if err != nil {
		return nil
	}
	defer f.Close()
	out := map[string]bool{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var target string
		udisks := false
		for _, field := range strings.Fields(sc.Text()) {
			k, v, _ := strings.Cut(field, "=")
			switch k {
			case "TARGET":
				target = unescapeMount(v)
			case "OPTS":
				for _, o := range strings.Split(v, ",") {
					if o == "uhelper=udisks2" {
						udisks = true
					}
				}
			}
		}
		if target != "" && udisks {
			out[filepath.ToSlash(filepath.Clean(target))] = true
		}
	}
	return out
}

// unescapeMount undoes the octal escapes of the mount tables (\040 for
// a space).
func unescapeMount(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+4 <= len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// mountWarning is why a volume mounted at path may be missing when the
// server starts; "" when it should not be. A Linux volume a desktop
// mounted (under /media or /run/media, or by udisks2) goes when the
// person signs out; a macOS volume under /Volumes is mounted only once
// someone logs in, unless the Mac is set to mount disks without a login.
func mountWarning(goos, path string, network bool, h mountHints) string {
	p := filepath.ToSlash(path)
	switch {
	case network:
		return MountNetwork
	case goos == "linux" && (strings.HasPrefix(p, "/media/") || strings.HasPrefix(p, "/run/media/") || h.udisks[filepath.ToSlash(filepath.Clean(path))]):
		return MountDesktop
	case goos == "darwin" && strings.HasPrefix(p, "/Volumes/") && !h.macAutomount:
		return MountMacOSLogin
	}
	return ""
}
