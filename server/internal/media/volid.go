package media

import "strings"

// VolumeInfo is what the server can tell of the volume a folder is on
// (section 4.5 of docs/product/recording-disks-design.md): ids that are
// the same for two folders that share their free space, its file system
// and whether it is on the network.
type VolumeInfo struct {
	// IDs: two folders that have any id in common are on one volume, so
	// they share their free space. An id that can't be read is left out.
	IDs []string
	// FSType is the file system: ext4, ntfs, cifs, apfs, ...
	FSType string
	// Network is true for a folder on another computer (NFS, SMB, a UNC
	// path).
	Network bool
	// Source is the device or share the volume is mounted from, and Mount
	// where it is mounted; Options are its mount options (Linux).
	Source, Mount, Options string
}

// SharesWith reports whether v and o are one volume.
func (v VolumeInfo) SharesWith(o VolumeInfo) bool {
	for _, a := range v.IDs {
		for _, b := range o.IDs {
			if a == b {
				return true
			}
		}
	}
	return false
}

// networkFS are the file systems of folders on another computer.
var networkFS = map[string]bool{"nfs": true, "nfs4": true, "cifs": true, "smb3": true, "smbfs": true, "afpfs": true,
	"webdav": true, "fuse.sshfs": true, "9p": true, "ceph": true, "glusterfs": true, "fuse.glusterfs": true}

// isNetworkFS reports whether fsType is a network file system.
func isNetworkFS(fsType string) bool { return networkFS[strings.ToLower(fsType)] }

// VolumeOf tells what the server can of the volume dir is on, or the
// nearest folder above it that exists. Tests replace it.
var VolumeOf = func(dir string) (VolumeInfo, error) { return volumeInfo(existing(dir)) }
