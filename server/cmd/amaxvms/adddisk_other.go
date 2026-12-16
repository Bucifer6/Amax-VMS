//go:build !linux && !darwin

package main

import "github.com/Bucifer6/amax-vms/server/internal/media"

// accountOwns can't tell, on Windows, whether the service's account may
// write to a network folder: the share's own rights decide, so the tool
// gives the advice instead.
func accountOwns(media.ServiceAccount, string) bool { return false }
