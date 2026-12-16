//go:build windows

package media

import "golang.org/x/sys/windows"

// volumeStat reads the size and free space of the volume holding dir, and
// whether it is read-only.
func volumeStat(dir string) (volumeSpace, error) {
	d, err := DiskSpace(dir)
	if err != nil {
		return volumeSpace{}, err
	}
	out := volumeSpace{Total: d.Total, Free: d.Free}
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return out, nil
	}
	root := make([]uint16, windows.MAX_PATH+1)
	if windows.GetVolumePathName(p, &root[0], uint32(len(root))) != nil {
		return out, nil
	}
	var flags uint32
	if windows.GetVolumeInformation(&root[0], nil, 0, nil, nil, &flags, nil, 0) == nil {
		out.ReadOnly = flags&windows.FILE_READ_ONLY_VOLUME != 0
	}
	return out, nil
}
