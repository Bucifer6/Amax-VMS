package main

import (
	"errors"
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

// Installing, as every upgrade does, moves a Windows service on
// LocalSystem to its own account once that has its folders, and leaves
// it on LocalSystem, still able to start, when they can't be given. A
// service on its own account is given only new folders. One an
// administrator moved to an account of their own keeps it, and is given
// its new folders too, with that account: before, they went to nobody,
// so it could not record into a folder it had no rights to.
func TestServiceAccountFor(t *testing.T) {
	const own, chosen = `NT SERVICE\amaxvms`, `CORP\svc-vms`
	data, rec := `C:\ProgramData\Amax VMS`, `D:\Recordings`
	for _, c := range []struct {
		name     string
		cur      string
		had      []string
		fail     bool
		want     string
		wantErr  bool
		given    []string
		to       string // the account given them besides own
		warnings string
	}{
		{"new or from an earlier release", "LocalSystem", nil, false, own, false, []string{data, rec}, "", ""},
		{"no account named is LocalSystem", "", []string{data}, false, own, false, []string{data, rec}, "", ""},
		{"its folders can't be given", "LocalSystem", nil, true, "LocalSystem", false, []string{data, rec}, "", "LocalSystem for now"},
		{"upgraded again", own, []string{strings.ToLower(data), rec}, false, own, false, nil, "", ""},
		{"given a new recordings folder", own, []string{data, `E:\Old`}, false, own, false, []string{rec}, "", ""},
		{"a new folder can't be given", own, []string{data}, true, own, true, []string{rec}, "", ""},
		{"an account the administrator chose keeps its folders' rights", chosen, []string{data, rec}, false, chosen, false, nil, "", ""},
		{"an account the administrator chose", chosen, nil, false, chosen, false, []string{data, rec}, chosen, ""},
		{"a chosen account given a new recordings folder", chosen, []string{data, `E:\Old`}, false, chosen, false, []string{rec}, chosen, ""},
		// Its rights may come from elsewhere, such as a NAS share.
		{"a chosen account's new folder can't be given", chosen, []string{data}, true, chosen, false, []string{rec}, chosen, `icacls "D:\Recordings" /grant "CORP\svc-vms:(OI)(CI)F"`},
	} {
		t.Run(c.name, func(t *testing.T) {
			var given []string
			to := "unset"
			give := func(account string, dirs ...string) error {
				given = append(given, dirs...)
				if len(dirs) > 0 {
					to = account
				}
				if c.fail && len(dirs) > 0 {
					return errors.New("access is denied")
				}
				return nil
			}
			var warn strings.Builder
			got, err := serviceAccountFor(c.cur, own, c.had, []string{data, rec}, give, &warn)
			if got != c.want || (err != nil) != c.wantErr || !slices.Equal(given, c.given) || (warn.Len() > 0) != (c.warnings != "") {
				t.Errorf("account %q, err %v, given %q, warning %q", got, err, given, warn.String())
			}
			if len(c.given) > 0 && to != c.to {
				t.Errorf("given to %q besides %s, want %q", to, own, c.to)
			}
			if c.warnings != "" && !strings.Contains(warn.String(), c.warnings) {
				t.Errorf("warning %q lacks %q", warn.String(), c.warnings)
			}
		})
	}
}

// A folder is limited to the system, administrators and the service's
// own account; when the service runs as an account an administrator
// chose, that account has full control of it too, named as icacls
// understands it.
func TestFolderGrants(t *testing.T) {
	const own = `NT SERVICE\amaxvms`
	base := []string{`D:\Video`, "/inheritance:r",
		"/grant:r", "*S-1-5-18:(OI)(CI)F",
		"/grant:r", "*S-1-5-32-544:(OI)(CI)F",
		"/grant:r", own + ":(OI)(CI)M"}
	for account, extra := range map[string]string{
		"":                            "",
		"LocalSystem":                 "",
		`nt service\AMAXVMS`:          "",
		`CORP\svc-vms`:                `CORP\svc-vms:(OI)(CI)F`,
		`svc-vms@corp.example`:        `svc-vms@corp.example:(OI)(CI)F`,
		`.\vmsuser`:                   `vmsuser:(OI)(CI)F`,
		`NT AUTHORITY\NetworkService`: `*S-1-5-20:(OI)(CI)F`,
		`NT AUTHORITY\LocalService`:   `*S-1-5-19:(OI)(CI)F`,
	} {
		want := slices.Clone(base)
		if extra != "" {
			want = append(want, "/grant:r", extra)
		}
		if got := folderGrants(`D:\Video`, own, account); !slices.Equal(got, want) {
			t.Errorf("%q: %q, want %q", account, got, want)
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
