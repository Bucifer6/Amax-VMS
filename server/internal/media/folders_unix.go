//go:build unix

package media

import (
	"os"
	"path/filepath"
	"syscall"
)

// osSystemFolders are the folders a recording disk added by an admin can't
// be in: those the operating system and its programs keep, and /tmp and
// /var/tmp, which the service's own view of the file system hides
// (PrivateTmp). The data folder may be in one (/var/lib/amaxvms,
// /Library/Application Support/Amax VMS).
func osSystemFolders() []string {
	return []string{
		"/etc", "/usr", "/bin", "/sbin", "/lib", "/lib32", "/lib64", "/libx32",
		"/boot", "/efi", "/dev", "/proc", "/sys", "/run", "/var", "/tmp", "/var/tmp", "/opt",
		"/root", "/snap", "/nix", "/private", "/System", "/Library", "/Applications",
		"/cores", "/Network",
	}
}

// osHomeFolders hold people's homes: a home itself, and its Library, are
// never a recording disk. A folder in a home may be.
func osHomeFolders() []string { return []string{"/home", "/Users"} }

// holderFolders hold disks or homes; they are not recording disks
// themselves.
var holderFolders = []string{"/", "/home", "/Users", "/mnt", "/media", "/Volumes", "/srv", "/data"}

// isMountRoot reports whether dir is a disk itself: the root, a folder
// that holds disks, or a mount point.
func isMountRoot(dir string) bool {
	dir = filepath.Clean(dir)
	for _, h := range holderFolders {
		if dir == h {
			return true
		}
	}
	fi, err := os.Stat(dir)
	if err != nil {
		return false // it is made in its parent's file system
	}
	up, err := os.Stat(filepath.Dir(dir))
	if err != nil {
		return false
	}
	a, ok1 := fi.Sys().(*syscall.Stat_t)
	b, ok2 := up.Sys().(*syscall.Stat_t)
	return ok1 && ok2 && a.Dev != b.Dev
}

// MappedDrive is for Windows' drive letters.
func MappedDrive(string) bool { return false }

// longPath is dir: only Windows has short names.
func longPath(dir string) string { return dir }
