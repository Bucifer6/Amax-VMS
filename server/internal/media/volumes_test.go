package media

import (
	"path/filepath"
	"testing"
)

func TestChooseRecordingsDir(t *testing.T) {
	data := t.TempDir()
	if got := ChosenRecordingsDir(data); got != "" {
		t.Fatalf("nothing chosen yet, got %q", got)
	}
	rec := filepath.Join(t.TempDir(), "video")
	if err := ChooseRecordingsDir(data, rec); err != nil {
		t.Fatal(err)
	}
	if got := ChosenRecordingsDir(data); got != rec {
		t.Fatalf("chosen = %q, want %q", got, rec)
	}
	// The folder is marked, so the server will record there.
	if err := PrepareRecordingsDir(rec); err != nil {
		t.Fatal(err)
	}
	if err := ChooseRecordingsDir(data, ""); err != nil {
		t.Fatal(err)
	}
	if got := ChosenRecordingsDir(data); got != "" {
		t.Fatalf("after reset, got %q", got)
	}
}

func TestVolumesListsSomething(t *testing.T) {
	if len(Volumes()) == 0 {
		t.Skip("no disk over 1 GB visible here")
	}
}
