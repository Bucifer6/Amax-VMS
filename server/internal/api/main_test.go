package api

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Bucifer6/amax-vms/server/internal/outbound"
)

// TestMain lets the package's outbound clients call the test servers,
// which listen on this computer. It also points TMPDIR at its real path:
// on macOS the temporary folder is under /var, a link to /private/var,
// and the recording-disk folder rules refuse a folder reached through a
// link, as they must for real disks, so a disk added under t.TempDir
// through the API would be refused for that alone.
func TestMain(m *testing.M) {
	outbound.AllowLoopback = true
	if real, err := filepath.EvalSymlinks(os.TempDir()); err == nil {
		os.Setenv("TMPDIR", real)
	}
	os.Exit(m.Run())
}
