package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Bucifer6/amax-vms/server/internal/media"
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

// Running install again, as the README says to for -allow-local-calls,
// changes only the flags given: retention, free space and the
// recordings folder stay as the service had them.
func TestReinstallKeepsTheServiceSettings(t *testing.T) {
	prev := []string{"serve", "-data", "/srv/vms", "-listen", ":7443", "-retention-days", "365", "-min-free-gb", "20", "-recordings", "/mnt/video", "-log", "/srv/vms/amaxvms.log"}
	for _, c := range []struct {
		args []string
		want []string
	}{
		{[]string{"-allow-local-calls"},
			[]string{"serve", "-data", "/srv/vms", "-listen", ":7443", "-retention-days", "365", "-min-free-gb", "20", "-recordings", "/mnt/video", "-allow-local-calls=true"}},
		{[]string{"-retention-days", "90", "-min-free-gb", "0"},
			[]string{"serve", "-data", "/srv/vms", "-listen", ":7443", "-retention-days", "90", "-recordings", "/mnt/video"}},
		{[]string{"-recordings", ""},
			[]string{"serve", "-data", "/srv/vms", "-listen", ":7443", "-retention-days", "365", "-min-free-gb", "20"}},
		{nil,
			[]string{"serve", "-data", "/srv/vms", "-listen", ":7443", "-retention-days", "365", "-min-free-gb", "20", "-recordings", "/mnt/video"}},
	} {
		fs, _, _, _, _, _, _ := installFlags()
		if err := fs.Parse(c.args); err != nil {
			t.Fatal(err)
		}
		if got := reinstallArgs(fs, prev, "/srv/vms", ""); !slices.Equal(got, c.want) {
			t.Errorf("install %q: args %q, want %q", c.args, got, c.want)
		}
	}
	// Turning it off again takes it away.
	fs, _, _, _, _, _, _ := installFlags()
	fs.Parse([]string{"-allow-local-calls=false"})
	got := reinstallArgs(fs, append(slices.Clone(prev[:7]), "-allow-local-calls=true"), "/srv/vms", "")
	if slices.Contains(got, "-allow-local-calls=true") {
		t.Errorf("args %q still allow local calls", got)
	}
	if c := parseServiceArgs("", reinstallArgs(fs, prev, "/srv/vms", "")); c.RetentionDays != 365 || c.RecordingsDir != "/mnt/video" || c.MinFreeGB != 20 {
		t.Errorf("settings after reinstalling %+v", c)
	}
}

// Only a service still on LocalSystem moves to its own account: one an
// administrator moved to an account of their choosing keeps it.
func TestIsLocalSystem(t *testing.T) {
	for account, want := range map[string]bool{
		"": true, "LocalSystem": true, `.\LocalSystem`: true, `NT AUTHORITY\SYSTEM`: true,
		`NT SERVICE\amaxvms`: false, `CORP\svc-vms`: false, `.\vmsuser`: false, `NT AUTHORITY\NetworkService`: false,
	} {
		if got := isLocalSystem(account); got != want {
			t.Errorf("isLocalSystem(%q) = %v", account, got)
		}
	}
}

// The service is given rights to the recordings folder picked at
// first-run setup, which its command line doesn't name, when it moves
// off LocalSystem.
func TestServiceSettingsHaveTheChosenRecordingsFolder(t *testing.T) {
	data := t.TempDir()
	rec := filepath.Join(t.TempDir(), "video")
	if err := media.ChooseRecordingsDir(data, rec); err != nil {
		t.Fatal(err)
	}
	if c := serviceSettings("amaxvms", []string{"serve", "-data", data}); c.RecordingsDir != rec {
		t.Errorf("recordings folder %q, want %q", c.RecordingsDir, rec)
	}
	if c := serviceSettings("amaxvms", []string{"serve", "-data", data, "-recordings", "/mnt/video"}); c.RecordingsDir != "/mnt/video" {
		t.Errorf("recordings folder %q, want the service's own", c.RecordingsDir)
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
