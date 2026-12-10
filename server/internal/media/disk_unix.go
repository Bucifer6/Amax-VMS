//go:build unix

package media

import "golang.org/x/sys/unix"

// DiskSpace reports the size and free space of the disk holding dir.
func DiskSpace(dir string) (Disk, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err != nil {
		return Disk{}, err
	}
	// The field types differ between systems, hence the conversions.
	bs := uint64(st.Bsize)
	return Disk{Total: uint64(st.Blocks) * bs, Free: uint64(st.Bavail) * bs}, nil
}
