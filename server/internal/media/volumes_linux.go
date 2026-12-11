package media

import (
	"bufio"
	"os"
	"strings"
)

const recordingsFolderName = "amaxvms-recordings"

// realFS are the file systems that hold data on a disk, not in memory.
var realFS = map[string]bool{"ext2": true, "ext3": true, "ext4": true, "xfs": true, "btrfs": true, "zfs": true,
	"f2fs": true, "jfs": true, "ntfs": true, "ntfs3": true, "fuseblk": true, "exfat": true, "vfat": true, "nfs": true, "nfs4": true, "cifs": true}

func volumes() []Volume {
	f, err := os.Open("/proc/self/mounts")
	if err != nil {
		return []Volume{{Path: "/", System: true}}
	}
	defer f.Close()
	return parseMounts(bufio.NewScanner(f))
}

// parseMounts reads /proc/self/mounts: the root disk and disks mounted
// under /mnt, /media, /srv, /data and /video, one entry per device.
func parseMounts(sc *bufio.Scanner) []Volume {
	var out []Volume
	seen := map[string]bool{}
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 3 || !realFS[f[2]] || seen[f[0]] {
			continue
		}
		dir := strings.ReplaceAll(f[1], `\040`, " ")
		root := dir == "/"
		ok := root
		for _, p := range []string{"/mnt/", "/media/", "/srv", "/data", "/video", "/var/lib/amaxvms"} {
			if dir == strings.TrimSuffix(p, "/") || strings.HasPrefix(dir, strings.TrimSuffix(p, "/")+"/") {
				ok = true
			}
		}
		if !ok {
			continue
		}
		seen[f[0]] = true
		v := Volume{Path: dir, System: root}
		if root {
			v.Label = "System disk"
		}
		out = append(out, v)
	}
	return out
}
