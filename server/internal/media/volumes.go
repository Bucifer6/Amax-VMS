package media

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Volume is a disk the server could record onto, for the first-run setup.
type Volume struct {
	// Path is where the disk is mounted: C:\, / or /mnt/video.
	Path string `json:"path"`
	// Label names the disk for people, such as "Local Disk (D:)".
	Label string `json:"label,omitempty"`
	Total uint64 `json:"total"`
	Free  uint64 `json:"free"`
	// Folder is the recordings folder suggested on this disk; empty on
	// the system disk, where recordings stay in the data directory.
	Folder string `json:"folder"`
	// System is true for the disk the operating system is on.
	System bool `json:"system,omitempty"`
}

// RecordingsFolderFile, in the data directory, names the recordings folder
// chosen at first-run setup. A -recordings argument takes its place.
const RecordingsFolderFile = "recordings-folder"

// ChosenRecordingsDir returns the folder saved at first-run setup, or ""
// for recordings in the data directory.
func ChosenRecordingsDir(dataDir string) string {
	b, err := os.ReadFile(filepath.Join(dataDir, RecordingsFolderFile))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// ChooseRecordingsDir makes and marks dir as the recordings folder and
// saves the choice in the data directory; "" puts recordings back in the
// data directory.
func ChooseRecordingsDir(dataDir, dir string) error {
	file := filepath.Join(dataDir, RecordingsFolderFile)
	if dir == "" {
		if err := os.Remove(file); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if err := MarkRecordingsDir(dir); err != nil {
		return err
	}
	return os.WriteFile(file, []byte(dir+"\n"), 0o600)
}

// Volumes lists the computer's fixed disks, largest free space first, with
// a suggested recordings folder on each. Disks under 1 GB are left out.
func Volumes() []Volume {
	var out []Volume
	for _, v := range volumes() {
		d, err := DiskSpace(v.Path)
		if err != nil || d.Total < 1<<30 {
			continue
		}
		v.Total, v.Free = d.Total, d.Free
		if v.Folder == "" && !v.System {
			v.Folder = filepath.Join(v.Path, recordingsFolderName)
		}
		out = append(out, v)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Free > out[j].Free })
	return out
}
