package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEnsureAdminToken(t *testing.T) {
	dir := t.TempDir()
	tok, created, err := EnsureAdminToken(dir)
	if err != nil || !created || len(tok) != 64 {
		t.Fatalf("first run: tok=%q created=%v err=%v", tok, created, err)
	}
	again, created, err := EnsureAdminToken(dir)
	if err != nil || created || again != tok {
		t.Fatalf("second run: tok=%q created=%v err=%v", again, created, err)
	}
	info, err := os.Stat(filepath.Join(dir, "admin.token"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/' {
		t.Errorf("token file is readable by others: %v", info.Mode())
	}
}

func TestEnsureAdminTokenRejectsShortToken(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "admin.token"), []byte("short"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := EnsureAdminToken(dir); err == nil {
		t.Fatal("expected an error for a short token")
	}
}
