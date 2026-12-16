//go:build !windows

package media

import "os/user"

// CurrentAccount is the account the server runs as.
func CurrentAccount() ServiceAccount {
	u, err := user.Current()
	if err != nil {
		return ServiceAccount{}
	}
	return ServiceAccount{Name: u.Username, UID: u.Uid, GID: u.Gid}
}
