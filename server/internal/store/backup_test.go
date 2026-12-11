package store

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// The Admin Tool backs up the folder of a server that is running.
func TestBackupFolderWhileOpen(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	if err := s.AddCamera(ctx, &Camera{Name: "Gate", DeviceURL: "http://192.0.2.1/onvif/device_service"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.dir, "server.crt"), []byte("cert"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := BackupFolder(ctx, s.dir, "short", "test"); err != ErrShortPhrase {
		t.Fatalf("short passphrase: %v", err)
	}
	data, m, err := BackupFolder(ctx, s.dir, "correct horse", "test")
	if err != nil {
		t.Fatal(err)
	}
	if m.Cameras != 1 || m.Version != "test" {
		t.Errorf("manifest %+v", m)
	}
	// The running server keeps working.
	if _, err := s.Cameras(ctx); err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	got, err := StageRestore(ctx, other, data, "correct horse")
	if err != nil || got.Cameras != 1 {
		t.Fatalf("restore %+v %v", got, err)
	}
	if ok, err := ApplyRestore(other); !ok || err != nil {
		t.Fatalf("apply %v %v", ok, err)
	}
	if b, _ := os.ReadFile(filepath.Join(other, "server.crt")); string(b) != "cert" {
		t.Errorf("certificate %q", b)
	}
	if _, _, err := BackupFolder(ctx, t.TempDir(), "correct horse", "test"); err == nil {
		t.Error("an empty folder has nothing to back up")
	}
}
