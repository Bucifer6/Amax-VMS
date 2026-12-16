//go:build windows

package media

import (
	"os"
	"os/user"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// CurrentAccount is the account the server runs as, with the domain this
// computer is in, for the advice on network shares.
func CurrentAccount() ServiceAccount {
	var a ServiceAccount
	if u, err := user.Current(); err == nil {
		a.Name = u.Username
		dom, _, _ := strings.Cut(strings.ToUpper(u.Username), `\`)
		a.Virtual = dom == "NT SERVICE" || dom == "NT AUTHORITY"
	}
	a.Computer, _ = os.Hostname()
	if i := strings.IndexByte(a.Computer, '.'); i > 0 {
		a.Computer = a.Computer[:i]
	}
	var name *uint16
	var kind uint32
	if windows.NetGetJoinInformation(nil, &name, &kind) == nil {
		if kind == windows.NetSetupDomainName && name != nil {
			a.Domain = windows.UTF16PtrToString(name)
		}
		if name != nil {
			windows.NetApiBufferFree((*byte)(unsafe.Pointer(name)))
		}
	}
	return a
}
