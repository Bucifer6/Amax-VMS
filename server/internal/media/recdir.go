package media

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
