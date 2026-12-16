//go:build windows

package media

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

// A folder named by its 8.3 short form (C:\Users\RUNNER~1\...) is not
// taken for a link only because its long form differs.
func TestUnderLinkShortName(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a long folder name")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]uint16, 520)
	n, err := windows.GetShortPathName(p, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 {
		t.Skipf("no short names on this volume: %v", err)
	}
	short := windows.UTF16ToString(buf[:n])
	if short == dir {
		t.Skip("no short names on this volume")
	}
	if got := underLink(short); got != "" {
		t.Errorf("underLink(%q) = %q, want no link", short, got)
	}
	if got := underLink(filepath.Join(short, "video")); got != "" {
		t.Errorf("a folder still to be made under %q: %q", short, got)
	}
}
