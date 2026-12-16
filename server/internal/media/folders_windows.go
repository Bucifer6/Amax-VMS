//go:build windows

package media

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// osSystemFolders are the folders a recording disk added by an admin can't
// be in: Windows itself, the program folders and ProgramData, which holds
// the data folder (that one may be used).
func osSystemFolders() []string {
	var out []string
	for _, v := range []string{"SystemRoot", "ProgramFiles", "ProgramFiles(x86)", "ProgramData"} {
		if p := os.Getenv(v); p != "" {
			out = append(out, filepath.Clean(p))
		}
	}
	return out
}

// osHomeFolders hold people's homes (C:\Users): a home itself is never a
// recording disk. A folder in a home may be.
func osHomeFolders() []string {
	drive := os.Getenv("SystemDrive")
	if drive == "" {
		drive = "C:"
	}
	return []string{drive + `\Users`}
}

// isMountRoot reports whether dir is a disk itself: a drive's root, a
// share's root, or a folder another volume is mounted on.
func isMountRoot(dir string) bool {
	dir = filepath.Clean(dir)
	vol := filepath.VolumeName(dir)
	if rest := strings.Trim(strings.TrimPrefix(dir, vol), `\/`); rest == "" {
		return true
	}
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return false
	}
	root := make([]uint16, windows.MAX_PATH+1)
	if windows.GetVolumePathName(p, &root[0], uint32(len(root))) != nil {
		return false
	}
	return strings.EqualFold(strings.TrimRight(windows.UTF16ToString(root), `\`), strings.TrimRight(dir, `\`))
}

// MappedDrive reports whether dir is on a drive letter that is mapped to
// a network share, or that the service can't see at all (a letter mapped
// by a person is not seen by the service): a network folder must be
// given by its full network path.
func MappedDrive(dir string) bool {
	vol := filepath.VolumeName(dir)
	if len(vol) != 2 || vol[1] != ':' {
		return false
	}
	p, err := windows.UTF16PtrFromString(vol + `\`)
	if err != nil {
		return false
	}
	switch windows.GetDriveType(p) {
	case windows.DRIVE_REMOTE, windows.DRIVE_NO_ROOT_DIR:
		return true
	}
	return false
}

// longPath expands 8.3 short names (C:\PROGRA~1) to their long form, so
// that a path is not taken for a link only because filepath.EvalSymlinks
// gives the long form back. It returns dir as it is when that fails.
func longPath(dir string) string {
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return dir
	}
	buf := make([]uint16, 260)
	for {
		n, err := windows.GetLongPathName(p, &buf[0], uint32(len(buf)))
		if err != nil || n == 0 {
			return dir
		}
		if int(n) < len(buf) {
			return windows.UTF16ToString(buf[:n])
		}
		buf = make([]uint16, n)
	}
}
