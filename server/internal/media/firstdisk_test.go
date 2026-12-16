package media

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

const (
	thisServer  = "1111222233334444"
	otherServer = "9999888877776666"
	oldDisk     = "6c1e0b9a2f4d8e73"
)

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func openStore(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// twoCameras are a camera recording both streams and one recording only
// its main stream.
func twoCameras() []store.Camera {
	streams := []store.Stream{{Name: "Main", Width: 1920, Height: 1080, RTSPURL: "rtsp://10.0.0.1/a"}, {Name: "Sub", Width: 640, Height: 360, RTSPURL: "rtsp://10.0.0.1/b"}}
	return []store.Camera{{ID: 1, Streams: streams}, {ID: 2, RecordStreams: "hi", Streams: streams}}
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readMarkerText(t *testing.T, dir string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, RecordingsMarker))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestMarker(t *testing.T) {
	dir := t.TempDir()
	if _, err := ReadMarker(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("no marker: %v", err)
	}
	// Markers from before recording disks, and empty ones made by hand,
	// have no ids.
	for _, text := range []string{markerText, "", "Amax VMS records video into this folder.\r\n"} {
		writeFile(t, filepath.Join(dir, RecordingsMarker), text)
		if m, err := ReadMarker(dir); err != nil || m != (Marker{}) {
			t.Errorf("legacy %q: %+v %v", text, m, err)
		}
	}
	want := Marker{Server: thisServer, Disk: oldDisk}
	if err := WriteMarker(dir, want); err != nil {
		t.Fatal(err)
	}
	if got := readMarkerText(t, dir); got != markerText+"server: "+thisServer+"\ndisk: "+oldDisk+"\n" {
		t.Errorf("written %q", got)
	}
	if m, err := ReadMarker(dir); err != nil || m != want {
		t.Errorf("read back %+v %v", m, err)
	}
	// Written whole, by a rename: nothing is left beside it.
	if ents, _ := os.ReadDir(dir); len(ents) != 1 {
		t.Errorf("files left: %v", ents)
	}
	writeFile(t, filepath.Join(dir, RecordingsMarker), "Amax VMS\r\nserver:  "+thisServer+" \r\ndisk:"+oldDisk+"\r\nsomething: new\r\n")
	if m, err := ReadMarker(dir); err != nil || m != want {
		t.Errorf("Windows line ends and a later line: %+v %v", m, err)
	}
	for _, text := range []string{"disk: 6C1E0B9A2F4D8E73\n", "disk: 6c1e\n", "server: a b\n", "disk: " + oldDisk + "\ndisk: " + oldDisk + "\n", "server:\n"} {
		writeFile(t, filepath.Join(dir, RecordingsMarker), text)
		if _, err := ReadMarker(dir); !errors.Is(err, ErrBadMarker) {
			t.Errorf("%q: %v, want ErrBadMarker", text, err)
		}
	}
	// The good lines of a marker with a bad one are still read.
	for text, want := range map[string]Marker{
		"server: nas 1\ndisk: " + oldDisk + "\n":                              {Disk: oldDisk},
		"server: " + thisServer + "\ndisk: 6c1e\n":                            {Server: thisServer},
		"disk: " + oldDisk + "\ndisk: " + oldDisk + "\nserver: " + thisServer: {Server: thisServer},
		"server: a\nserver: b\nserver: c\n":                                   {},
	} {
		writeFile(t, filepath.Join(dir, RecordingsMarker), text)
		if m, err := ReadMarker(dir); !errors.Is(err, ErrBadMarker) || m != want {
			t.Errorf("%q: %+v %v, want %+v", text, m, err, want)
		}
	}
	// Only the first 4 KiB are read.
	writeFile(t, filepath.Join(dir, RecordingsMarker), strings.Repeat("x", maxMarker)+"\ndisk: "+oldDisk+"\n")
	if m, err := ReadMarker(dir); err != nil || m.Disk != "" {
		t.Errorf("past 4 KiB: %+v %v", m, err)
	}
	if err := WriteMarker(dir, Marker{Disk: "nothex"}); !errors.Is(err, ErrBadMarker) {
		t.Errorf("bad disk written: %v", err)
	}
	if err := WriteMarker(dir, Marker{}); err != nil || readMarkerText(t, dir) != markerText {
		t.Errorf("legacy written: %v", err)
	}
}

func TestRecordedPaths(t *testing.T) {
	if got := RecordedPaths(twoCameras()); !slices.Equal(got, []string{"cam1_hi", "cam1_lo", "cam2_hi"}) {
		t.Errorf("recorded %v", got)
	}
	if got := RecordedPaths(nil); got == nil || len(got) != 0 {
		t.Errorf("none: %v", got)
	}
}

// homesOn lists the streams homed on disk id.
func homesOn(t *testing.T, s *store.Store, id int64) []string {
	t.Helper()
	homes, err := s.StreamHomes(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, h := range homes {
		if h.DiskID == id && h.PreferredID == id {
			out = append(out, h.Path)
		}
	}
	return out
}

// An existing install needs no step: the first start makes the folder in
// use the first disk, from the data folder, the folder picked at setup
// or the -recordings folder (D7).
func TestStartRecordingDisksMakesTheFolderInUseTheFirstDisk(t *testing.T) {
	ctx := context.Background()

	// <data>/recordings: made and marked, as it is the data folder's own.
	s := openStore(t)
	data := t.TempDir()
	in := RecordingsInUse{DataDir: data, ServerID: thisServer}
	id, err := StartRecordingDisks(ctx, s, in, twoCameras(), quiet())
	if err != nil || id != 1 {
		t.Fatalf("data folder: %d %v", id, err)
	}
	d, _ := s.RecordingDisk(ctx, id)
	if d.Path != filepath.Join(data, "recordings") || d.Origin != store.DiskFirst || d.Label != "Disk 1" {
		t.Errorf("disk %+v", d)
	}
	if m, err := ReadMarker(d.Path); err != nil || m != (Marker{Server: thisServer, Disk: d.UID}) {
		t.Errorf("marker %+v %v", m, err)
	}
	if got := homesOn(t, s, id); !slices.Equal(got, []string{"cam1_hi", "cam1_lo", "cam2_hi"}) {
		t.Errorf("homes %v", got)
	}
	// The next start finds it.
	if again, err := StartRecordingDisks(ctx, s, in, twoCameras(), quiet()); err != nil || again != id {
		t.Errorf("second start: %d %v", again, err)
	}
	if disks, _ := s.RecordingDisks(ctx); len(disks) != 1 {
		t.Errorf("disks %+v", disks)
	}

	// The folder picked at setup, with the marker install wrote: its
	// lines are filled in, after the first.
	s = openStore(t)
	chosen := filepath.Join(t.TempDir(), "video")
	if err := MarkRecordingsDir(chosen); err != nil {
		t.Fatal(err)
	}
	id, err = StartRecordingDisks(ctx, s, RecordingsInUse{DataDir: t.TempDir(), Dir: chosen, ServerID: thisServer}, nil, quiet())
	if err != nil || id != 1 {
		t.Fatalf("chosen folder: %d %v", id, err)
	}
	d, _ = s.RecordingDisk(ctx, id)
	if d.Path != chosen || d.Origin != store.DiskFirst {
		t.Errorf("disk %+v", d)
	}
	if got := readMarkerText(t, chosen); got != markerText+"server: "+thisServer+"\ndisk: "+d.UID+"\n" {
		t.Errorf("marker %q", got)
	}

	// -recordings, given as a relative path.
	s = openStore(t)
	base := t.TempDir()
	t.Chdir(base)
	if err := MarkRecordingsDir(filepath.Join(base, "rec")); err != nil {
		t.Fatal(err)
	}
	id, err = StartRecordingDisks(ctx, s, RecordingsInUse{DataDir: t.TempDir(), Dir: "rec", Fixed: true, ServerID: thisServer}, twoCameras(), quiet())
	if err != nil || id != 1 {
		t.Fatalf("flag folder: %d %v", id, err)
	}
	if d, _ = s.RecordingDisk(ctx, id); d.Path != filepath.Join(base, "rec") || d.Origin != store.DiskFlag {
		t.Errorf("disk %+v", d)
	}
}

// A reinstall over the same folder takes the folder over: the disk keeps
// the id in its marker, the marker gets the new server's id, the old one
// is adopted and the audit log says so (P1).
func TestStartRecordingDisksAdoptsAnEarlierInstallsFolder(t *testing.T) {
	ctx := context.Background()
	s := openStore(t)
	rec := t.TempDir()
	if err := WriteMarker(rec, Marker{Server: otherServer, Disk: oldDisk}); err != nil {
		t.Fatal(err)
	}
	id, err := StartRecordingDisks(ctx, s, RecordingsInUse{DataDir: t.TempDir(), Dir: rec, Fixed: true, ServerID: thisServer}, twoCameras(), quiet())
	if err != nil || id != 1 {
		t.Fatalf("start: %d %v", id, err)
	}
	if d, _ := s.RecordingDisk(ctx, id); d.UID != oldDisk || d.Origin != store.DiskFlag {
		t.Errorf("disk %+v", d)
	}
	if m, _ := ReadMarker(rec); m != (Marker{Server: thisServer, Disk: oldDisk}) {
		t.Errorf("marker %+v", m)
	}
	if l, _ := s.AdoptedServers(ctx); !slices.Equal(l, []string{otherServer}) {
		t.Errorf("adopted %v", l)
	}
	log, _ := s.AuditLog(ctx, 5)
	if len(log) != 1 || log[0].Action != "recording_disk.adopt" || log[0].Actor != "server" || !strings.Contains(log[0].Target, "recordings from server "+otherServer+" taken over") {
		t.Errorf("audit %+v", log)
	}

	// The same server's own marker adopts nothing.
	s = openStore(t)
	rec = t.TempDir()
	if err := WriteMarker(rec, Marker{Server: thisServer, Disk: oldDisk}); err != nil {
		t.Fatal(err)
	}
	if _, err := StartRecordingDisks(ctx, s, RecordingsInUse{DataDir: t.TempDir(), Dir: rec, ServerID: thisServer}, nil, quiet()); err != nil {
		t.Fatal(err)
	}
	if l, _ := s.AdoptedServers(ctx); len(l) != 0 {
		t.Errorf("adopted %v", l)
	}
	if log, _ := s.AuditLog(ctx, 5); len(log) != 0 {
		t.Errorf("audit %+v", log)
	}
}

// Start-up only reads a folder of its own: it never makes or marks one,
// which may be the empty mount point of a disk that is not connected.
func TestStartRecordingDisksNeverMarksAFolderOfItsOwn(t *testing.T) {
	ctx := context.Background()
	for name, prepare := range map[string]func(dir string){
		"missing":     func(string) {},
		"mount point": func(dir string) { os.MkdirAll(dir, 0o700) },
	} {
		s := openStore(t)
		dir := filepath.Join(t.TempDir(), "mnt")
		prepare(dir)
		id, err := StartRecordingDisks(ctx, s, RecordingsInUse{DataDir: t.TempDir(), Dir: dir, Fixed: true, ServerID: thisServer}, nil, quiet())
		if err != nil || id != 1 {
			t.Fatalf("%s: %d %v", name, id, err)
		}
		if _, err := os.Stat(filepath.Join(dir, RecordingsMarker)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s: marked: %v", name, err)
		}
		if _, err := os.Stat(dir); name == "missing" && !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s: made: %v", name, err)
		}
	}
	// A marker with lines the server did not write is written afresh.
	s := openStore(t)
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, RecordingsMarker), "disk: oops\n")
	id, err := StartRecordingDisks(ctx, s, RecordingsInUse{DataDir: t.TempDir(), Dir: dir, ServerID: thisServer}, nil, quiet())
	if err != nil || id != 1 {
		t.Fatal(id, err)
	}
	d, _ := s.RecordingDisk(ctx, id)
	if m, err := ReadMarker(dir); err != nil || m.Disk != d.UID {
		t.Errorf("marker %+v %v", m, err)
	}
}

// A marker that could not be written at the first start is filled in
// at a later one; a marker of another disk is left alone.
func TestStartRecordingDisksFillsTheMarkerLater(t *testing.T) {
	ctx := context.Background()
	s := openStore(t)
	rec := t.TempDir()
	if err := MarkRecordingsDir(rec); err != nil {
		t.Fatal(err)
	}
	d, _, err := s.EnsureFirstDisk(ctx, store.FirstDisk{Path: rec, Origin: store.DiskFirst})
	if err != nil {
		t.Fatal(err)
	}
	in := RecordingsInUse{DataDir: t.TempDir(), Dir: rec, ServerID: thisServer}
	if id, err := StartRecordingDisks(ctx, s, in, nil, quiet()); err != nil || id != d.ID {
		t.Fatal(id, err)
	}
	if m, _ := ReadMarker(rec); m != (Marker{Server: thisServer, Disk: d.UID}) {
		t.Errorf("marker %+v", m)
	}
	// Its own marker from another server: rewritten, the server adopted.
	if err := WriteMarker(rec, Marker{Server: otherServer, Disk: d.UID}); err != nil {
		t.Fatal(err)
	}
	if _, err := StartRecordingDisks(ctx, s, in, nil, quiet()); err != nil {
		t.Fatal(err)
	}
	if m, _ := ReadMarker(rec); m != (Marker{Server: thisServer, Disk: d.UID}) {
		t.Errorf("marker %+v", m)
	}
	if l, _ := s.AdoptedServers(ctx); !slices.Equal(l, []string{otherServer}) {
		t.Errorf("adopted %v", l)
	}
	// Another disk's marker stays as it is.
	if err := WriteMarker(rec, Marker{Server: otherServer, Disk: oldDisk}); err != nil {
		t.Fatal(err)
	}
	var logged bytes.Buffer
	if id, err := StartRecordingDisks(ctx, s, in, nil, slog.New(slog.NewTextHandler(&logged, nil))); err != nil || id != d.ID {
		t.Fatal(id, err)
	}
	if m, _ := ReadMarker(rec); m != (Marker{Server: otherServer, Disk: oldDisk}) {
		t.Errorf("another disk's marker changed: %+v", m)
	}
	if !strings.Contains(logged.String(), "names another recording disk") {
		t.Errorf("not logged: %s", logged.String())
	}
}

// A -recordings folder that is not listed is added as a disk; a folder
// named only by the recordings-folder file is not (section 6.3).
func TestStartRecordingDisksAddsTheRecordingsFlagFolder(t *testing.T) {
	ctx := context.Background()
	s := openStore(t)
	first := t.TempDir()
	if err := WriteMarker(first, Marker{Server: thisServer, Disk: oldDisk}); err != nil {
		t.Fatal(err)
	}
	if _, err := StartRecordingDisks(ctx, s, RecordingsInUse{DataDir: t.TempDir(), Dir: first, ServerID: thisServer}, twoCameras(), quiet()); err != nil {
		t.Fatal(err)
	}
	flag := t.TempDir()
	if err := WriteMarker(flag, Marker{Server: otherServer, Disk: "00000000000000aa"}); err != nil {
		t.Fatal(err)
	}
	id, err := StartRecordingDisks(ctx, s, RecordingsInUse{DataDir: t.TempDir(), Dir: flag, Fixed: true, ServerID: thisServer}, twoCameras(), quiet())
	if err != nil || id != 2 {
		t.Fatalf("flag folder: %d %v", id, err)
	}
	d, _ := s.RecordingDisk(ctx, id)
	if d.UID != "00000000000000aa" || d.Origin != store.DiskFlag || d.Label != "Disk 2" {
		t.Errorf("disk %+v", d)
	}
	if m, _ := ReadMarker(flag); m != (Marker{Server: thisServer, Disk: d.UID}) {
		t.Errorf("marker %+v", m)
	}
	if l, _ := s.AdoptedServers(ctx); !slices.Equal(l, []string{otherServer}) {
		t.Errorf("adopted %v", l)
	}
	if log, _ := s.AuditLog(ctx, 5); len(log) != 1 || log[0].Action != "recording_disk.adopt" {
		t.Errorf("audit %+v", log)
	}
	// The streams stay homed where they were.
	if got := homesOn(t, s, 1); len(got) != 3 {
		t.Errorf("homes on disk 1: %v", got)
	}

	// A -recordings folder holding a listed disk's marker is not added.
	copyOf := t.TempDir()
	if err := WriteMarker(copyOf, Marker{Server: thisServer, Disk: oldDisk}); err != nil {
		t.Fatal(err)
	}
	if id, err := StartRecordingDisks(ctx, s, RecordingsInUse{DataDir: t.TempDir(), Dir: copyOf, Fixed: true, ServerID: thisServer}, nil, quiet()); err != nil || id != 0 {
		t.Errorf("another disk's folder: %d %v", id, err)
	}
	// Nor one the recordings-folder file names.
	if id, err := StartRecordingDisks(ctx, s, RecordingsInUse{DataDir: t.TempDir(), Dir: t.TempDir(), ServerID: thisServer}, nil, quiet()); err != nil || id != 0 {
		t.Errorf("an unlisted chosen folder: %d %v", id, err)
	}
	if disks, _ := s.RecordingDisks(ctx); len(disks) != 2 {
		t.Errorf("disks %+v", disks)
	}
}

// A -recordings folder whose marker names a listed disk that is no
// longer at its own folder is that disk, connected somewhere else now (a
// drive letter or mount point that changed): the disk moves there, and
// the move is audited.
func TestStartRecordingDisksMovesADiskToTheRecordingsFlagFolder(t *testing.T) {
	ctx := context.Background()
	s := openStore(t)
	was := filepath.Join(t.TempDir(), "video")
	if err := os.Mkdir(was, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := WriteMarker(was, Marker{Server: thisServer, Disk: oldDisk}); err != nil {
		t.Fatal(err)
	}
	if id, err := StartRecordingDisks(ctx, s, RecordingsInUse{DataDir: t.TempDir(), Dir: was, Fixed: true, ServerID: thisServer}, twoCameras(), quiet()); err != nil || id != 1 {
		t.Fatal(id, err)
	}
	// The disk is now mounted somewhere else, and the old folder is gone.
	now := t.TempDir()
	if err := os.Rename(filepath.Join(was, RecordingsMarker), filepath.Join(now, RecordingsMarker)); err != nil {
		t.Fatal(err)
	}
	id, err := StartRecordingDisks(ctx, s, RecordingsInUse{DataDir: t.TempDir(), Dir: now, Fixed: true, ServerID: thisServer}, nil, quiet())
	if err != nil || id != 1 {
		t.Fatalf("moved disk: %d %v", id, err)
	}
	d, _ := s.RecordingDisk(ctx, 1)
	if !store.SameDiskPath(d.Path, now) || d.UID != oldDisk {
		t.Errorf("disk %+v, want it at %s", d, now)
	}
	if disks, _ := s.RecordingDisks(ctx); len(disks) != 1 {
		t.Errorf("disks %+v", disks)
	}
	if log, _ := s.AuditLog(ctx, 5); len(log) == 0 || log[0].Action != "recording_disk.relocate" || !strings.Contains(log[0].Target, "moved from "+was) {
		t.Errorf("audit %+v", log)
	}
	if m, _ := ReadMarker(now); m != (Marker{Server: thisServer, Disk: oldDisk}) {
		t.Errorf("marker %+v", m)
	}
}

// A problem raised under a bare key while the disk was listed already (a
// downgrade to 0.19.x and an upgrade again) is taken up under the disk's
// key at the next start, keeping when it began (P14). A folder that is
// not a disk keeps the bare keys, which the health monitor uses for it.
func TestStartRecordingDisksTakesUpBareProblemsAtEveryStart(t *testing.T) {
	ctx := context.Background()
	s := openStore(t)
	in := RecordingsInUse{DataDir: t.TempDir(), ServerID: thisServer}
	id, err := StartRecordingDisks(ctx, s, in, twoCameras(), quiet())
	if err != nil || id != 1 {
		t.Fatal(id, err)
	}
	began := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	raise := func(keys ...string) {
		t.Helper()
		var list []store.RaisedHealthProblem
		for _, k := range keys {
			list = append(list, store.RaisedHealthProblem{Key: k, Severity: "critical", Area: store.HealthStorage, Title: k, Since: began})
		}
		if err := s.SetRaisedHealthProblems(ctx, list); err != nil {
			t.Fatal(err)
		}
	}
	raised := func() string {
		t.Helper()
		list, err := s.RaisedHealthProblems(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, p := range list {
			if !p.Since.Equal(began) {
				t.Errorf("%s lost when it began: %v", p.Key, p.Since)
			}
			out = append(out, p.Key)
		}
		return strings.Join(out, " ")
	}
	raise("storage.full", "camera.offline:2")
	if again, err := StartRecordingDisks(ctx, s, in, twoCameras(), quiet()); err != nil || again != id {
		t.Fatal(again, err)
	}
	if got := raised(); got != "storage.full:1 camera.offline:2" {
		t.Errorf("after the upgrade again: %s", got)
	}

	// A folder the recordings-folder file names that is not listed.
	raise("storage.full")
	if id, err := StartRecordingDisks(ctx, s, RecordingsInUse{DataDir: t.TempDir(), Dir: t.TempDir(), ServerID: thisServer}, nil, quiet()); err != nil || id != 0 {
		t.Fatal(id, err)
	}
	if got := raised(); got != "storage.full" {
		t.Errorf("not a disk: %s", got)
	}
}

// hangMarkers makes reading and writing marker files hang until the test
// ends, as on a hard-mounted network folder whose server is down, and
// shortens the wait for them. It returns a channel that gets a value as
// each call starts.
func hangMarkers(t *testing.T, read, write bool) <-chan string {
	t.Helper()
	wait, r, w := markerWait, readMarker, writeMarker
	markerWait = 50 * time.Millisecond
	hang := make(chan struct{})
	started := make(chan string, 16)
	if read {
		readMarker = func(string) (Marker, error) {
			started <- "read"
			<-hang
			return Marker{}, errors.New("answered late")
		}
	}
	if write {
		writeMarker = func(string, Marker) error {
			started <- "write"
			<-hang
			return errors.New("answered late")
		}
	}
	t.Cleanup(func() {
		close(hang)
		markerWait, readMarker, writeMarker = wait, r, w
	})
	return started
}

// A recordings folder that hangs does not stop the server starting: the
// disk is still made or kept, and its marker is left for a later start
// (D6, P5).
func TestStartRecordingDisksDoesNotWaitForAHungFolder(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name        string
		read, write bool
		listed      bool
	}{
		{"first start, the read hangs", true, false, false},
		{"listed disk, the read hangs", true, false, true},
		{"first start, the write hangs", false, true, false},
		{"listed disk, the write hangs", false, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := openStore(t)
			rec := t.TempDir()
			if err := MarkRecordingsDir(rec); err != nil {
				t.Fatal(err)
			}
			if tc.listed {
				if _, _, err := s.EnsureFirstDisk(ctx, store.FirstDisk{Path: rec, Origin: store.DiskFirst}); err != nil {
					t.Fatal(err)
				}
			}
			started := hangMarkers(t, tc.read, tc.write)
			var logged bytes.Buffer
			begin := time.Now()
			id, err := StartRecordingDisks(ctx, s, RecordingsInUse{DataDir: t.TempDir(), Dir: rec, ServerID: thisServer}, twoCameras(),
				slog.New(slog.NewTextHandler(&logged, nil)))
			if took := time.Since(begin); took > 3*time.Second {
				t.Errorf("start waited %v for the folder", took)
			}
			if err != nil || id != 1 {
				t.Fatalf("start: %d %v", id, err)
			}
			if got := <-started; tc.read && got != "read" || tc.write && got != "write" {
				t.Errorf("hung in %s", got)
			}
			if !strings.Contains(logged.String(), "did not answer") {
				t.Errorf("not logged: %s", logged.String())
			}
			if got := homesOn(t, s, 1); !tc.listed && len(got) != 3 {
				t.Errorf("homes %v", got)
			}
			// No other call: a marker that could not be read is not written.
			select {
			case got := <-started:
				t.Errorf("then a %s", got)
			default:
			}
			if got := readMarkerText(t, rec); got != markerText {
				t.Errorf("marker %q", got)
			}
		})
	}
}

// The server a -recordings folder came from is saved with the disk, in
// one step: when it can't be, the disk is not added and the marker keeps
// that server's id, so the start after can take the folder over (P1).
func TestStartRecordingDisksKeepsTheMarkerWhenTheAdoptionFails(t *testing.T) {
	ctx := context.Background()
	data := t.TempDir()
	s, err := store.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if _, err := StartRecordingDisks(ctx, s, RecordingsInUse{DataDir: t.TempDir(), ServerID: thisServer}, nil, quiet()); err != nil {
		t.Fatal(err)
	}
	// The list of adopted servers can't be read, so none can be added.
	raw, err := sql.Open("sqlite", "file:"+filepath.Join(data, "amaxvms.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if _, err := raw.Exec(`INSERT INTO settings (key, value) VALUES ('recording_adopted_servers', 'not a list')`); err != nil {
		t.Fatal(err)
	}
	flag := t.TempDir()
	if err := WriteMarker(flag, Marker{Server: otherServer, Disk: "00000000000000aa"}); err != nil {
		t.Fatal(err)
	}
	if id, err := StartRecordingDisks(ctx, s, RecordingsInUse{DataDir: t.TempDir(), Dir: flag, Fixed: true, ServerID: thisServer}, nil, quiet()); err == nil || id != 0 {
		t.Fatalf("added without the server it came from: %d %v", id, err)
	}
	if m, _ := ReadMarker(flag); m != (Marker{Server: otherServer, Disk: "00000000000000aa"}) {
		t.Errorf("marker %+v: the other server's id is lost", m)
	}
	if disks, _ := s.RecordingDisks(ctx); len(disks) != 1 {
		t.Errorf("disks %+v", disks)
	}
	if log, _ := s.AuditLog(ctx, 5); len(log) != 0 {
		t.Errorf("audit %+v", log)
	}
}

// First-run setup makes the folder it picks the first disk, with the
// same rule for a marker from another server.
func TestSetupRecordingDisk(t *testing.T) {
	ctx := context.Background()
	s := openStore(t)
	data := t.TempDir()
	if _, err := StartRecordingDisks(ctx, s, RecordingsInUse{DataDir: data, ServerID: thisServer}, nil, quiet()); err != nil {
		t.Fatal(err)
	}
	chosen := filepath.Join(t.TempDir(), "video")
	if err := ChooseRecordingsDir(data, chosen); err != nil {
		t.Fatal(err)
	}
	in := RecordingsInUse{DataDir: data, Dir: chosen, ServerID: thisServer}
	if err := SetupRecordingDisk(ctx, s, in, nil, quiet()); err != nil {
		t.Fatal(err)
	}
	disks, _ := s.RecordingDisks(ctx)
	if len(disks) != 1 || disks[0].ID != 1 || disks[0].Path != chosen || disks[0].Origin != store.DiskSetup {
		t.Fatalf("disks %+v", disks)
	}
	if m, _ := ReadMarker(chosen); m != (Marker{Server: thisServer, Disk: disks[0].UID}) {
		t.Errorf("marker %+v", m)
	}
	// The restart that follows finds it.
	if id, err := StartRecordingDisks(ctx, s, in, nil, quiet()); err != nil || id != 1 {
		t.Errorf("after setup: %d %v", id, err)
	}

	// A folder an earlier install recorded into.
	earlier := t.TempDir()
	if err := WriteMarker(earlier, Marker{Server: otherServer, Disk: oldDisk}); err != nil {
		t.Fatal(err)
	}
	in.Dir = earlier
	if err := SetupRecordingDisk(ctx, s, in, nil, quiet()); err != nil {
		t.Fatal(err)
	}
	if d, _ := s.RecordingDisk(ctx, 1); d.UID != oldDisk || d.Path != earlier {
		t.Errorf("disk %+v", d)
	}
	if l, _ := s.AdoptedServers(ctx); !slices.Equal(l, []string{otherServer}) {
		t.Errorf("adopted %v", l)
	}
	if _, err := s.AddUser(ctx, "amy", "correct horse battery", store.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	if err := SetupRecordingDisk(ctx, s, in, nil, quiet()); !errors.Is(err, store.ErrSetupDone) {
		t.Errorf("after setup: %v", err)
	}
}
