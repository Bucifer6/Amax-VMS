package recordings

import (
	"errors"
	"syscall"
)

// wsaeaddrinuse is WSAEADDRINUSE, which Go does not map to
// syscall.EADDRINUSE on Windows.
const wsaeaddrinuse = syscall.Errno(10048)

func isAddrInUse(err error) bool {
	return errors.Is(err, wsaeaddrinuse) || errors.Is(err, syscall.EADDRINUSE)
}
