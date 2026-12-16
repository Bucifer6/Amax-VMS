package media

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/recordings"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// Until the disk list (build step 4), the recorded-video server reads
// every stream from the one recordings folder, as its disk, and knows
// the cameras it was last given, as MediaMTX's playback server knew the
// paths of its configuration. It needs no Manager, so recordings play
// without MediaMTX (build step 3c).
func TestRecordingFolders(t *testing.T) {
	rec := filepath.Join(t.TempDir(), "video")
	folder := NewRecordingsFolder(rec, 3)
	folders := recordings.Folders(folder.Lookup)
	ctx := context.Background()
	if folder.Dir() != rec {
		t.Errorf("Dir: %q", folder.Dir())
	}
	if _, ok := folders(ctx, "cam1_hi", time.Time{}, time.Time{}); ok {
		t.Error("a camera known before SetCameras")
	}

	folder.SetCameras(cams())
	for _, path := range []string{"cam1_hi", "cam1_lo", "cam2_hi",
		"cam2_lo", // no low stream now: its older recordings still play
		"cam3_hi", // no streams at all
	} {
		l, ok := folders(ctx, path, time.Now().Add(-time.Hour), time.Now())
		if !ok || len(l.Roots) != 1 || l.Roots[0] != (recordings.Root{ID: 3, Dir: rec}) || len(l.Unavailable) != 0 {
			t.Errorf("%s: %+v %v", path, l, ok)
		}
	}
	for _, path := range []string{"cam9_hi", "cam1_web", "cam1_hi/x", "unplayable", "", "cam01_hi", "cam1_HI"} {
		if l, ok := folders(ctx, path, time.Time{}, time.Time{}); ok {
			t.Errorf("%q is not a recorded stream, yet: %+v", path, l)
		}
	}

	// A camera removed is not configured any more; one added is.
	folder.SetCameras([]store.Camera{{ID: 2}, {ID: 7}})
	for path, want := range map[string]bool{"cam1_hi": false, "cam2_hi": true, "cam7_lo": true} {
		if _, ok := folders(ctx, path, time.Time{}, time.Time{}); ok != want {
			t.Errorf("after SetCameras, %s: %v, want %v", path, ok, want)
		}
	}

	// Follow reads the camera list again and again, until ctx ends.
	fctx, stop := context.WithCancel(ctx)
	reads := make(chan struct{}, 10)
	done := make(chan struct{})
	go func() {
		folder.Follow(fctx, time.Millisecond, func(context.Context) ([]store.Camera, error) {
			select {
			case reads <- struct{}{}:
			default:
			}
			return []store.Camera{{ID: 9}}, nil
		})
		close(done)
	}()
	<-reads
	<-reads
	stop()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Follow went on after ctx ended")
	}
	for path, want := range map[string]bool{"cam2_hi": false, "cam9_hi": true} {
		if _, ok := folders(ctx, path, time.Time{}, time.Time{}); ok != want {
			t.Errorf("after Follow, %s: %v, want %v", path, ok, want)
		}
	}
}

// A recording the recorded-video server can't open or read shows in
// System health as one the storage guard can't read, and the guard tries
// it again. What it could read but not parse is left to the guard's own
// check, which waits until MediaMTX has finished writing the file.
func TestNoteSkipped(t *testing.T) {
	data, rec := t.TempDir(), filepath.Join(t.TempDir(), "video")
	if err := MarkRecordingsDir(rec); err != nil {
		t.Fatal(err)
	}
	m, err := NewManager(Settings{DataDir: data, RecordingsDir: rec}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	seg := filepath.Join(rec, "cam1_hi", "2026-12-10_09-00-00-000000Z.mp4")
	denied := &fs.PathError{Op: "open", Path: seg, Err: fs.ErrPermission}
	for _, sk := range []recordings.Skipped{
		{RootID: 1, File: seg, Reason: "header", Err: errors.New("no moof box")},
		{RootID: 1, File: seg, Reason: "version", Err: errors.New("mtxi version 1")},
		{RootID: 1, File: seg, Reason: "stalled", Err: errors.New("recording folder is not answering")},
		{RootID: 1, File: seg, Reason: "open", Err: fmt.Errorf("read: %w", &fs.PathError{Op: "open", Path: seg, Err: fs.ErrNotExist})},
		{RootID: 1, File: filepath.Join(t.TempDir(), "cam1_hi", "2026-12-10_09-00-00-000000Z.mp4"), Reason: "open", Err: denied},
	} {
		m.NoteSkipped(sk)
		if u := m.UncheckedRecordings(); u.Count != 0 {
			t.Errorf("%s (%v) noted as unreadable: %+v", sk.Reason, sk.Err, u)
		}
	}

	before := time.Now()
	m.NoteSkipped(recordings.Skipped{RootID: 1, File: seg, Reason: "open", Err: denied})
	u := m.UncheckedRecordings()
	if u.Count != 1 || u.First != seg || !errors.Is(u.Err, fs.ErrPermission) || u.Since.Before(before) {
		t.Fatalf("unchecked: %+v", u)
	}
	// Told again, it keeps the time it was first found.
	since := u.Since
	time.Sleep(10 * time.Millisecond)
	m.NoteSkipped(recordings.Skipped{RootID: 1, File: seg, Reason: "open", Err: denied})
	if u := m.UncheckedRecordings(); u.Count != 1 || !u.Since.Equal(since) {
		t.Errorf("noted again: %+v, first found %v", u, since)
	}

	// The storage guard checks it on its next pass: once it can be read,
	// and plays, it is off the list.
	if err := os.MkdirAll(filepath.Dir(seg), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(seg, fixture(t), 0o600); err != nil {
		t.Fatal(err)
	}
	m.removeUnreadable(context.Background(), time.Now(), noPolicy)
	if u := m.UncheckedRecordings(); u.Count != 0 {
		t.Errorf("still unchecked once readable: %+v", u)
	}
	if _, err := os.Stat(seg); err != nil {
		t.Errorf("a playable recording was removed: %v", err)
	}

	// A file noted while a pass of the guard runs, which may take long on
	// a large disk, is still listed after it: the server tells of a file
	// only once every 10 minutes, and the guard's later passes look only
	// at what changed.
	old := time.Now().Add(-24 * time.Hour)
	noted := filepath.Join(rec, "cam2_hi", old.UTC().Format("2006-01-02_15-04-05")+"-000000Z.mp4")
	if err := os.MkdirAll(filepath.Dir(noted), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(noted, fixture(t), 0o600); err != nil {
		t.Fatal(err)
	}
	os.Chtimes(noted, old, old) // before the last pass: only a retry reads it
	// A segment that went idle since the last pass: the pass reads it,
	// and waits there.
	next := time.Now().Add(10 * time.Minute)
	busy := filepath.Join(rec, "cam1_lo", time.Now().UTC().Format("2006-01-02_15-04-05")+"-000000Z.mp4")
	if err := os.MkdirAll(filepath.Dir(busy), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(busy, fixture(t), 0o600); err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	open := openSegment
	t.Cleanup(func() { openSegment = open })
	openSegment = func(p string) (segmentReader, error) {
		if p == busy {
			close(entered)
			<-release
		}
		return open(p)
	}
	passed := make(chan struct{})
	go func() {
		defer close(passed)
		m.removeUnreadable(context.Background(), next, noPolicy)
	}()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the guard's pass did not read the idle segment")
	}
	m.NoteSkipped(recordings.Skipped{RootID: 1, File: noted, Reason: "open", Err: denied})
	u = m.UncheckedRecordings()
	if u.Count != 1 || u.First != noted {
		t.Errorf("noted during the pass: %+v", u)
	}
	close(release)
	<-passed
	openSegment = open
	u = m.UncheckedRecordings()
	if u.Count != 1 || u.First != noted || !errors.Is(u.Err, fs.ErrPermission) {
		t.Fatalf("the file noted during the guard's pass was lost: %+v", u)
	}
	// The next pass tries it again; while it still can't be read it stays,
	// from when it was first found.
	since = u.Since
	failingOpen(t, map[string]error{noted: syscall.EACCES}, nil, 0)
	m.removeUnreadable(context.Background(), next.Add(time.Minute), noPolicy)
	if u := m.UncheckedRecordings(); u.Count != 1 || u.First != noted || !errors.Is(u.Err, syscall.EACCES) || !u.Since.Equal(since) {
		t.Errorf("tried again: %+v, first found %v", u, since)
	}
}

// A file is noted only when it is in a stream's folder right in the
// recordings folder, also when that is the root of a volume (E:\ on
// Windows), where the folder's name ends in a separator.
func TestIsStreamFolder(t *testing.T) {
	sep := string(filepath.Separator)
	root := filepath.VolumeName(t.TempDir()) + sep // "/" or "C:\"
	rec := filepath.Join(root, "video")
	type folderCase struct {
		dir, folder string
		want        bool
	}
	cases := []folderCase{
		{root, root + "cam1_hi", true},
		{root, root + "cam12_lo", true},
		{root, filepath.Join(root, "x", "cam1_hi"), false},
		{root, root + "unplayable", false},
		{root, root, false},
		{rec, filepath.Join(rec, "cam1_hi"), true},
		{rec + sep, filepath.Join(rec, "cam1_hi"), true},
		{rec, filepath.Join(rec, "cam1_hi", "cam1_hi"), false},
		{rec, filepath.Join(rec+"2", "cam1_hi"), false},
		{rec, filepath.Join(rec, UnplayableFolder), false},
		{rec, filepath.Join(rec, "cam1_web"), false},
		{rec, rec, false},
	}
	if runtime.GOOS == "windows" {
		cases = append(cases,
			folderCase{`\\nas\video\`, `\\nas\video\cam1_hi`, true},
			folderCase{`\\nas\video`, `\\nas\video\cam1_hi`, true},
			folderCase{`E:\`, `E:\cam1_hi`, true},
		)
	}
	for _, c := range cases {
		if got := isStreamFolder(c.dir, c.folder); got != c.want {
			t.Errorf("isStreamFolder(%q, %q) = %v, want %v", c.dir, c.folder, got, c.want)
		}
	}

	// The recorded-video server's file in a root recordings folder is
	// noted, as filepath.Join(root, path, name) writes it.
	m := &Manager{set: Settings{RecordingsDir: root}}
	file := filepath.Join(root, "cam1_hi", "2026-12-10_09-00-00-000000Z.mp4")
	m.NoteSkipped(recordings.Skipped{RootID: 1, File: file, Reason: "open", Err: fs.ErrPermission})
	if u := m.UncheckedRecordings(); u.Count != 1 || u.First != file {
		t.Errorf("in %s: %+v", root, u)
	}
}
