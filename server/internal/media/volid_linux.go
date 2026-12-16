//go:build linux

package media

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// mountsFile lists the mounts; tests replace it.
var mountsFile = "/proc/self/mounts"

// volumeInfo reads dir's volume: its device number (st_dev), file system
// id (f_fsid), and from the mount list the device it is mounted from, a
// ZFS dataset's pool and a mergerfs pool's branches.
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
	if unix.Statfs(dir, &sf) == nil && (sf.Fsid.Val[0] != 0 || sf.Fsid.Val[1] != 0) {
		v.IDs = append(v.IDs, fmt.Sprintf("fsid:%x:%x", uint32(sf.Fsid.Val[0]), uint32(sf.Fsid.Val[1])))
	}
	m, ok := mountOf(dir)
	if !ok {
		return v, nil
	}
	v.FSType, v.Source, v.Mount, v.Options = m.fsType, m.source, m.dir, m.options
	v.Network = isNetworkFS(m.fsType)
	switch {
	case m.fsType == "zfs":
		pool, _, _ := strings.Cut(m.source, "/")
		v.IDs = append(v.IDs, "zpool:"+pool)
	case m.fsType == "fuse.mergerfs":
		// Any branch shared with another folder shares its space.
		for _, b := range strings.Split(m.source, ":") {
			if bi, err := os.Stat(b); err == nil {
				if st, ok := bi.Sys().(*syscall.Stat_t); ok {
					v.IDs = append(v.IDs, fmt.Sprintf("dev:%d", st.Dev))
				}
			}
		}
	case strings.HasPrefix(m.source, "/dev/"):
		src := m.source
		if real, err := filepath.EvalSymlinks(src); err == nil {
			src = real
		}
		v.IDs = append(v.IDs, "src:"+src)
	case v.Network:
		v.IDs = append(v.IDs, "share:"+strings.ToLower(m.source))
	}
	return v, nil
}

// mountEntry is one line of the mount list.
type mountEntry struct{ source, dir, fsType, options string }

// mountOf finds the mount dir is on: the one with the longest mount point
// that holds it.
func mountOf(dir string) (mountEntry, bool) {
	f, err := os.Open(mountsFile)
	if err != nil {
		return mountEntry{}, false
	}
	defer f.Close()
	var best mountEntry
	found := false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 4 {
			continue
		}
		m := mountEntry{source: unescapeMount(fields[0]), dir: unescapeMount(fields[1]), fsType: fields[2], options: fields[3]}
		if (m.dir == "/" || inside(dir, m.dir)) && (!found || len(m.dir) >= len(best.dir)) {
			best, found = m, true
		}
	}
	return best, found
}
