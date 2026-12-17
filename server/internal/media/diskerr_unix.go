//go:build unix

package media

import (
	"errors"
	"syscall"
)

// errReadOnlyDisk is the error a write to a read-only disk gives.
var errReadOnlyDisk error = syscall.EROFS

// classifyErrno maps the errors of Unix file calls that section 4.1 of
// docs/product/recording-disks-design.md names to a disk state and
// reason.
func classifyErrno(err error) (state, reason string, ok bool) {
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return "", "", false
	}
	switch errno {
	case syscall.ENOENT:
		return DiskOffline, ReasonMissingFolder, true
	case syscall.EROFS:
		return DiskError, ReasonReadOnly, true
	case syscall.EIO, syscall.ENXIO, syscall.ENODEV, syscall.ESTALE:
		return DiskError, ReasonIOError, true
	case syscall.ENOSPC:
		return DiskFull, ReasonNoSpace, true
	case syscall.EDQUOT:
		return DiskFull, ReasonQuota, true
	case syscall.EACCES, syscall.EPERM:
		return DiskNoAccess, ReasonNoAccess, true
	}
	return "", "", false
}
