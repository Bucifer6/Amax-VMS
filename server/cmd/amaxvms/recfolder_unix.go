//go:build linux || darwin

package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/Bucifer6/amax-vms/server/internal/media"
)

// systemDirs are folders that install never gives the service's account,
// nor anything in them, whatever the recordings-folder file says. A data
// folder in one of them (/var/lib/amaxvms, /Library/Application Support)
// may still hold the recordings folder.
var systemDirs = []string{
	"/etc", "/usr", "/bin", "/sbin", "/lib", "/lib32", "/lib64", "/libx32",
	"/boot", "/efi", "/dev", "/proc", "/sys", "/run", "/var", "/tmp", "/opt",
	"/root", "/snap", "/nix", "/private", "/System", "/Library", "/Applications",
	"/cores", "/Network",
}

// holderDirs hold users' homes or other disks: they themselves are never
// given, nor is a home in /home or /Users, nor its Library. A folder on a
// disk in them, such as /mnt/video/amaxvms-recordings, may be.
var holderDirs = []string{"/home", "/Users", "/mnt", "/media", "/Volumes"}

// chosenRecordings returns the recordings folder picked at first-run
// setup (shown, "" for none), and the folder that install, run as root,
// may give the service's account and let it write (give, "" for none).
//
// The server writes that choice into its data folder, which its own
// account owns and so may write at any time. A flaw in the server, or in
// MediaMTX or ONNX Runtime running as that account, could then name
// /etc, and the next upgrade would give it to the account as root. So
// only a file root wrote, in a data folder only root may write, which is
// how a server that ran as root (macOS before 0.19) left it, is acted
// on. A folder the server chose itself is its own already, so install
// has nothing to do for it.
func chosenRecordings(dataDir string, warn io.Writer) (shown, give string) {
	return chosenRecordingsFor(dataDir, 0, warn)
}

// chosenRecordingsFor is chosenRecordings with root's user number.
func chosenRecordingsFor(dataDir string, root int, warn io.Writer) (shown, give string) {
	dir := media.ChosenRecordingsDir(dataDir)
	if dir == "" {
		return "", ""
	}
	file := filepath.Join(dataDir, media.RecordingsFolderFile)
	if len(dir) > 1 {
		dir = strings.TrimRight(dir, "/")
	}
	if err := checkFolderPath(dir); err != nil {
		fmt.Fprintf(warn, "%s names a recordings folder that is left as it is: %v\n", file, err)
		return "", ""
	}
	err := checkGiveFolder(dir, dataDir)
	trusted := writtenBy(dataDir, root)
	switch {
	case errors.Is(err, os.ErrNotExist):
		// Its disk isn't connected: the server waits for it, and an
		// install with it connected gives it.
		return dir, ""
	case err != nil:
		fmt.Fprintf(warn, "The recordings folder %s, named in %s, is not given to the server's account: %v\n", dir, file, err)
		return dir, ""
	case !trusted:
		return dir, ""
	}
	return dir, dir
}

// writtenBy reports whether the recordings-folder file in dataDir, and
// dataDir, belong to the user numbered uid, and nobody else may write
// in dataDir.
func writtenBy(dataDir string, uid int) bool {
	d, err := os.Lstat(dataDir)
	if err != nil || !d.IsDir() || d.Mode().Perm()&0o022 != 0 || !ownerIs(d, uid) {
		return false
	}
	f, err := os.Lstat(filepath.Join(dataDir, media.RecordingsFolderFile))
	return err == nil && f.Mode().IsRegular() && ownerIs(f, uid)
}

func ownerIs(info os.FileInfo, uid int) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == uid
}

// checkGiveFolder refuses a recordings folder that root is not to give
// the service's account: one that is or is in a system folder, holds the
// data or program folder, is a home, is hidden, is reached through a
// symbolic link, or holds files but no recordings marker. One that is
// missing gives an error that is os.ErrNotExist.
func checkGiveFolder(dir, dataDir string) error {
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return err
	}
	if real != dir {
		return fmt.Errorf("it is reached through a symbolic link, to %s", real)
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("it is not a folder")
	}
	if dir != dataDir && within(dir, dataDir) {
		// In the data folder, which is the account's anyway.
		return nil
	}
	if within(dataDir, dir) || within(dir, serviceBinDir()) || within(serviceBinDir(), dir) {
		return errors.New("it holds the server's own folders")
	}
	for _, s := range systemDirs {
		if within(dir, s) {
			return errors.New("it is a system folder")
		}
	}
	for _, h := range holderDirs {
		if !within(dir, h) {
			continue
		}
		rest := strings.Split(strings.TrimPrefix(dir[len(h):], "/"), "/")
		if dir == h || len(rest) < 2 || strings.EqualFold(rest[1], "Library") {
			return errors.New("it is a home or a disk's mount point; pick a folder in it")
		}
	}
	for _, part := range strings.Split(dir, "/") {
		if strings.HasPrefix(part, ".") {
			return errors.New("it is in a hidden folder")
		}
	}
	if _, err := os.Stat(filepath.Join(dir, media.RecordingsMarker)); err == nil {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if n := e.Name(); n != "lost+found" && !strings.HasPrefix(n, ".") {
			return fmt.Errorf("it holds other files and no %s file", media.RecordingsMarker)
		}
	}
	return nil
}

// within reports whether path is dir or in it. Case is ignored, as
// macOS's disks ignore it.
func within(path, dir string) bool {
	path, dir = strings.ToLower(path), strings.ToLower(dir)
	return path == dir || dir == "/" || strings.HasPrefix(path, strings.TrimSuffix(dir, "/")+"/")
}
