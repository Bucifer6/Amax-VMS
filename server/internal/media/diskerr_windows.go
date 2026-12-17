//go:build windows

package media

import (
	"errors"
	"syscall"

	"golang.org/x/sys/windows"
)

// errReadOnlyDisk is the error a write to a read-only disk gives.
var errReadOnlyDisk error = windows.ERROR_WRITE_PROTECT

// classifyErrno maps the errors of Windows file calls that section 4.1 of
// docs/product/recording-disks-design.md names to a disk state and
// reason.
func classifyErrno(err error) (state, reason string, ok bool) {
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return "", "", false
	}
	switch errno {
	case windows.ERROR_FILE_NOT_FOUND, windows.ERROR_PATH_NOT_FOUND, windows.ERROR_BAD_NETPATH, windows.ERROR_NOT_READY,
		windows.ERROR_BAD_NET_NAME:
		return DiskOffline, ReasonMissingFolder, true
	case windows.ERROR_WRITE_PROTECT:
		return DiskError, ReasonReadOnly, true
	case windows.ERROR_DEV_NOT_EXIST, windows.ERROR_NETNAME_DELETED, windows.ERROR_CRC, windows.ERROR_IO_DEVICE:
		return DiskError, ReasonIOError, true
	case windows.ERROR_DISK_FULL, windows.ERROR_HANDLE_DISK_FULL:
		return DiskFull, ReasonNoSpace, true
	case windows.ERROR_DISK_QUOTA_EXCEEDED:
		return DiskFull, ReasonQuota, true
	case windows.ERROR_ACCESS_DENIED:
		return DiskNoAccess, ReasonNoAccess, true
	}
	return "", "", false
}
