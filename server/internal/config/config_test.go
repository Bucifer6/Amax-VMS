package config

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

func TestSetupCode(t *testing.T) {
	dir := t.TempDir()
	code, created, err := EnsureSetupCode(dir)
	if err != nil || !created || !regexp.MustCompile(`^[A-Z2-9]{4}-[A-Z2-9]{4}-[A-Z2-9]{4}$`).MatchString(code) {
		t.Fatalf("first run: code=%q created=%v err=%v", code, created, err)
	}
	again, created, err := EnsureSetupCode(dir)
	if err != nil || created || again != code {
		t.Fatalf("second run: code=%q created=%v err=%v", again, created, err)
	}
	info, err := os.Stat(filepath.Join(dir, SetupCodeFile))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/' {
		t.Errorf("code file is readable by others: %v", info.Mode())
	}
	if err := RemoveSetupCode(dir); err != nil || ReadSetupCode(dir) != "" {
		t.Fatalf("remove: %v, left %q", err, ReadSetupCode(dir))
	}
	if err := RemoveSetupCode(dir); err != nil {
		t.Fatalf("second remove: %v", err)
	}
}

func TestRemoveOldAdminToken(t *testing.T) {
	dir := t.TempDir()
	if had, err := RemoveOldAdminToken(dir); had || err != nil {
		t.Fatalf("none: %v %v", had, err)
	}
	os.WriteFile(filepath.Join(dir, "admin.token"), []byte("x"), 0o600)
	if had, err := RemoveOldAdminToken(dir); !had || err != nil {
		t.Fatalf("one: %v %v", had, err)
	}
}
