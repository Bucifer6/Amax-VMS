package media

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Grant is the advice the app shows when the server can't write to a
// recording disk's folder (section 14.2 of
// docs/product/recording-disks-design.md). The server never gives itself
// rights: an administrator does, by running a command, mounting the disk
// another way, or giving rights on the network share.
type Grant struct {
	// Kind is GrantCommand, GrantMount or GrantShare.
	Kind string `json:"kind"`
	// Text says what to do.
	Text string `json:"text"`
	// Command is the line to copy: a command to run, or a mount line; it
	// may be empty for GrantShare.
	Command string `json:"command"`
}

// Kinds of Grant.
const (
	GrantCommand = "command"
	GrantMount   = "mount"
	GrantShare   = "share"
)

// ServiceAccount is the account the server runs as, as the advice names
// it.
type ServiceAccount struct {
	// Name is the account's name: amaxvms, or DOMAIN\name on Windows.
	Name string
	// UID and GID are its numbers on Linux and macOS.
	UID, GID string
	// Windows: Computer is this computer's name, Domain the domain it is
	// in ("" for a workgroup), and Virtual is true for a virtual, system or
	// network-service account, which reaches the network as the computer.
	Computer, Domain string
	Virtual          bool
}

// programPath is the server's own program, which the advice runs; tests
// replace it.
var programPath = os.Executable

// GrantFor is the advice for a recording disk at dir, on the volume v,
// that the server's account acct can't write to.
func GrantFor(dir string, v VolumeInfo, acct ServiceAccount) Grant {
	exe, err := programPath()
	if err != nil || exe == "" {
		exe = "amaxvms"
	}
	return grantFor(runtime.GOOS, exe, dir, v, acct)
}

// fsNames are file systems as people know them.
var fsNames = map[string]string{"exfat": "exFAT", "vfat": "FAT", "msdos": "FAT", "ntfs": "NTFS", "ntfs3": "NTFS", "fuseblk": "NTFS"}

func fsName(fs string) string {
	if n, ok := fsNames[strings.ToLower(fs)]; ok {
		return n
	}
	return fs
}

// shellQuote quotes s for a POSIX shell.
func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// shellWord is s as one word for a POSIX shell: as it is when it needs no
// quotes, else quoted.
func shellWord(s string) string {
	if s != "" && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789/._-+:,@%=") == "" {
		return s
	}
	return shellQuote(s)
}

func grantFor(goos, exe, dir string, v VolumeInfo, acct ServiceAccount) Grant {
	fs := strings.ToLower(v.FSType)
	user := acct.Name
	if user == "" {
		user = "amaxvms"
	}
	// "amaxvms add-disk", run as an administrator, makes the folder,
	// marks it and gives it to the server's account (section 14.1); the
	// disk then starts by itself. The Admin Tool's Give access does the
	// same.
	addDisk := func() Grant {
		return Grant{Kind: GrantCommand, Text: "The server can't write to this folder yet. On the server, run this as an administrator, or open the Amax Server Admin Tool and choose Give access. The disk is then used by itself within a minute:",
			Command: "sudo " + shellWord(exe) + " add-disk " + shellWord(dir)}
	}
	switch goos {
	case "windows":
		if v.Network || strings.HasPrefix(dir, `\\`) {
			switch {
			case acct.Virtual && acct.Domain == "":
				return Grant{Kind: GrantShare, Text: "This computer isn't in a domain, so the NAS can't know it. Set the Amax VMS service to log on as an account the NAS knows (in Services), then give that account Change rights on the share and Modify rights on the folder."}
			case acct.Virtual:
				return Grant{Kind: GrantShare, Text: fmt.Sprintf(`On the NAS, give the computer account %s\%s$ Change rights on the share and Modify rights on the folder.`,
					strings.ToUpper(acct.Domain), strings.ToUpper(acct.Computer))}
			}
			return Grant{Kind: GrantShare, Text: fmt.Sprintf("Give %s Change rights on the share and Modify rights on the folder.", user)}
		}
		return Grant{Kind: GrantCommand, Text: "The server can't write to this folder yet. On the server, run this in a Command Prompt opened as administrator, or open the Amax Server Admin Tool and choose Give access. The disk is then used by itself within a minute:",
			Command: fmt.Sprintf(`"%s" add-disk "%s"`, exe, dir)}
	case "darwin":
		switch fs {
		case "exfat", "msdos":
			return Grant{Kind: GrantMount, Text: "Disks formatted as exFAT or FAT can't give a folder to the server. In Finder, choose Get Info on the disk and tick Ignore ownership, or format the disk as APFS."}
		case "smbfs", "nfs", "afpfs", "webdav":
			return Grant{Kind: GrantShare, Text: "The server can write only to network folders mounted for the whole computer. Mount it with /etc/auto_master, as the README shows."}
		}
		return addDisk()
	}
	mount := v.Mount
	if mount == "" {
		mount = filepath.Dir(dir)
	}
	switch fs {
	case "vfat", "exfat", "ntfs", "ntfs3", "fuseblk", "msdos":
		src := v.Source
		if u := deviceUUID(src); u != "" {
			src = "UUID=" + u
		}
		kind := fs
		if fs == "fuseblk" {
			kind = "ntfs-3g"
		}
		return Grant{Kind: GrantMount,
			Text:    fmt.Sprintf("This disk's file system (%s) has no owners, so the folder can't be given to the server. Mount it with the server's account as owner, for example in /etc/fstab:", fsName(fs)),
			Command: fmt.Sprintf("%s %s %s uid=%s,gid=%s,umask=077,nofail 0 0", src, fstabPath(mount), kind, user, user)}
	case "cifs", "smb3":
		return Grant{Kind: GrantMount, Text: "Mount the share with the server's account as owner, for example:",
			Command: fmt.Sprintf("%s %s cifs credentials=/etc/amaxvms-nas,uid=%s,gid=%s,file_mode=0600,dir_mode=0700,soft,nofail,_netdev 0 0",
				fstabPath(v.Source), fstabPath(mount), user, user)}
	case "nfs", "nfs4":
		uid, gid := acct.UID, acct.GID
		if uid == "" {
			uid = "<uid>"
		}
		if gid == "" {
			gid = "<gid>"
		}
		return Grant{Kind: GrantShare, Text: fmt.Sprintf("On the NAS, let user id %s write to this folder (the %s account on this server), or export it with all_squash,anonuid=%s,anongid=%s. "+
			"Mount it with soft,timeo=50,retrans=2,nofail,_netdev.", uid, user, uid, gid)}
	}
	return addDisk()
}

// fstabPath escapes a space in a path for /etc/fstab.
func fstabPath(p string) string { return strings.ReplaceAll(p, " ", `\040`) }

// byUUID is where Linux lists the volumes by UUID; tests replace it.
var byUUID = "/dev/disk/by-uuid"

// deviceUUID is the UUID of the device dev (/dev/sdb1), for /etc/fstab; ""
// when it can't be found.
func deviceUUID(dev string) string {
	if !strings.HasPrefix(dev, "/dev/") {
		return ""
	}
	real, err := filepath.EvalSymlinks(dev)
	if err != nil {
		real = dev
	}
	entries, err := os.ReadDir(byUUID)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		link := filepath.Join(byUUID, e.Name())
		t, err := filepath.EvalSymlinks(link)
		if err != nil {
			// The link alone, as /dev/disk/by-uuid has it (../../sdb1).
			if t, err = os.Readlink(link); err == nil && !filepath.IsAbs(t) {
				t = filepath.Join(byUUID, t)
			}
		}
		if err == nil && filepath.Clean(t) == real {
			return e.Name()
		}
	}
	return ""
}
