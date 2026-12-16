//go:build linux || darwin

package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/Bucifer6/amax-vms/server/internal/media"
)

// chownService gives what the tool asks it to the account uid, as the
// service's Own does.
type chownService struct {
	fakeService
	uid int
}

func (c *chownService) Own(p string) error { return os.Chown(p, c.uid, c.uid) }

// An administrator's add-disk leaves the database's files, which it may
// have made (the journal files), the server's account's: else the server,
// running as that account, can't write to its own database.
func TestAddDiskOwnsDatabase(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("changing owners needs root")
	}
	ds := newDiskSetup(t)
	const nobody = 65534
	svc := &chownService{fakeService: fakeService{account: media.ServiceAccount{Name: "amaxvms"}}, uid: nobody}
	tool := newDiskTool(svc, serviceConfig{DataDir: ds.data})
	dir := filepath.Join(t.TempDir(), "video")
	if _, err := tool.add(context.Background(), toolAdd{Path: dir}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"amaxvms.db", "amaxvms.db-wal", "amaxvms.db-shm"} {
		p := filepath.Join(ds.data, name)
		if _, err := os.Stat(p); err != nil {
			continue // closed and checkpointed
		}
		if !ownedBy(p, nobody) {
			t.Errorf("%s is not the service account's", name)
		}
	}
	if !ownedBy(filepath.Join(dir, media.RecordingsMarker), nobody) {
		t.Errorf("the marker is not the service account's")
	}
	if len(svc.given) != 1 {
		t.Errorf("given %q", svc.given)
	}
	// The list, which changes nothing, leaves the files it found as they
	// were.
	os.Chown(filepath.Join(ds.data, "amaxvms.db"), 0, 0)
	if _, err := tool.list(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !ownedBy(filepath.Join(ds.data, "amaxvms.db"), 0) {
		t.Errorf("the list gave the database away")
	}
}

// Save writes the recordings-folder file as an administrator into the
// data folder, which the server's account owns: a link it planted there
// is not followed.
func TestAdminSaveRecordingsFolderLink(t *testing.T) {
	ds := newDiskSetup(t)
	dir := filepath.Join(t.TempDir(), "video")
	if _, err := ds.tool.add(context.Background(), toolAdd{Path: dir}); err != nil {
		t.Fatal(err)
	}
	victim := filepath.Join(t.TempDir(), "passwd")
	os.WriteFile(victim, []byte("root:x:0:0\n"), 0o644)
	file := filepath.Join(ds.data, media.RecordingsFolderFile)
	for _, p := range []string{file + ".new", file + ".tmp"} {
		if err := os.Symlink(victim, p); err != nil {
			t.Fatal(err)
		}
	}
	svc := ds.svc
	svc.exe, svc.args = "/opt/amaxvms/amaxvms", []string{"serve", "-data", ds.data, "-recordings", dir}
	call := adminClient(t, newAdminTool(svc, "127.0.0.1:5000"))
	w := call("PUT", "/api/settings", map[string]any{"retention_days": 30})
	if b, _ := os.ReadFile(victim); w.Code != 200 || string(b) != "root:x:0:0\n" {
		t.Errorf("%d %s: victim %q", w.Code, w.Body, b)
	}
	if b, _ := os.ReadFile(file); string(b) != dir+"\n" {
		t.Errorf("recordings-folder %q", b)
	}
	if left, _ := filepath.Glob(filepath.Join(ds.data, ".recordings-folder-*")); len(left) != 0 {
		t.Errorf("left %q", left)
	}
}
