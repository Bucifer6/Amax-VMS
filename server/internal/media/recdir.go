package media

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// RecordingsMarker is the file that marks a folder as Amax VMS recordings.
// A recordings folder of its own must hold it, so that a disk that is not
// connected (an empty mount point) is not mistaken for an empty disk.
const RecordingsMarker = ".amaxvms-recordings"

const markerText = "Amax VMS records video into this folder. Keep this file: without it the server will not record here.\n"

// PrepareRecordingsDir checks a recordings folder of its own. A folder
// that does not exist yet is made and marked; one that exists must hold
// the marker, or be empty when mark is true (as at install).
func PrepareRecordingsDir(dir string) error {
	return prepareRecordingsDir(dir, false)
}

// MarkRecordingsDir makes and marks a recordings folder, as the installer
// does. A folder that already holds other files is refused.
func MarkRecordingsDir(dir string) error {
	return prepareRecordingsDir(dir, true)
}

func prepareRecordingsDir(dir string, mark bool) error {
	marker := filepath.Join(dir, RecordingsMarker)
	if _, err := os.Stat(marker); err == nil {
		return nil
	}
	info, err := os.Stat(dir)
	switch {
	case errors.Is(err, os.ErrNotExist):
		// A missing drive letter or share fails here, which is right.
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("cannot make the recordings folder %s (is its disk connected?): %w", dir, err)
		}
	case err != nil:
		return fmt.Errorf("recordings folder %s: %w", dir, err)
	case !info.IsDir():
		return fmt.Errorf("recordings folder %s is a file", dir)
	case !mark:
		return fmt.Errorf("the recordings folder %s has no %s file. If its disk is not connected, connect it; "+
			"if it is a new, empty folder, run \"amaxvms install -recordings %s\" or create that empty file in it", dir, RecordingsMarker, dir)
	default:
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if n := e.Name(); n != "lost+found" && n != "System Volume Information" && n != "$RECYCLE.BIN" && n[0] != '.' {
				return fmt.Errorf("the recordings folder %s already holds other files; pick an empty folder", dir)
			}
		}
	}
	return os.WriteFile(marker, []byte(markerText), 0o600)
}

// Marker is what a recordings folder's marker file says after its first
// line: the server that records into the folder, and which of that
// server's recording disks the folder is. Both are empty in a marker
// written before recording disks (a legacy marker), or made by hand.
//
//	Amax VMS records video into this folder. Keep this file: ...
//	server: 3f9a1c0d5e7b2a41
//	disk: 6c1e0b9a2f4d8e73
type Marker struct {
	Server string // the server's install id (store.InstallID)
	Disk   string // the disk's uid (store.RecordingDisk.UID)
}

// ErrBadMarker means a marker file has a server: or disk: line the
// server does not write.
var ErrBadMarker = errors.New("the recordings folder's marker file has a server or disk line the server did not write")

// maxMarker is how much of a marker file is read.
const maxMarker = 4 << 10

var (
	reMarkerServer = regexp.MustCompile(`^[0-9A-Za-z_-]{1,64}$`)
	reMarkerDisk   = regexp.MustCompile(`^[0-9a-f]{16}$`)
)

// ReadMarker reads the marker file in dir (at most 4 KiB of it). It
// returns an error that is os.ErrNotExist when there is none, and
// ErrBadMarker when a server: or disk: line is not one the server
// writes, or comes twice. With ErrBadMarker the Marker still holds each
// field whose line is good and comes once; the other is empty.
func ReadMarker(dir string) (Marker, error) {
	f, err := os.Open(filepath.Join(dir, RecordingsMarker))
	if err != nil {
		return Marker{}, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxMarker))
	if err != nil {
		return Marker{}, err
	}
	var m Marker
	var seen, spoilt [2]bool // server, disk
	for line := range strings.SplitSeq(string(b), "\n") {
		line = strings.TrimSpace(line)
		var i int
		var re *regexp.Regexp
		switch {
		case strings.HasPrefix(line, "server:"):
			i, re, line = 0, reMarkerServer, strings.TrimSpace(strings.TrimPrefix(line, "server:"))
		case strings.HasPrefix(line, "disk:"):
			i, re, line = 1, reMarkerDisk, strings.TrimSpace(strings.TrimPrefix(line, "disk:"))
		default:
			continue
		}
		field := [2]*string{&m.Server, &m.Disk}[i]
		if !re.MatchString(line) || seen[i] {
			spoilt[i], *field = true, ""
		} else if !spoilt[i] {
			*field = line
		}
		seen[i] = true
	}
	if spoilt[0] || spoilt[1] {
		return m, fmt.Errorf("%w (%s)", ErrBadMarker, filepath.Join(dir, RecordingsMarker))
	}
	return m, nil
}

// WriteMarker writes the marker file in dir with m's lines; an empty
// field has no line. A file written beside it is renamed over it, so the
// marker is never missing or half written, not even for a moment: a
// missing marker means the disk has dropped out.
func WriteMarker(dir string, m Marker) error {
	text := markerText
	if m.Server != "" {
		if !reMarkerServer.MatchString(m.Server) {
			return fmt.Errorf("%w: server %q", ErrBadMarker, m.Server)
		}
		text += "server: " + m.Server + "\n"
	}
	if m.Disk != "" {
		if !reMarkerDisk.MatchString(m.Disk) {
			return fmt.Errorf("%w: disk %q", ErrBadMarker, m.Disk)
		}
		text += "disk: " + m.Disk + "\n"
	}
	f, err := os.CreateTemp(dir, RecordingsMarker+"-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.WriteString(text)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, filepath.Join(dir, RecordingsMarker))
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}
