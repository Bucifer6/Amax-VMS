package media

import (
	"os"
	"path/filepath"
	"testing"
)

// TestMain points TMPDIR at its real path. On macOS the temporary folder
// is under /var, a link to /private/var, and the recording-disk folder
// rules refuse a folder reached through a link, as they must for real
// disks. Tests that make folders with t.TempDir would be refused for
// that alone.
func TestMain(m *testing.M) {
	if real, err := filepath.EvalSymlinks(os.TempDir()); err == nil {
		os.Setenv("TMPDIR", real)
	}
	os.Exit(m.Run())
}
