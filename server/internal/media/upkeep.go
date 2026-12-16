package media

import (
	"context"
	"log/slog"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// upkeep is what the storage guard, the retention sweep and the check for
// unreadable recordings keep between their passes: whether the wall clock
// jumped, which cameras lost recording before their retention was up, and
// the recordings that could not be read. The recording disks (Disks) keep
// one for every disk; a Manager keeps its own for its one recordings
// folder, as before recording disks.
type upkeep struct {
	mu    sync.Mutex
	clock clockWatch
	early map[int64]Early
	// unchecked are the recordings the unreadable check could not read on
	// its last pass of their folder, by path (see removeUnreadable).
	unchecked map[string]unchecked
}

// Early is the recording of one camera that the storage guard deleted
// before the camera's retention was up, since the server started.
type Early struct {
	// From is the start of the oldest recording deleted early, and To
	// the end of the newest.
	From, To time.Time
	// At is when the guard last deleted any.
	At time.Time
}

// noteEarly notes the recording f deleted early, at now.
func (u *upkeep) noteEarly(f Freed, now time.Time) {
	if len(f.Early) == 0 {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.early == nil {
		u.early = map[int64]Early{}
	}
	for cam, end := range f.Early {
		e := u.early[cam]
		if end.After(e.To) {
			e.To = end
		}
		if from, ok := f.EarlyFrom[cam]; ok && (e.From.IsZero() || from.Before(e.From)) {
			e.From = from
		}
		e.At = now
		u.early[cam] = e
	}
}

func (u *upkeep) deletedEarly() map[int64]Early {
	u.mu.Lock()
	defer u.mu.Unlock()
	out := make(map[int64]Early, len(u.early))
	for cam, e := range u.early {
		out[cam] = e
	}
	return out
}

// observeClock takes one reading of the wall clock (wall) and of a clock
// that never jumps (mono, since the sweeps began), logs when deleting by
// age pauses or resumes for it, and reports whether it is paused.
func (u *upkeep) observeClock(wall time.Time, mono time.Duration, log *slog.Logger) bool {
	u.mu.Lock()
	jumped := u.clock.observe(wall, mono)
	paused, shift := u.clock.paused()
	u.mu.Unlock()
	if jumped {
		if paused {
			log.Error("the clock jumped forward; old recordings are not deleted until it is set right or the server restarts", "by", shift)
		} else {
			log.Warn("the clock is back; deleting old recordings again")
		}
	}
	return paused
}

func (u *upkeep) retentionPaused() ClockJump {
	u.mu.Lock()
	defer u.mu.Unlock()
	p, by := u.clock.paused()
	if !p {
		return ClockJump{}
	}
	return ClockJump{Paused: true, By: by, Since: u.clock.since}
}

func (u *upkeep) acceptClock(log *slog.Logger) (time.Duration, bool) {
	u.mu.Lock()
	paused, by := u.clock.accept()
	u.mu.Unlock()
	if !paused {
		return 0, false
	}
	log.Warn("the new time is taken as right; deleting old recordings again", "jumped", by)
	return by, true
}

// uncheckedRecordings sums up what the unreadable check could not read.
func (u *upkeep) uncheckedRecordings() UncheckedRecordings {
	u.mu.Lock()
	defer u.mu.Unlock()
	out := UncheckedRecordings{Count: len(u.unchecked)}
	for p, e := range u.unchecked {
		if out.Since.IsZero() || e.since.Before(out.Since) || (e.since.Equal(out.Since) && p < out.First) {
			out.First, out.Err, out.Since = p, e.err, e.since
		}
	}
	return out
}

// note keeps file as a recording that could not be read, since now
// unless it was kept already.
func (u *upkeep) note(file string, err error, now time.Time) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.unchecked == nil {
		u.unchecked = map[string]unchecked{}
	}
	e, ok := u.unchecked[file]
	if !ok {
		e.since = now
	}
	e.err = err
	u.unchecked[file] = e
}

// forgetOutside drops the recordings that could not be read that are in
// none of the folders dirs: the disk they were on moved to another
// folder or left the list, so no unreadable check tries them again.
func (u *upkeep) forgetOutside(dirs []string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	for p := range u.unchecked {
		if !slices.ContainsFunc(dirs, func(dir string) bool { return inFolder(dir, p) }) {
			delete(u.unchecked, p)
		}
	}
}

// inFolder reports whether p, a path the unreadable check could not read,
// belongs to the recordings folder dir: dir itself, a stream's folder in
// it, or a segment in one of those.
func inFolder(dir, p string) bool {
	return filepath.Clean(dir) == filepath.Clean(p) || isStreamFolder(dir, p) || isStreamFolder(dir, filepath.Dir(p))
}

// checkUnreadable is one pass of the unreadable check (RemoveUnreadable)
// over the recordings folder dir: it checks the segments that changed
// after since and have gone idle by now, and again those of dir it could
// not read before. The first pass, with since zero, checks every
// segment. policy gives the bookmarks, and so the incidents, that keep
// recordings: it is read only when a segment turns out unplayable, and
// when it can't be read every such segment is kept as if held. It
// returns how far it checked, the since of the next pass.
func (u *upkeep) checkUnreadable(ctx context.Context, dir string, since, now time.Time, policy func(context.Context) (Retention, error), log *slog.Logger) time.Time {
	idle := now.Add(-segmentIdle)
	var keep *Retention
	held := func(cam int64, start, end time.Time) bool {
		if keep == nil {
			r, err := policy(ctx)
			if err != nil {
				log.Warn("cannot read the bookmarks that keep recordings; unplayable recordings are moved aside, not deleted", "err", err)
				return true
			}
			keep = &r
		}
		return keep.protected(cam, start, end)
	}
	u.mu.Lock()
	retry := make([]string, 0, len(u.unchecked))
	for p := range u.unchecked {
		if inFolder(dir, p) {
			retry = append(retry, p)
		}
	}
	u.mu.Unlock()
	slices.Sort(retry)
	res, err := RemoveUnreadable(dir, UnreadableCheck{Since: since, Idle: idle, Retry: retry, Held: held})
	if len(res.Removed) > 0 {
		log.Warn("deleted recordings that MediaMTX could not play (cut off, or with no video in them), so they do not hide the recordings around them",
			"files", len(res.Removed), "first", res.Removed[0])
	}
	if len(res.SetAside) > 0 {
		log.Warn("moved recordings that MediaMTX could not play out of its folders: a bookmark or an incident keeps them, so they are not deleted",
			"files", len(res.SetAside), "first", res.SetAside[0], "folder", filepath.Join(dir, UnplayableFolder))
	}
	if err != nil {
		log.Warn("cannot move unplayable recordings aside; they are kept where they are", "err", err)
	}
	u.mu.Lock()
	var fresh []string
	// What this pass tried again and could now read is dropped. What the
	// recorded-video server noted while it ran (see NoteSkipped) was not
	// in retry, so the pass may not have looked at it: it is kept, with
	// when it was found, for the next pass. The server tells of a file
	// only once every 10 minutes. Other folders' entries are theirs.
	for _, p := range retry {
		if _, still := res.Unchecked[p]; !still {
			delete(u.unchecked, p)
		}
	}
	if len(res.Unchecked) > 0 && u.unchecked == nil {
		u.unchecked = map[string]unchecked{}
	}
	for p, err := range res.Unchecked {
		e, ok := u.unchecked[p]
		if !ok {
			e.since = now
			fresh = append(fresh, p)
		}
		e.err = err
		u.unchecked[p] = e
	}
	u.mu.Unlock()
	if len(fresh) > 0 {
		slices.Sort(fresh)
		log.Warn("cannot read recordings to check them; they are kept, and checked again on the next pass",
			"files", len(fresh), "first", fresh[0], "err", res.Unchecked[fresh[0]])
	}
	// On: what could not be read is in unchecked and tried again, and
	// every pass would otherwise read every recording again.
	return idle
}
