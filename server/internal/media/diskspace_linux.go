//go:build linux

package media

import "golang.org/x/sys/unix"

// volumeStat reads the size and free space of the volume holding dir, and
// whether it is mounted read-only.
func volumeStat(dir string) (volumeSpace, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err != nil {
		return volumeSpace{}, err
	}
	bs := uint64(st.Bsize)
	return volumeSpace{Total: uint64(st.Blocks) * bs, Free: uint64(st.Bavail) * bs, ReadOnly: st.Flags&unix.ST_RDONLY != 0}, nil
}
