package media

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The advice for each file system and account (section 14.2).
func TestGrantFor(t *testing.T) {
	byID := t.TempDir()
	if err := os.Symlink("/dev/sdb1", filepath.Join(byID, "1234-ABCD")); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	old := byUUID
	t.Cleanup(func() { byUUID = old })
	byUUID = byID
	linux := ServiceAccount{Name: "amaxvms", UID: "998", GID: "997"}
	exfatSource := "UUID=1234-ABCD"
	if runtime.GOOS == "windows" {
		// /dev/disk/by-uuid holds Linux's links, which Windows can't follow.
		exfatSource = "/dev/sdb1"
	}
	for _, c := range []struct {
		name, goos, exe, dir string
		v                    VolumeInfo
		acct                 ServiceAccount
		kind                 string
		text, command        string
	}{
		{"linux ext4", "linux", "/usr/bin/amaxvms", "/mnt/video2/amaxvms", VolumeInfo{FSType: "ext4"}, linux, GrantCommand,
			"run this as an administrator, or open the Amax Server Admin Tool and choose Give access", "sudo /usr/bin/amaxvms add-disk /mnt/video2/amaxvms"},
		{"linux quote", "linux", "/usr/bin/amaxvms", "/mnt/it's", VolumeInfo{FSType: "xfs"}, linux, GrantCommand, "", `sudo /usr/bin/amaxvms add-disk '/mnt/it'\''s'`},
		{"linux unknown file system", "linux", "/usr/bin/amaxvms", "/mnt/v", VolumeInfo{}, ServiceAccount{}, GrantCommand, "within a minute", "sudo /usr/bin/amaxvms add-disk /mnt/v"},
		{"linux exfat", "linux", "/usr/bin/amaxvms", "/mnt/video2/amaxvms", VolumeInfo{FSType: "exfat", Source: "/dev/sdb1", Mount: "/mnt/video2"}, linux, GrantMount,
			"file system (exFAT) has no owners", exfatSource + " /mnt/video2 exfat uid=amaxvms,gid=amaxvms,umask=077,nofail 0 0"},
		{"linux ntfs-3g", "linux", "/usr/bin/amaxvms", "/mnt/usb disk/v", VolumeInfo{FSType: "fuseblk", Source: "/dev/sdc1", Mount: "/mnt/usb disk"}, linux, GrantMount,
			"(NTFS)", `/dev/sdc1 /mnt/usb\040disk ntfs-3g uid=amaxvms`},
		{"linux cifs", "linux", "/usr/bin/amaxvms", "/mnt/nas/v", VolumeInfo{FSType: "cifs", Network: true, Source: "//nas/video", Mount: "/mnt/nas"}, linux, GrantMount,
			"Mount the share", "//nas/video /mnt/nas cifs credentials=/etc/amaxvms-nas,uid=amaxvms,gid=amaxvms,file_mode=0600,dir_mode=0700,soft,nofail,_netdev 0 0"},
		{"linux nfs", "linux", "/usr/bin/amaxvms", "/mnt/nas/v", VolumeInfo{FSType: "nfs4", Network: true}, linux, GrantShare,
			"let user id 998 write to this folder (the amaxvms account on this server), or export it with all_squash,anonuid=998,anongid=997", ""},
		{"macos apfs", "darwin", "/Library/Application Support/Amax VMS/amaxvms", "/Volumes/Video2/Amax VMS Recordings", VolumeInfo{FSType: "apfs"},
			ServiceAccount{Name: "_amaxvms"}, GrantCommand, "Give access", "sudo '/Library/Application Support/Amax VMS/amaxvms' add-disk '/Volumes/Video2/Amax VMS Recordings'"},
		{"macos exfat", "darwin", "/x/amaxvms", "/Volumes/USB/v", VolumeInfo{FSType: "exfat"}, ServiceAccount{}, GrantMount, "tick Ignore ownership", ""},
		{"macos smb", "darwin", "/x/amaxvms", "/Volumes/nas/v", VolumeInfo{FSType: "smbfs", Network: true}, ServiceAccount{}, GrantShare, "/etc/auto_master", ""},
		{"windows ntfs", "windows", `C:\Program Files\Amax VMS\amaxvms.exe`, `E:\Amax VMS Recordings`, VolumeInfo{FSType: "NTFS"},
			ServiceAccount{Name: `NT SERVICE\amaxvms`, Virtual: true}, GrantCommand, "Command Prompt opened as administrator",
			`"C:\Program Files\Amax VMS\amaxvms.exe" add-disk "E:\Amax VMS Recordings"`},
		{"windows ntfs, no account", "windows", `C:\x\amaxvms.exe`, `E:\v`, VolumeInfo{FSType: "NTFS"},
			ServiceAccount{}, GrantCommand, "Give access", `"C:\x\amaxvms.exe" add-disk "E:\v"`},
		{"windows unc, domain", "windows", `C:\x\amaxvms.exe`, `\\nas\video\vms`, VolumeInfo{Network: true},
			ServiceAccount{Name: `NT SERVICE\amaxvms`, Virtual: true, Computer: "vms01", Domain: "corp"}, GrantShare, `give the computer account CORP\VMS01$ Change rights`, ""},
		{"windows unc, workgroup", "windows", `C:\x\amaxvms.exe`, `\\nas\video\vms`, VolumeInfo{Network: true},
			ServiceAccount{Name: `NT SERVICE\amaxvms`, Virtual: true, Computer: "vms01"}, GrantShare, "isn't in a domain", ""},
		{"windows unc, named account", "windows", `C:\x\amaxvms.exe`, `\\nas\video\vms`, VolumeInfo{Network: true},
			ServiceAccount{Name: `CORP\svc-vms`, Computer: "vms01", Domain: "corp"}, GrantShare, `Give CORP\svc-vms Change rights on the share`, ""},
	} {
		g := grantFor(c.goos, c.exe, c.dir, c.v, c.acct)
		if g.Kind != c.kind || !strings.Contains(g.Text, c.text) || !strings.Contains(g.Command, c.command) {
			t.Errorf("%s: %+v", c.name, g)
		}
	}
}
