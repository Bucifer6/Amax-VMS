//go:build linux || darwin

package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestOwnedBy(t *testing.T) {
	dir := t.TempDir()
	if !ownedBy(dir, os.Getuid()) {
		t.Errorf("a folder of mine is not mine")
	}
	if ownedBy(dir, os.Getuid()+1) {
		t.Errorf("a folder of mine is someone else's")
	}
	if ownedBy(filepath.Join(dir, "missing"), os.Getuid()) {
		t.Errorf("a missing folder is mine")
	}
	if uid, err := accountUID("root"); err != nil || uid != 0 {
		t.Errorf("root is %d, %v", uid, err)
	}
	if _, err := accountUID("no-such-account-amaxvms"); err == nil {
		t.Errorf("found an account that doesn't exist")
	}
}

// Installing again, as every upgrade does, leaves a folder that is the
// account's already as it is, rather than going through every recording
// in it; one that isn't the account's is given to it, all of it.
func TestChownTreeSkipsAFolderGivenBefore(t *testing.T) {
	if os.Geteuid() != 0 || runtime.GOOS != "linux" {
		t.Skip("changing owners needs root")
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "a", "seg.mp4")
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	const nobody = 65534
	if err := os.Chown(file, nobody, nobody); err != nil {
		t.Fatal(err)
	}
	if err := chownTree("root", "root", dir); err != nil {
		t.Fatal(err)
	}
	if !ownedBy(file, nobody) {
		t.Errorf("a folder that was root's already was gone through")
	}
	if err := os.Chown(dir, nobody, nobody); err != nil {
		t.Fatal(err)
	}
	if err := chownTree("root", "root", dir); err != nil {
		t.Fatal(err)
	}
	if !ownedBy(dir, 0) || !ownedBy(file, 0) {
		t.Errorf("a folder that wasn't root's was not all given to it")
	}
}
