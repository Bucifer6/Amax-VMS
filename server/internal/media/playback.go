package media

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/recordings"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// RecordingsFolder is where the recorded-video server (package
// recordings) finds each stream's recordings while the server records
// into one folder: the recordings folder, as recording disk DiskID (0 when
// the folder is not one of the server's recording disks).
//
// It is built whether or not MediaMTX is installed (build step 3c of
// docs/product/recording-disks-design.md), so recordings play and export
// without it. It knows the hi and lo streams of the cameras it was last
// given (SetCameras), whether or not they record now, and answers that
// any other path is not configured, as MediaMTX's playback server did.
// Build step 4 replaces it with the disk list's own lookup.
//
// It is safe for concurrent use. Lookup reads only memory, so a disk that
// hangs can't hold up a lookup.
type RecordingsFolder struct {
	dir    string
	diskID int64
	ids    atomic.Pointer[map[int64]bool]
}

// NewRecordingsFolder serves every known camera's streams from dir, as
// recording disk diskID. It knows no camera until SetCameras.
func NewRecordingsFolder(dir string, diskID int64) *RecordingsFolder {
	return &RecordingsFolder{dir: dir, diskID: diskID}
}

// Dir is the recordings folder.
func (f *RecordingsFolder) Dir() string { return f.dir }

// SetCameras makes cams the cameras whose recordings can be played. The
// server calls it at start and whenever the camera list changes.
func (f *RecordingsFolder) SetCameras(cams []store.Camera) {
	ids := make(map[int64]bool, len(cams))
	for _, cam := range cams {
		ids[cam.ID] = true
	}
	f.ids.Store(&ids)
}

// Follow reads the camera list every interval until ctx ends, as the
// recording schedule does with MediaMTX, so a camera changed some other
// way than through the API is known within that time too.
func (f *RecordingsFolder) Follow(ctx context.Context, every time.Duration, cameras func(context.Context) ([]store.Camera, error)) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		if cams, err := cameras(ctx); err == nil {
			f.SetCameras(cams)
		}
	}
}

// Lookup is the recordings.Folders of the recorded-video server.
func (f *RecordingsFolder) Lookup(_ context.Context, path string, _, _ time.Time) (recordings.Lookup, bool) {
	if !recordings.IsStreamPath(path) {
		return recordings.Lookup{}, false
	}
	// Only the name MediaMTX records under: cam1_hi, not cam01_hi.
	id := pathCamera(path)
	if _, role, _ := strings.Cut(path, "_"); PathName(id, role) != path {
		return recordings.Lookup{}, false
	}
	if ids := f.ids.Load(); ids == nil || !(*ids)[id] {
		return recordings.Lookup{}, false
	}
	return recordings.Lookup{Roots: []recordings.Root{{ID: f.diskID, Dir: f.dir}}}, true
}

// NoteSkipped is told of a recording the recorded-video server left out
// (recordings.Config.OnSkipped). A file in the recordings folder that it
// could not open or read (reason "open") is kept with those the storage
// guard could not read (see UncheckedRecordings): System health lists it,
// and the guard checks it again on its next pass, as it does its own.
//
// The others are left alone. A file that could be read but not parsed
// ("header", "version") is the guard's own check to find, once MediaMTX
// has stopped writing it: the newest segment of a stream has no video in
// it for its first second. A folder that stopped answering ("stalled") is
// not a fault of the file. A file deleted since it was listed is gone.
//
// It waits for the Manager's lock: call it in a goroutine of its own
// from a request.
func (m *Manager) NoteSkipped(sk recordings.Skipped) {
	if sk.Reason != "open" || sk.File == "" || errors.Is(sk.Err, fs.ErrNotExist) {
		return
	}
	// Only a stream's segment in the recordings folder, which the guard
	// checks again: the same rule as its own retry.
	file := filepath.Clean(sk.File)
	if !isStreamFolder(m.RecordingsDir(), filepath.Dir(file)) {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.unchecked == nil {
		m.unchecked = map[string]unchecked{}
	}
	u, ok := m.unchecked[file]
	if !ok {
		u.since = time.Now()
	}
	u.err = sk.Err
	m.unchecked[file] = u
}
