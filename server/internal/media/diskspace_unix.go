//go:build unix && !linux && !darwin

package media

// volumeStat reads the size and free space of the volume holding dir. A
// read-only mount is found by the write probe instead.
func volumeStat(dir string) (volumeSpace, error) {
	d, err := DiskSpace(dir)
	return volumeSpace{Total: d.Total, Free: d.Free}, err
}
