package media

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// The recordings folder the server records into is a recording disk.
// Until the server records onto several disks, it is the one folder it
// has always used: the -recordings argument, else the folder picked at
// first-run setup (the recordings-folder file), else <data>/recordings.

// RecordingsInUse is the recordings folder the server records into, and
// where it was named.
type RecordingsInUse struct {
	// DataDir is the data folder.
	DataDir string
	// Dir is the -recordings argument, else the folder in the
	// recordings-folder file; "" for <data>/recordings.
	Dir string
	// Fixed is true when Dir is the -recordings argument.
	Fixed bool
	// ServerID is this server's install id (store.InstallID); "" when it
	// can't be read, and then no other server's recordings are taken over.
	ServerID string
}

// Folder is the recordings folder, absolute.
func (r RecordingsInUse) Folder() (string, error) {
	dir := r.Dir
	if dir == "" {
		dir = filepath.Join(r.DataDir, "recordings")
	}
	return filepath.Abs(dir)
}

// dataFolder reports whether dir is <data>/recordings, which the server
// may always make and mark: it is on the data folder's own disk, so it
// can't be the empty mount point of a disk that is not connected.
func (r RecordingsInUse) dataFolder(dir string) bool {
	own, err := filepath.Abs(filepath.Join(r.DataDir, "recordings"))
	return err == nil && store.SameDiskPath(own, dir)
}

// RecordedPaths lists the paths of the streams the cameras record, by
// their record_streams choice, whatever their schedule.
func RecordedPaths(cams []store.Camera) []string {
	out := []string{}
	for _, p := range Paths(cams) {
		if p.Recorded {
			out = append(out, p.Path)
		}
	}
	return out
}

// markerState is what a folder's marker file is like.
type markerState int

const (
	markerNone       markerState = iota // no marker file
	markerRead                          // read; claim.marker holds it
	markerBad                           // a server: or disk: line the server does not write
	markerUnreadable                    // there, but can't be read
)

// claim is what a folder's marker says about who records there.
type claim struct {
	state  markerState
	marker Marker
	// adopted is the id of another server that recorded there.
	adopted string
	// err is why a marker is markerUnreadable.
	err error
}

// markerWait bounds each read and each write of a marker file, as the
// disk probes are bounded: a network folder whose server is down can
// hang a file call for good, and must not stop the server starting. A
// folder that does not answer in time counts as one whose marker can't
// be read: the disk is still listed or kept, and is not marked now.
var markerWait = 5 * time.Second

// The marker file calls, which tests replace.
var (
	readMarker  = ReadMarker
	writeMarker = WriteMarker
)

// errNoAnswer means a folder did not answer within markerWait.
var errNoAnswer = errors.New("the folder did not answer")

// inTime runs f in a goroutine of its own and waits for it at most
// markerWait, or until ctx ends. When f has not returned by then, it
// gives errNoAnswer (or ctx's error) and leaves f to finish by itself.
func inTime[T any](ctx context.Context, f func() (T, error)) (T, error) {
	type result struct {
		v   T
		err error
	}
	done := make(chan result, 1)
	go func() {
		v, err := f()
		done <- result{v, err}
	}()
	t := time.NewTimer(markerWait)
	defer t.Stop()
	var zero T
	select {
	case r := <-done:
		return r.v, r.err
	case <-t.C:
		return zero, fmt.Errorf("%w within %s", errNoAnswer, markerWait)
	case <-ctx.Done():
		return zero, ctx.Err()
	}
}

// readClaim reads the marker in dir. It never writes.
func (r RecordingsInUse) readClaim(ctx context.Context, dir string, log *slog.Logger) claim {
	m, err := inTime(ctx, func() (Marker, error) { return readMarker(dir) })
	switch {
	case err == nil:
	case errors.Is(err, os.ErrNotExist):
		return claim{state: markerNone}
	case errors.Is(err, ErrBadMarker):
		log.Warn("the recordings folder's marker file has lines the server did not write", "dir", dir, "err", err)
		return claim{state: markerBad}
	case errors.Is(err, errNoAnswer):
		log.Warn("the recordings folder did not answer when its marker file was read; the server starts without it, and its marker file is brought up to date at a later start",
			"dir", dir, "err", err)
		return claim{state: markerUnreadable, err: err}
	default:
		log.Warn("cannot read the recordings folder's marker file", "dir", dir, "err", err)
		return claim{state: markerUnreadable, err: err}
	}
	c := claim{state: markerRead, marker: m}
	if m.Server != "" && r.ServerID != "" && m.Server != r.ServerID {
		c.adopted = m.Server
	}
	return c
}

// writeClaim writes this server's id and d's uid into the marker in dir,
// unless it says so already. A folder of its own with no marker is never
// marked here: it may be the empty mount point of a disk that is not
// connected. <data>/recordings is made and marked. It waits for the
// folder at most markerWait.
func (r RecordingsInUse) writeClaim(ctx context.Context, dir string, c claim, d store.RecordingDisk, log *slog.Logger) {
	data := r.dataFolder(dir)
	switch {
	case c.state == markerUnreadable:
		return
	case c.state == markerNone && !data:
		return
	}
	want := Marker{Server: r.ServerID, Disk: d.UID}
	if want.Server == "" {
		want.Server = c.marker.Server
	}
	if c.state == markerRead && c.marker == want {
		return
	}
	_, err := inTime(ctx, func() (struct{}, error) {
		if c.state == markerNone {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				return struct{}{}, fmt.Errorf("cannot make the folder: %w", err)
			}
		}
		return struct{}{}, writeMarker(dir, want)
	})
	if err != nil {
		log.Warn("cannot write the server's and the disk's ids into the recordings folder's marker file; it is tried again at the next start",
			"dir", dir, "err", err)
	}
}

// StartRecordingDisks runs as the server starts, before the media
// manager and the health monitor. It makes sure the recordings folder in
// use is a recording disk and returns that disk's id, which keys its
// health problems (store.DiskProblemKey):
//
//   - With no disk yet (the first start of this version, or of a new
//     server), the folder becomes the first disk (store.EnsureFirstDisk),
//     homing every recorded stream on it. A marker with a disk id makes
//     the disk take it over; one from another server takes that server's
//     recordings over (a reinstall over the same folder).
//   - A -recordings folder that is not a disk yet is added.
//   - The marker of the folder in use gets this server's and the disk's
//     ids where it lacks them. Only the marker is read: the folder is not
//     checked as a new disk is, and no folder of its own is made or
//     marked. Each read and write of it waits at most markerWait, so a
//     folder that hangs does not stop the server starting.
//   - Health problems raised under the bare keys (storage.full and the
//     others), by a version without recording disks or while the folder
//     was not a disk, are taken up under the disk's key
//     (store.RenameDiskProblems), so they are neither resolved nor raised
//     again.
//   - A -recordings folder whose marker names a listed disk that is not
//     connected at its own folder now is that disk, moved: the disk list
//     says so from now on, and the audit log too (recording_disk.relocate).
//
// It returns 0 when the folder is not a disk: one named by the
// recordings-folder file while the list has others (the list changed
// since), or a -recordings folder whose marker names another disk that
// is still connected at its own folder.
func StartRecordingDisks(ctx context.Context, db *store.Store, in RecordingsInUse, cams []store.Camera, log *slog.Logger) (int64, error) {
	id, err := startRecordingDisks(ctx, db, in, cams, log)
	if err != nil || id == 0 {
		return id, err
	}
	if err := db.RenameDiskProblems(ctx, id); err != nil {
		log.Warn("cannot move the recordings disk's health problems to its disk's name; one raised before the start may be resolved and raised again",
			"disk", id, "err", err)
	}
	return id, nil
}

func startRecordingDisks(ctx context.Context, db *store.Store, in RecordingsInUse, cams []store.Camera, log *slog.Logger) (int64, error) {
	dir, err := in.Folder()
	if err != nil {
		return 0, err
	}
	disks, err := db.RecordingDisks(ctx)
	if err != nil {
		return 0, err
	}
	if len(disks) == 0 {
		origin := store.DiskFirst
		if in.Fixed {
			origin = store.DiskFlag
		}
		c := in.readClaim(ctx, dir, log)
		d, made, err := db.EnsureFirstDisk(ctx, store.FirstDisk{Path: dir, UID: c.marker.Disk, Origin: origin, Adopted: c.adopted,
			Streams: RecordedPaths(cams)})
		if err != nil {
			return 0, err
		}
		if made {
			log.Info("the recordings folder is the first recording disk", "disk", d.Label, "dir", dir, "taken_over_from", c.adopted)
			in.writeClaim(ctx, dir, c, d, log)
			return d.ID, nil
		}
		// Another process made one meanwhile: go on as for a listed disk.
		if disks, err = db.RecordingDisks(ctx); err != nil {
			return 0, err
		}
	}
	for _, d := range disks {
		if store.SameDiskPath(d.Path, dir) {
			in.fillMarker(ctx, db, dir, d, log)
			return d.ID, nil
		}
	}
	if !in.Fixed {
		log.Warn("the recordings folder is not one of the server's recording disks", "dir", dir)
		return 0, nil
	}
	// -recordings names a folder that is not listed: it is a recording
	// disk too.
	c := in.readClaim(ctx, dir, log)
	for _, d := range disks {
		if c.marker.Disk == "" || d.UID != c.marker.Disk {
			continue
		}
		// That disk was connected somewhere else before. If it is not
		// there now, it moved here (a drive letter or mount point that
		// changed): it is this folder from now on.
		if at := in.readClaim(ctx, d.Path, log); at.state == markerRead && at.marker.Disk == d.UID {
			log.Warn("the -recordings folder's marker file names another recording disk, which is still connected at its own folder, so it is not added",
				"dir", dir, "disk", d.Label, "disk_dir", d.Path)
			return 0, nil
		}
		moved, err := db.RelocateRecordingDisk(ctx, d.ID, dir, "server", "")
		if err != nil {
			return 0, err
		}
		log.Warn("a recording disk is now connected at the -recordings folder; it is used there", "disk", d.Label, "dir", dir, "was_at", d.Path)
		in.fillMarker(ctx, db, dir, moved, log)
		return moved.ID, nil
	}
	// The disk, the server it came from and the audit entry are saved in
	// one step, before the marker's server line is rewritten: the old id
	// must not be lost from both.
	d := store.RecordingDisk{Path: dir, UID: c.marker.Disk, Origin: store.DiskFlag}
	if err := db.AddFlagDisk(ctx, &d, c.adopted); err != nil {
		return 0, err
	}
	log.Info("the -recordings folder is a recording disk", "disk", d.Label, "dir", dir, "taken_over_from", c.adopted)
	in.writeClaim(ctx, dir, c, d, log)
	return d.ID, nil
}

// fillMarker gives a listed disk's marker the ids it lacks: both lines
// for a legacy marker of the first disk or a -recordings or setup disk,
// and this server's id for a marker of this disk from another server
// (which joins the adopted servers). Another disk's marker is left as it
// is.
func (r RecordingsInUse) fillMarker(ctx context.Context, db *store.Store, dir string, d store.RecordingDisk, log *slog.Logger) {
	c := r.readClaim(ctx, dir, log)
	switch {
	case c.state == markerNone && r.dataFolder(dir):
	case c.state != markerRead:
		return
	case c.marker.Disk == d.UID:
		if c.adopted != "" {
			if err := db.AddAdoptedServer(ctx, c.adopted); err != nil {
				log.Warn("cannot note the server whose recordings were taken over", "server", c.adopted, "err", err)
				return
			}
		}
	case c.marker.Disk == "" && (d.Origin == store.DiskFirst || d.Origin == store.DiskFlag || d.Origin == store.DiskSetup):
	default:
		log.Warn("the recordings folder's marker file names another recording disk", "dir", dir, "disk", d.Label)
		return
	}
	r.writeClaim(ctx, dir, c, d, log)
}

// SetupRecordingDisk makes the recordings folder picked at first-run
// setup the first recording disk (store.SetFirstDisk), with the same
// rule for a marker another server or disk wrote as at start, and writes
// the ids into its marker. The folder is made and marked already
// (ChooseRecordingsDir). store.ErrSetupDone once an account exists.
func SetupRecordingDisk(ctx context.Context, db *store.Store, in RecordingsInUse, cams []store.Camera, log *slog.Logger) error {
	dir, err := in.Folder()
	if err != nil {
		return err
	}
	c := in.readClaim(ctx, dir, log)
	if c.state == markerUnreadable {
		return fmt.Errorf("cannot read the %s file in %s: %w", RecordingsMarker, dir, c.err)
	}
	d, err := db.SetFirstDisk(ctx, store.FirstDisk{Path: dir, UID: c.marker.Disk, Origin: store.DiskSetup, Adopted: c.adopted,
		Streams: RecordedPaths(cams)})
	if err != nil {
		return err
	}
	log.Info("the recordings folder picked at setup is the first recording disk", "disk", d.Label, "dir", dir, "taken_over_from", c.adopted)
	in.writeClaim(ctx, dir, c, d, log)
	return nil
}
