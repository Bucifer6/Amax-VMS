package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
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
	got, err := StageRestore(ctx, other, data, "correct horse", RestoredBy{Actor: "server computer", IP: "local"})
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

// A restore must not wind the audit log back: what was done after the
// backup was made (deleting evidence, say) and the restore itself stay
// in the log. Before, the backup's log replaced the server's, so both
// were gone after the restart.
func TestRestoreKeepsTheAuditLog(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	s.Audit(ctx, "amy", "camera.add", "Gate", "10.0.0.9")
	s.Audit(ctx, "amy", "user.add", "bob", "10.0.0.9")
	data, _, err := s.Backup(ctx, "correct horse", "test")
	if err != nil {
		t.Fatal(err)
	}
	s.Audit(ctx, "eve", "bookmark.delete", "evidence", "10.0.0.66")
	if _, err := StageRestore(ctx, dir, data, "correct horse", RestoredBy{Actor: "eve", IP: "10.0.0.66"}); err != nil {
		t.Fatal(err)
	}
	s.Audit(ctx, "eve", "settings.restore", "backup", "10.0.0.66")
	s.Close()

	if ok, err := ApplyRestore(dir); !ok || err != nil {
		t.Fatalf("apply %v %v", ok, err)
	}
	s, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	log, err := s.AuditLog(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for i := len(log) - 1; i >= 0; i-- {
		got = append(got, log[i].Actor+" "+log[i].Action)
	}
	want := []string{"amy camera.add", "amy user.add", "eve bookmark.delete", "eve settings.restore", "eve settings.restored"}
	if strings.Join(got, ", ") != strings.Join(want, ", ") {
		t.Fatalf("audit log after restore:\n got %v\nwant %v", got, want)
	}
	if last := log[0]; last.IP != "10.0.0.66" || !strings.Contains(last.Target, "2 audit entries since kept") {
		t.Errorf("restore entry %+v", last)
	}
}

// A backup that restore would refuse is refused when it is made, so a
// backup that was made can always be restored after a failure.
func TestBackupBiggerThanRestoreTakesIsRefused(t *testing.T) {
	defer func(n int) { backupLimit = n }(backupLimit)
	backupLimit = 1 << 10
	s := openTest(t)
	if _, _, err := s.Backup(context.Background(), "correct horse", "test"); !errors.Is(err, ErrBackupTooBig) || !strings.Contains(err.Error(), "MB") {
		t.Fatalf("backup over the limit: %v, want ErrBackupTooBig", err)
	}
}
