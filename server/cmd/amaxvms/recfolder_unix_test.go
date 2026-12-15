//go:build linux || darwin

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Bucifer6/amax-vms/server/internal/media"
)

// realTempDir is a new temporary folder by its real path, with no
// symbolic link in it (macOS's /var is one).
func realTempDir(t *testing.T) string {
	t.Helper()
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// writeChosen writes the recordings-folder file, as the server does at
// first-run setup, or as its account could at any time.
func writeChosen(t *testing.T, dataDir, dir string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dataDir, media.RecordingsFolderFile), []byte(dir+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// onlySystemDirs makes the given folders the system folders for a test,
// so that temporary folders, under /tmp, may stand for recordings disks.
func onlySystemDirs(t *testing.T, dirs ...string) {
	t.Helper()
	old := systemDirs
	systemDirs = dirs
	t.Cleanup(func() { systemDirs = old })
}

// The service's account owns the data folder, so it can write the
// recordings-folder file. install runs as root on every upgrade, so it
// must not give the account, or let it write, whatever folder that file
// names: only a file root wrote is acted on (INPUT-1, SEC-1).
func TestTamperedRecordingsFolderIsNotGiven(t *testing.T) {
	data, victim := realTempDir(t), realTempDir(t)
	os.Chmod(data, 0o700)
	os.WriteFile(filepath.Join(victim, "shadow"), []byte("root:x"), 0o600)
	writeChosen(t, data, victim)
	onlySystemDirs(t, "/etc", "/usr")

	// Written by the service's account: someone other than root.
	var warn bytes.Buffer
	shown, give := chosenRecordingsFor(data, os.Geteuid()+1, &warn)
	if give != "" {
		t.Errorf("a folder the service's account named is given to it: %q", give)
	}
	if shown != victim {
		t.Errorf("shown %q, want %q: the server still records there", shown, victim)
	}

	// Even a file root wrote never names a system folder, nor one with a
	// line break, which would add lines to the service's definition.
	for _, bad := range []string{
		"/etc",
		"/usr/local/bin",
		"/",
		filepath.Dir(data),
		data + "/x\nExecStartPre=+" + data + "/x.sh",
		"relative/video",
		victim + "/../" + filepath.Base(victim),
	} {
		writeChosen(t, data, bad)
		warn.Reset()
		shown, give := chosenRecordingsFor(data, os.Geteuid(), &warn)
		if give != "" {
			t.Errorf("%q: given %q", bad, give)
		}
		if strings.ContainsAny(shown, "\n\r") {
			t.Errorf("%q: shown %q", bad, shown)
		}
		if warn.Len() == 0 {
			t.Errorf("%q: refused without a word", bad)
		}
	}

	// Nor one reached through a symbolic link the account could make in
	// its own folder.
	link := filepath.Join(data, "rec")
	if err := os.Symlink(victim, link); err != nil {
		t.Fatal(err)
	}
	writeChosen(t, data, link)
	if _, give := chosenRecordingsFor(data, os.Geteuid(), &warn); give != "" {
		t.Errorf("a folder behind a symbolic link is given: %q", give)
	}
}

// What the finders did, with the real owner check: the data folder
// belongs to the service's account (nobody stands in for it), which
// wrote a root-owned folder into the file.
func TestInstallIgnoresAServiceWrittenFolderAsRoot(t *testing.T) {
	if os.Geteuid() != 0 || runtime.GOOS != "linux" {
		t.Skip("changing owners needs root")
	}
	data, victim := realTempDir(t), realTempDir(t)
	writeChosen(t, data, victim)
	const nobody = 65534
	for _, p := range []string{data, filepath.Join(data, media.RecordingsFolderFile)} {
		if err := os.Chown(p, nobody, nobody); err != nil {
			t.Fatal(err)
		}
	}
	onlySystemDirs(t, "/etc", "/usr")
	if _, give := chosenRecordings(data, &bytes.Buffer{}); give != "" {
		t.Errorf("install would give %q to the service's account", give)
	}
}

// A folder root picked, as a service that ran as root (macOS before
// 0.19) did at first-run setup, is given to the account it now runs as,
// recordings and all, when it holds the recordings marker or is empty.
func TestRootWrittenRecordingsFolderIsGiven(t *testing.T) {
	data := realTempDir(t)
	os.Chmod(data, 0o700)
	onlySystemDirs(t, "/etc", "/usr")

	rec := realTempDir(t)
	if err := media.MarkRecordingsDir(rec); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(rec, "seg.mp4"), []byte("x"), 0o600)
	writeChosen(t, data, rec)
	var warn bytes.Buffer
	if shown, give := chosenRecordingsFor(data, os.Geteuid(), &warn); shown != rec || give != rec {
		t.Errorf("a marked recordings folder: shown %q give %q (%s)", shown, give, warn.String())
	}

	empty := realTempDir(t)
	writeChosen(t, data, empty+"/")
	if _, give := chosenRecordingsFor(data, os.Geteuid(), &warn); give != empty {
		t.Errorf("an empty folder, typed with a / at its end: give %q", give)
	}

	// A folder with other files and no marker is no recordings folder.
	other := realTempDir(t)
	os.WriteFile(filepath.Join(other, "passwd"), []byte("x"), 0o600)
	writeChosen(t, data, other)
	warn.Reset()
	if _, give := chosenRecordingsFor(data, os.Geteuid(), &warn); give != "" || warn.Len() == 0 {
		t.Errorf("a folder of other files: give %q (%q)", give, warn.String())
	}

	// A folder missing (its disk isn't connected) is left for later.
	missing := filepath.Join(rec, "gone")
	writeChosen(t, data, missing)
	if shown, give := chosenRecordingsFor(data, os.Geteuid(), &warn); shown != missing || give != "" {
		t.Errorf("a missing folder: shown %q give %q", shown, give)
	}

	// Anyone may write a data folder others can write to.
	writeChosen(t, data, rec)
	os.Chmod(data, 0o777)
	if _, give := chosenRecordingsFor(data, os.Geteuid(), &warn); give != "" {
		t.Errorf("a file in a folder anyone can write: give %q", give)
	}
}

// The Admin Tool's Save installs the service again as root: a folder
// only the recordings-folder file names is not given then either.
func TestAdminToolDoesNotGiveATamperedRecordingsFolder(t *testing.T) {
	data, victim := realTempDir(t), realTempDir(t)
	writeChosen(t, data, victim)
	svc := &fakeService{exe: "/opt/amaxvms/amaxvms", args: []string{"serve", "-data", data, "-listen", ":7443"}}
	tool := newAdminTool(svc, "127.0.0.1:5000")
	call := adminClient(t, tool)
	if w := call("PUT", "/api/settings", map[string]any{"retention_days": 20}); w.Code != 200 {
		t.Fatalf("settings %d %s", w.Code, w.Body)
	}
	if svc.appliedR != "" {
		t.Errorf("the Admin Tool gives %q to the service's account", svc.appliedR)
	}
}
