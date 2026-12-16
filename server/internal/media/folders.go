package media

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// CheckMode says which rules a folder that is to be a recording disk must
// meet (section 6.2 of docs/product/recording-disks-design.md).
type CheckMode int

const (
	// CheckNew applies every rule: a folder no server of ours recorded
	// into.
	CheckNew CheckMode = iota
	// CheckKnown applies only the rules on its path and on the other
	// disks: <data>/recordings, a folder whose marker names this server or
	// one it took over, and a folder an earlier version recorded into
	// (at an upgrade, -recordings or first-run setup).
	CheckKnown
	// CheckGive applies New's rules on the path (links, hidden, system
	// folders, a disk's root, the data and program folders) as well as
	// Known's, but not those on what the folder holds (foreign,
	// not_empty): a folder the server knows (listed, or marked as its
	// own) that a tool running as an administrator is about to make,
	// mark or give to the server's account. Root never gives a folder
	// only because the database, which the server's account can write,
	// lists it (section 14.1).
	CheckGive
)

// Why a folder can't be a recording disk (FolderError.Code), as the
// recording disks API answers it (section 10.4).
const (
	FolderBadPath      = "bad_path"
	FolderNested       = "nested"
	FolderSameDisk     = "same_disk"
	FolderNotEmpty     = "not_empty"
	FolderForeign      = "foreign"
	FolderAlreadyAdded = "already_added"
	FolderNotConnected = "not_connected"
	FolderBelongsTo    = "belongs_to"
	FolderFixed        = "fixed"
	FolderLastDisk     = "last_disk"
)

// What is wrong with a folder's path (FolderError.Why, with FolderBadPath).
const (
	WhyRelative   = "relative"
	WhyControl    = "control"
	WhyLink       = "link"
	WhyHidden     = "hidden"
	WhySystem     = "system"
	WhyMountRoot  = "mount_root"
	WhyDataFolder = "data_folder"
	// WhyHome: a person's home folder itself (/home/<user>, /Users/<user>,
	// C:\Users\<user>) or its Library. Root gives a recording disk's
	// folder to the server's account, which must never own a home.
	WhyHome = "home"
	// WhyMappedDrive, with FolderNotConnected: a Windows drive letter
	// mapped to a network share, which the service can't use.
	WhyMappedDrive = "mapped_drive"
)

// FolderError says why a folder can't be, or be added as, a recording
// disk.
type FolderError struct {
	Code string
	// Why says more for FolderBadPath and FolderNotConnected.
	Why string
	// DiskID is the listed disk it clashes with (nested, same_disk,
	// already_added, belongs_to).
	DiskID int64
	// Server is the other server named in a foreign folder's marker.
	Server string
	Msg    string
}

func (e *FolderError) Error() string { return e.Msg }

func folderErr(code, why string, id int64, format string, args ...any) *FolderError {
	return &FolderError{Code: code, Why: why, DiskID: id, Msg: fmt.Sprintf(format, args...)}
}

// FolderEnv is what the folder rules compare a folder with.
type FolderEnv struct {
	// DataDir is the server's data folder, and ProgramDir the folder its
	// program is in.
	DataDir, ProgramDir string
	// ServerID is this server's install id, and Adopted the ids of the
	// servers whose recordings it took over.
	ServerID string
	Adopted  []string
	// Disks are the recording disks listed now.
	Disks []store.RecordingDisk
	// Adopt: the admin chose to take over another server's recordings in
	// the folder ("Add anyway").
	Adopt bool
	// SystemFolders are the folders a New folder can't be in; nil for the
	// operating system's (tests give their own).
	SystemFolders []string
}

// systemFolders are the folders a New folder can't be in.
func (e FolderEnv) systemFolders() []string {
	if e.SystemFolders != nil {
		return e.SystemFolders
	}
	return systemFolders()
}

// knownServer reports whether id is this server's or one it took over.
func (e FolderEnv) knownServer(id string) bool {
	if id == "" {
		return false
	}
	if id == e.ServerID {
		return true
	}
	for _, a := range e.Adopted {
		if a == id {
			return true
		}
	}
	return false
}

// dataRecordings is <data>/recordings, absolute; "" without a data
// folder.
func (e FolderEnv) dataRecordings() string {
	if e.DataDir == "" {
		return ""
	}
	p, err := filepath.Abs(filepath.Join(e.DataDir, "recordings"))
	if err != nil {
		return ""
	}
	return p
}

// ModeFor is the mode a folder is checked in: Known for <data>/recordings
// and a folder whose marker m names this server or one it took over (or
// another server, when the admin chose to take its recordings over); New
// for any other.
func (e FolderEnv) ModeFor(dir string, m Marker) CheckMode {
	if own := e.dataRecordings(); own != "" && store.SameDiskPath(own, dir) {
		return CheckKnown
	}
	if e.knownServer(m.Server) || e.Adopt && m.Server != "" {
		return CheckKnown
	}
	return CheckNew
}

// Seams the tests replace: the folders the operating system keeps for
// itself, those that hold people's homes, and how a folder's marker is
// read.
var (
	systemFolders     = osSystemFolders
	homeFolders       = osHomeFolders
	folderReadMarker  = ReadMarker
	folderMountRoot   = isMountRoot
	folderUnderLinkFn = underLink
)

// CheckRecordingFolder checks that dir may be a recording disk (section
// 6.2 of docs/product/recording-disks-design.md). dir need not exist yet: it is made
// when the disk is added. It does not test whether dir shares its space
// with a listed disk (same_disk), which needs the disks' volumes
// (VolumeOf and the write-and-delete test). The server's Add and
// relocation, "amaxvms add-disk", the Admin Tool and install's check of
// the recordings folder chosen at first-run setup use it.
//
// Known folders must have a full path without control characters, must
// not be listed already (already_added) and must not be inside a listed
// disk or hold one (nested). New folders must also not be reached through
// a link, be hidden, be a system folder, be a person's home or its
// Library, be a drive's root or a mount point itself, be or hold the data
// or program folder, belong to another server (foreign, unless
// env.Adopt), or hold other files (not_empty). Give folders must meet
// New's rules but the last two.
func CheckRecordingFolder(dir string, env FolderEnv, mode CheckMode) error {
	if err := checkPathText(dir); err != nil {
		return err
	}
	for _, d := range env.Disks {
		if store.SameDiskPath(d.Path, dir) {
			return folderErr(FolderAlreadyAdded, "", d.ID, "that folder is already %s", d.Label)
		}
	}
	for _, d := range env.Disks {
		if inside(dir, d.Path) || inside(d.Path, dir) {
			return folderErr(FolderNested, "", d.ID, "that folder is inside %s, or holds it", d.Label)
		}
	}
	if mode == CheckKnown {
		return nil
	}
	if p := folderUnderLinkFn(dir); p != "" {
		return folderErr(FolderBadPath, WhyLink, 0, "%s is a link to another folder; pick the real folder", p)
	}
	for _, part := range strings.Split(filepath.ToSlash(strings.TrimPrefix(dir, filepath.VolumeName(dir))), "/") {
		if strings.HasPrefix(part, ".") {
			return folderErr(FolderBadPath, WhyHidden, 0, "that folder is hidden, or in a hidden folder")
		}
	}
	data, prog := cleanAbs(env.DataDir), cleanAbs(env.ProgramDir)
	own := env.dataRecordings()
	for _, s := range env.systemFolders() {
		if s == "" || !inside(dir, s) {
			continue
		}
		if data != "" && inside(dir, data) || own != "" && store.SameDiskPath(dir, own) {
			continue // the data folder may be in one (/var/lib, ProgramData)
		}
		return folderErr(FolderBadPath, WhySystem, 0, "%s is a system folder", dir)
	}
	if isHome(dir, data) {
		return folderErr(FolderBadPath, WhyHome, 0, "%s is a person's home folder; pick a folder in it", dir)
	}
	if folderMountRoot(dir) {
		return folderErr(FolderBadPath, WhyMountRoot, 0, "%s is a disk itself; pick a folder on it", dir)
	}
	for _, p := range []string{data, prog} {
		if p != "" && inside(p, dir) {
			return folderErr(FolderBadPath, WhyDataFolder, 0, "%s is the server's own folder, or holds it", dir)
		}
	}
	if mode == CheckGive {
		return nil
	}
	m, err := folderReadMarker(dir)
	switch {
	case err == nil, errors.Is(err, ErrBadMarker):
		if m.Server != "" && !env.knownServer(m.Server) && !env.Adopt {
			return &FolderError{Code: FolderForeign, Server: m.Server,
				Msg: fmt.Sprintf("that folder holds recordings from another Amax VMS server (%s)", m.Server)}
		}
	case errors.Is(err, fs.ErrNotExist):
	default:
		// A marker that can't be read: the folder's contents decide.
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil // it is made when the disk is added
		}
		return nil // the probe finds out what the server may do there
	}
	for _, e := range entries {
		if !ignorable(e.Name()) {
			return folderErr(FolderNotEmpty, "", 0, "the folder %s already holds other files; pick an empty folder", dir)
		}
	}
	return nil
}

// isHome reports whether dir is a person's home, or is in a home's
// Library (case ignored): root would give it to the server's account, keys and
// all. The data folder, and what is in it, is the account's anyway.
func isHome(dir, data string) bool {
	if data != "" && inside(dir, data) {
		return false
	}
	for _, h := range homeFolders() {
		if h == "" || !inside(dir, h) || store.SameDiskPath(dir, h) {
			continue
		}
		rel, err := filepath.Rel(filepath.Clean(h), filepath.Clean(dir))
		if err != nil {
			continue
		}
		rest := strings.Split(filepath.ToSlash(rel), "/")
		if len(rest) < 2 || strings.EqualFold(rest[1], "Library") {
			return true
		}
	}
	return false
}

// ignorable reports whether a file may be in a folder that is to become a
// recording disk: its marker, and what a file system or a desktop puts in
// every folder. Other dot files (.bashrc, .ssh) are a person's files.
func ignorable(name string) bool {
	switch name {
	case RecordingsMarker, probeFile, spaceTestFile, "lost+found", "System Volume Information", "$RECYCLE.BIN", "desktop.ini", "Thumbs.db",
		".DS_Store", ".Trashes", ".Spotlight-V100", ".fseventsd", ".TemporaryItems", ".DocumentRevisions-V100", ".apdisk", ".localized":
		return true
	}
	// A desktop's trash on a removable disk (.Trash-1000), and the
	// AppleDouble files macOS leaves beside files on other disks.
	return strings.HasPrefix(name, ".Trash-") || strings.HasPrefix(name, "._")
}

// checkPathText refuses a path that is not full, or holds a control
// character.
func checkPathText(dir string) error {
	if !utf8.ValidString(dir) || strings.ContainsFunc(dir, unicode.IsControl) {
		return folderErr(FolderBadPath, WhyControl, 0, "the folder's path holds a control character, such as a line break")
	}
	if !filepath.IsAbs(dir) {
		return folderErr(FolderBadPath, WhyRelative, 0, "give the folder's full path")
	}
	return nil
}

// cleanAbs is p absolute and cleaned; "" for "".
func cleanAbs(p string) string {
	if p == "" {
		return ""
	}
	a, err := filepath.Abs(p)
	if err != nil {
		return filepath.Clean(p)
	}
	return a
}

// inside reports whether path is dir or in it, as the disk list compares
// folders (case ignored on Windows and macOS).
func inside(path, dir string) bool {
	path, dir = filepath.Clean(path), filepath.Clean(dir)
	if store.SameDiskPath(path, dir) {
		return true
	}
	prefix := dir
	if !strings.HasSuffix(prefix, string(filepath.Separator)) {
		prefix += string(filepath.Separator)
	}
	if len(path) <= len(prefix) {
		return false
	}
	return store.SameDiskPath(path[:len(prefix)-1], prefix[:len(prefix)-1]) && path[len(prefix)-1] == filepath.Separator
}

// existing is dir, or the nearest folder above it that exists.
func existing(dir string) string {
	for {
		if _, err := os.Lstat(dir); err == nil {
			return dir
		}
		up := filepath.Dir(dir)
		if up == dir {
			return dir
		}
		dir = up
	}
}

// underLink returns the part of dir that is a symbolic link or junction,
// or "" when none is: a recording disk added by an admin is its real
// folder, so that a link changed later can't send recordings elsewhere.
func underLink(dir string) string {
	at := longPath(existing(dir))
	real, err := filepath.EvalSymlinks(at)
	if err != nil || store.SameDiskPath(real, at) {
		return ""
	}
	// Find the first part that is a link, for the message.
	p := filepath.VolumeName(at) + string(filepath.Separator)
	for _, part := range strings.Split(strings.TrimPrefix(at, p), string(filepath.Separator)) {
		if part == "" {
			continue
		}
		p = filepath.Join(p, part)
		if fi, err := os.Lstat(p); err == nil && fi.Mode()&fs.ModeSymlink != 0 {
			return p
		}
	}
	return at
}
