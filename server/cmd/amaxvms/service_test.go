package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestServiceArgs(t *testing.T) {
	got := serviceArgs("/srv/vms", ":7443", 14, 0)
	want := []string{"serve", "-data", "/srv/vms", "-listen", ":7443", "-retention-days", "14"}
	if !slices.Equal(got, want) {
		t.Fatalf("args = %q", got)
	}
	if got := serviceArgs("/d", ":443", 30, 2.5); !slices.Equal(got[len(got)-2:], []string{"-min-free-gb", "2.5"}) {
		t.Fatalf("args = %q", got)
	}
}

func TestCopyBinaries(t *testing.T) {
	from, to := t.TempDir(), filepath.Join(t.TempDir(), "bin")
	for _, name := range []string{exeName("amaxvms"), exeName("mediamtx"), "README.md"} {
		if err := os.WriteFile(filepath.Join(from, name), []byte(name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	exe, err := copyBinaries(from, to)
	if err != nil {
		t.Fatal(err)
	}
	if exe != filepath.Join(to, exeName("amaxvms")) {
		t.Fatalf("exe = %s", exe)
	}
	for _, name := range []string{exeName("amaxvms"), exeName("mediamtx"), "README.md"} {
		if b, err := os.ReadFile(filepath.Join(to, name)); err != nil || string(b) != name {
			t.Fatalf("%s: %q %v", name, b, err)
		}
	}
	// Installing again from the program folder itself copies nothing.
	if exe2, err := copyBinaries(to, to); err != nil || exe2 != exe {
		t.Fatalf("reinstall: %s %v", exe2, err)
	}
	// Without the server binary there is nothing to install.
	if _, err := copyBinaries(t.TempDir(), filepath.Join(t.TempDir(), "x")); err == nil {
		t.Fatal("copied without amaxvms")
	}
}

func TestRotatingLog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "logs", "amaxvms.log")
	w, err := openLog(path)
	if err != nil {
		t.Fatal(err)
	}
	w.(*rotatingLog).max = 100
	line := strings.Repeat("x", 39) + "\n"
	for range 5 {
		if _, err := w.Write([]byte(line)); err != nil {
			t.Fatal(err)
		}
	}
	w.Close()
	cur, _ := os.ReadFile(path)
	old, _ := os.ReadFile(path + ".old")
	if len(cur) > 100 || len(old) == 0 || len(old) > 100 {
		t.Fatalf("log %d bytes, old %d bytes", len(cur), len(old))
	}
}

func TestListenPort(t *testing.T) {
	for in, want := range map[string]string{":7443": ":7443", "0.0.0.0:443": ":443", "[::]:8443": ":8443"} {
		if got := listenPort(in); got != want {
			t.Errorf("listenPort(%q) = %q", in, got)
		}
	}
}
