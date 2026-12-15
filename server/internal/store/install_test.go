package store

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestInstallID(t *testing.T) {
	dir := t.TempDir()
	id, err := InstallID(dir)
	if err != nil || len(id) != 16 {
		t.Fatalf("InstallID = %q, %v", id, err)
	}
	if again, err := InstallID(dir); err != nil || again != id {
		t.Errorf("asked again: %q, %v; want %q", again, err, id)
	}
	if other, _ := InstallID(t.TempDir()); other == id {
		t.Errorf("another server has the same id %q", id)
	}
	// It stays with the computer: a backup doesn't carry it.
	if slices.Contains(backupFiles, installIDFile) {
		t.Errorf("%s is in backups", installIDFile)
	}
	if err := os.WriteFile(filepath.Join(dir, installIDFile), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if made, err := InstallID(dir); err != nil || len(made) != 16 {
		t.Errorf("after the file was emptied: %q, %v", made, err)
	}
}
