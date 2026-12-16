//go:build darwin

package media

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// reAPFS is an APFS volume's device; its container is the disk before the
// slice.
var reAPFS = regexp.MustCompile(`^/dev/(disk[0-9]+)s[0-9]+`)

// volumeInfo reads dir's volume: its device number, file system id, and
// for APFS the container, whose volumes share their space.
func volumeInfo(dir string) (VolumeInfo, error) {
	var v VolumeInfo
	fi, err := os.Stat(dir)
	if err != nil {
		return v, err
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		v.IDs = append(v.IDs, fmt.Sprintf("dev:%d", st.Dev))
	}
	var sf unix.Statfs_t
	if err := unix.Statfs(dir, &sf); err != nil {
		return v, nil
	}
	if sf.Fsid.Val[0] != 0 || sf.Fsid.Val[1] != 0 {
		v.IDs = append(v.IDs, fmt.Sprintf("fsid:%x:%x", uint32(sf.Fsid.Val[0]), uint32(sf.Fsid.Val[1])))
	}
	v.FSType = unix.ByteSliceToString(sf.Fstypename[:])
	v.Source = unix.ByteSliceToString(sf.Mntfromname[:])
	v.Mount = unix.ByteSliceToString(sf.Mntonname[:])
	v.Network = isNetworkFS(v.FSType)
	if m := reAPFS.FindStringSubmatch(v.Source); m != nil && v.FSType == "apfs" {
		v.IDs = append(v.IDs, "apfs:"+m[1])
	} else if v.Network {
		v.IDs = append(v.IDs, "share:"+strings.ToLower(v.Source))
	}
	return v, nil
}
