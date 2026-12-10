//go:build windows

package media

import "golang.org/x/sys/windows"

// DiskSpace reports the size and free space of the disk holding dir.
func DiskSpace(dir string) (Disk, error) {
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return Disk{}, err
	}
	var free, total, totalFree uint64
	if err := windows.GetDiskFreeSpaceEx(p, &free, &total, &totalFree); err != nil {
		return Disk{}, err
	}
	return Disk{Total: total, Free: free}, nil
}
