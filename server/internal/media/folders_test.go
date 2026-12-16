//go:build unix

package media

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// Each folder rule of section 6.2, in New and Known modes.
func TestCheckRecordingFolder(t *testing.T) {
	root := t.TempDir()
	data := filepath.Join(root, "data")
	prog := filepath.Join(root, "prog")
	disk1 := filepath.Join(root, "video1")
	for _, d := range []string{data, prog, disk1, filepath.Join(root, "files"), filepath.Join(root, "theirs"), filepath.Join(root, "real")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "files", "notes.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{RecordingsMarker, ".DS_Store", "lost+found", ".Trash-1000", "._video.mp4"} {
		if err := os.WriteFile(filepath.Join(root, "real", name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// A typical server home: only dot files, which are a person's files
	// all the same.
	dots := filepath.Join(root, "dots")
	if err := os.MkdirAll(filepath.Join(dots, ".ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".bashrc", ".profile", filepath.Join(".ssh", "authorized_keys")} {
		if err := os.WriteFile(filepath.Join(dots, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := WriteMarker(filepath.Join(root, "theirs"), Marker{Server: "9999888877776666", Disk: "00000000000000aa"}); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "real"), filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	oldSys, oldRoot, oldHomes := systemFolders, folderMountRoot, homeFolders
	t.Cleanup(func() { systemFolders, folderMountRoot, homeFolders = oldSys, oldRoot, oldHomes })
	homeFolders = func() []string { return []string{filepath.Join(root, "home")} }
	systemFolders = func() []string { return []string{filepath.Join(root, "etc"), filepath.Join(root, "var")} }
	folderMountRoot = func(dir string) bool { return dir == filepath.Join(root, "mnt") }

	env := FolderEnv{DataDir: data, ProgramDir: prog, ServerID: "1111222233334444", Adopted: []string{"5555666677778888"},
		Disks: []store.RecordingDisk{{ID: 1, Label: "Disk 1", Path: disk1}}}
	for _, c := range []struct {
		name string
		dir  string
		mode CheckMode
		env  func(FolderEnv) FolderEnv
		code string
		why  string
	}{
		{"new and empty", filepath.Join(root, "video2"), CheckNew, nil, "", ""},
		{"a marker and files a desktop leaves", filepath.Join(root, "real"), CheckNew, nil, "", ""},
		{"relative", "video2", CheckNew, nil, FolderBadPath, WhyRelative},
		{"control character", filepath.Join(root, "vid\neo"), CheckKnown, nil, FolderBadPath, WhyControl},
		{"listed", disk1, CheckKnown, nil, FolderAlreadyAdded, ""},
		{"inside a disk", filepath.Join(disk1, "more"), CheckKnown, nil, FolderNested, ""},
		{"holds a disk", root, CheckKnown, nil, FolderNested, ""},
		{"link", filepath.Join(root, "link", "video"), CheckNew, nil, FolderBadPath, WhyLink},
		{"link, known", filepath.Join(root, "link", "video"), CheckKnown, nil, "", ""},
		{"hidden", filepath.Join(root, ".hidden", "video"), CheckNew, nil, FolderBadPath, WhyHidden},
		{"system", filepath.Join(root, "etc", "video"), CheckNew, nil, FolderBadPath, WhySystem},
		{"mount point", filepath.Join(root, "mnt"), CheckNew, nil, FolderBadPath, WhyMountRoot},
		{"data folder", data, CheckNew, nil, FolderBadPath, WhyDataFolder},
		{"holds the program", filepath.Join(root, "prog"), CheckNew, nil, FolderBadPath, WhyDataFolder},
		{"not empty", filepath.Join(root, "files"), CheckNew, nil, FolderNotEmpty, ""},
		{"only dot files", dots, CheckNew, nil, FolderNotEmpty, ""},
		{"a home", filepath.Join(root, "home", "bob"), CheckNew, nil, FolderBadPath, WhyHome},
		{"a home's Library", filepath.Join(root, "home", "bob", "library"), CheckNew, nil, FolderBadPath, WhyHome},
		{"in a home's Library", filepath.Join(root, "home", "bob", "Library", "video"), CheckNew, nil, FolderBadPath, WhyHome},
		{"in a home", filepath.Join(root, "home", "bob", "video"), CheckNew, nil, "", ""},
		{"give: a home", filepath.Join(root, "home", "bob"), CheckGive, nil, FolderBadPath, WhyHome},
		{"give: a home's Library", filepath.Join(root, "home", "bob", "Library"), CheckGive, nil, FolderBadPath, WhyHome},
		{"another server's", filepath.Join(root, "theirs"), CheckNew, nil, FolderForeign, ""},
		{"another server's, taken over", filepath.Join(root, "theirs"), CheckNew, func(e FolderEnv) FolderEnv { e.Adopt = true; return e }, "", ""},
		{"one it took over", filepath.Join(root, "theirs"), CheckNew,
			func(e FolderEnv) FolderEnv { e.Adopted = append(e.Adopted, "9999888877776666"); return e }, "", ""},
		// Give: the rules on the path, not those on what it holds.
		{"give: not empty", filepath.Join(root, "files"), CheckGive, nil, "", ""},
		{"give: another server's", filepath.Join(root, "theirs"), CheckGive, nil, "", ""},
		{"give: listed", disk1, CheckGive, nil, FolderAlreadyAdded, ""},
		{"give: link", filepath.Join(root, "link", "video"), CheckGive, nil, FolderBadPath, WhyLink},
		{"give: hidden", filepath.Join(root, ".hidden", "video"), CheckGive, nil, FolderBadPath, WhyHidden},
		{"give: system", filepath.Join(root, "etc"), CheckGive, nil, FolderBadPath, WhySystem},
		{"give: mount point", filepath.Join(root, "mnt"), CheckGive, nil, FolderBadPath, WhyMountRoot},
		{"give: data folder", data, CheckGive, nil, FolderBadPath, WhyDataFolder},
		{"give: <data>/recordings", filepath.Join(data, "recordings"), CheckGive, nil, "", ""},
	} {
		e := env
		if c.env != nil {
			e = c.env(env)
		}
		err := CheckRecordingFolder(c.dir, e, c.mode)
		var fe *FolderError
		switch {
		case c.code == "" && err != nil:
			t.Errorf("%s: %v", c.name, err)
		case c.code != "" && (!errors.As(err, &fe) || fe.Code != c.code || fe.Why != c.why):
			t.Errorf("%s: %v (%+v), want %s %s", c.name, err, fe, c.code, c.why)
		}
	}

	// <data>/recordings is Known, even with the data folder in a system
	// folder (/var/lib/amaxvms, /Library/Application Support/Amax VMS).
	varData := filepath.Join(root, "var", "lib", "amaxvms")
	e := env
	e.DataDir = varData
	own := filepath.Join(varData, "recordings")
	if m := e.ModeFor(own, Marker{}); m != CheckKnown {
		t.Errorf("<data>/recordings is checked in mode %d", m)
	}
	if err := CheckRecordingFolder(own, e, CheckNew); err != nil {
		t.Errorf("<data>/recordings under a system folder: %v", err)
	}
	if m := e.ModeFor(filepath.Join(root, "theirs"), Marker{Server: "1111222233334444"}); m != CheckKnown {
		t.Errorf("a folder this server marked: mode %d", m)
	}
	if m := e.ModeFor(filepath.Join(root, "theirs"), Marker{Server: "9999888877776666"}); m != CheckNew {
		t.Errorf("another server's folder: mode %d", m)
	}
}
