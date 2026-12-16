//go:build linux

package media

import (
	"os"
	"path/filepath"
	"testing"
)

// Volume ids on Linux (section 4.5): two folders on one file system share
// its device; ZFS datasets of one pool share the pool; a share mounted
// twice is one; a mount point with a space is read from the escaped list.
func TestVolumeIDsLinux(t *testing.T) {
	root := t.TempDir()
	dirs := map[string]string{}
	for _, n := range []string{"a", "b", "z1", "z2", "n1", "n2", "sp ace"} {
		dirs[n] = filepath.Join(root, n)
		if err := os.MkdirAll(dirs[n], 0o700); err != nil {
			t.Fatal(err)
		}
	}
	a, err := volumeInfo(dirs["a"])
	if err != nil {
		t.Fatal(err)
	}
	b, _ := volumeInfo(dirs["b"])
	if len(a.IDs) == 0 || !a.SharesWith(b) {
		t.Errorf("one file system: %v and %v", a.IDs, b.IDs)
	}

	mounts := filepath.Join(t.TempDir(), "mounts")
	list := "/dev/sda1 / ext4 rw 0 0\n" +
		"tank/video1 " + dirs["z1"] + " zfs rw 0 0\n" +
		"tank/video2 " + dirs["z2"] + " zfs rw 0 0\n" +
		"//NAS/video " + dirs["n1"] + " cifs rw 0 0\n" +
		"//nas/video " + dirs["n2"] + " cifs rw 0 0\n" +
		"/dev/sdb1 " + filepath.Join(root, `sp\040ace`) + " exfat rw 0 0\n"
	if err := os.WriteFile(mounts, []byte(list), 0o600); err != nil {
		t.Fatal(err)
	}
	old := mountsFile
	t.Cleanup(func() { mountsFile = old })
	mountsFile = mounts
	only := func(v VolumeInfo, prefix string) []string {
		var out []string
		for _, id := range v.IDs {
			if len(id) > len(prefix) && id[:len(prefix)] == prefix {
				out = append(out, id)
			}
		}
		return out
	}
	z1, _ := volumeInfo(dirs["z1"])
	z2, _ := volumeInfo(dirs["z2"])
	if got := only(z1, "zpool:"); len(got) != 1 || got[0] != "zpool:tank" || z1.FSType != "zfs" || !(VolumeInfo{IDs: got}).SharesWith(VolumeInfo{IDs: only(z2, "zpool:")}) {
		t.Errorf("zfs: %+v and %+v", z1, z2)
	}
	n1, _ := volumeInfo(dirs["n1"])
	n2, _ := volumeInfo(dirs["n2"])
	if !n1.Network || n1.Source != "//NAS/video" || only(n1, "share:")[0] != only(n2, "share:")[0] {
		t.Errorf("share: %+v and %+v", n1, n2)
	}
	sp, _ := volumeInfo(dirs["sp ace"])
	if sp.FSType != "exfat" || sp.Mount != dirs["sp ace"] || len(only(sp, "src:")) != 1 {
		t.Errorf("escaped mount point: %+v", sp)
	}
}
