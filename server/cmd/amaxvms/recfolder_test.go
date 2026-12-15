package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/Bucifer6/amax-vms/server/internal/media"
)

func TestCheckFolderPath(t *testing.T) {
	good := filepath.Join(t.TempDir(), "video")
	if err := checkFolderPath(good); err != nil {
		t.Errorf("%q: %v", good, err)
	}
	for _, bad := range []string{"", "video", good + "\nExecStartPre=+/x", good + "\x00", good + string(filepath.Separator) + ".." + string(filepath.Separator) + "x", "\xff"} {
		if checkFolderPath(bad) == nil {
			t.Errorf("%q passes", bad)
		}
	}
}

// First-run setup takes no folder whose name could add a line to the
// service's definition, and saves the folder in its simplest form.
func TestChooseRecordingsRefusesControlCharacters(t *testing.T) {
	data, rec := t.TempDir(), t.TempDir()
	if err := chooseRecordings(data, filepath.Join(rec, "x\nExecStartPre=+", "y")); err == nil {
		t.Errorf("a folder with a line break is taken")
	}
	if got := media.ChosenRecordingsDir(data); got != "" {
		t.Errorf("saved %q", got)
	}
	if err := chooseRecordings(data, filepath.Join(rec, "video")+string(filepath.Separator)); err != nil {
		t.Fatal(err)
	}
	if got := media.ChosenRecordingsDir(data); got != filepath.Join(rec, "video") || strings.HasSuffix(got, string(filepath.Separator)) {
		t.Errorf("saved %q", got)
	}
}
