//go:build windows

package media

import (
	"fmt"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// volumeInfo reads dir's volume: a local volume's GUID, or for a network
// share (\\server\share) the server's name and the share's volume serial
// number. When that can't be read the id is the share itself, which
// matches no other share: it never fails the Add.
func volumeInfo(dir string) (VolumeInfo, error) {
	var v VolumeInfo
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return v, err
	}
	buf := make([]uint16, windows.MAX_PATH+1)
	if err := windows.GetVolumePathName(p, &buf[0], uint32(len(buf))); err != nil {
		return v, err
	}
	root := windows.UTF16ToString(buf)
	v.Mount = root
	rootp, _ := windows.UTF16PtrFromString(root)
	var serial, flags uint32
	fsName := make([]uint16, windows.MAX_PATH+1)
	infoErr := windows.GetVolumeInformation(rootp, nil, 0, &serial, nil, &flags, &fsName[0], uint32(len(fsName)))
	if infoErr == nil {
		v.FSType = strings.ToLower(windows.UTF16ToString(fsName))
	}
	if strings.HasPrefix(root, `\\`) {
		v.Network = true
		server, share, _ := strings.Cut(strings.TrimPrefix(root, `\\`), `\`)
		share = strings.TrimSuffix(share, `\`)
		v.Source = `\\` + server + `\` + share
		if infoErr == nil {
			v.IDs = append(v.IDs, fmt.Sprintf("unc:%s:%08x", strings.ToLower(server), serial))
		} else {
			v.IDs = append(v.IDs, fmt.Sprintf(`unc:%s\%s`, strings.ToLower(server), strings.ToLower(share)))
		}
		return v, nil
	}
	if windows.GetDriveType(rootp) == windows.DRIVE_REMOTE {
		v.Network = true
	}
	guid := make([]uint16, 64)
	if windows.GetVolumeNameForVolumeMountPoint(rootp, &guid[0], uint32(len(guid))) == nil {
		v.IDs = append(v.IDs, "vol:"+strings.ToLower(windows.UTF16ToString(guid)))
	} else {
		v.IDs = append(v.IDs, "root:"+strings.ToLower(filepath.Clean(root)))
	}
	v.Source = v.IDs[len(v.IDs)-1]
	return v, nil
}
