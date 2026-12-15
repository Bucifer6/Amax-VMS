package media

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// The server, not MediaMTX, deletes old recordings, so that one place
// applies every rule: each camera's own retention, the server's default
// for removed cameras, cameras that keep only the recording around their
// events after a while, and bookmarks, which keep the recording they mark
// until they are removed.

var (
	pathDir = regexp.MustCompile(`^cam\d+_(hi|lo)$`)
	// Segments written before v0.16 have no time zone in their name.
	// MediaMTX writes Z for UTC, not +0000.
	segmentFile = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}_\d{2}-\d{2}-\d{2}-\d+([+-]\d{4}|Z)?\.mp4$`)
)

// Retention says how long recordings are kept.
type Retention struct {
	// DefaultDays applies to cameras without their own and to removed
	// cameras; 0 or less keeps recordings until the disk needs the space.
	DefaultDays int
	// CameraDays holds cameras' own retention, by camera ID.
	CameraDays map[int64]int
	// Protected holds the stretches bookmarks cover, by camera ID.
	Protected map[int64][][2]time.Time
	// KeepAllDays holds, by camera ID, how many days all video is kept for
	// cameras that then keep only the recording around their Events.
	KeepAllDays map[int64]int
	// Events holds the stretches alarms cover, by camera ID.
	Events map[int64][][2]time.Time
	// OnEvents holds, by camera ID, cameras that record on motion: they
	// keep only the video around their Spans.
	OnEvents map[int64]EventKeep
	// Spans holds, by camera ID, the alarms recent enough to matter to
	// cameras that record on motion.
	Spans map[int64][]store.EventSpan
	// SpansFrom is how far back Spans are complete: older segments are
	// not judged by their events.
	SpansFrom time.Time
	// Forced holds, by camera ID, the stretches cameras were made to
	// record on demand (by an operator or a rule): they are kept like
	// events, so recording that was asked for is not swept away.
	Forced map[int64][][2]time.Time
}

// EventKeep is how a camera that records on motion keeps video.
type EventKeep struct {
	// Pre and Post are the video kept before and after each event.
	Pre, Post time.Duration
	// SkipMotion keeps only video around detections and alarms, not
	// plain motion.
	SkipMotion bool
	// Since is when the camera began recording on motion: older video is
	// left to the other rules.
	Since time.Time
}

// settle is how long after a segment ends, beyond the post-event buffer,
// the sweep waits before judging it, so that an event's end has been
// recorded.
const settle = 2 * time.Minute

// eventless reports whether a segment of a camera that records on motion
// holds no event (with its buffers), and so is not wanted.
func (r Retention) eventless(cam int64, start, end, now time.Time) bool {
	k, ok := r.OnEvents[cam]
	if !ok || start.Before(k.Since) || start.Before(r.SpansFrom) || end.After(now.Add(-k.Post-settle)) {
		return false
	}
	if overlaps(r.Forced[cam], start, end) {
		return false
	}
	for _, sp := range r.Spans[cam] {
		if k.SkipMotion && sp.Kind == "motion" {
			continue
		}
		if start.Before(sp.End.Add(k.Post)) && end.After(sp.Start.Add(-k.Pre)) {
			return false
		}
	}
	return true
}

func (r Retention) days(cam int64) int {
	if d := r.CameraDays[cam]; d > 0 {
		return d
	}
	return r.DefaultDays
}

// protected reports whether a camera's recording from start to end
// overlaps a bookmark.
func (r Retention) protected(cam int64, start, end time.Time) bool {
	return overlaps(r.Protected[cam], start, end)
}

func overlaps(ranges [][2]time.Time, start, end time.Time) bool {
	for _, p := range ranges {
		if start.Before(p[1]) && end.After(p[0]) {
			return true
		}
	}
	return false
}

// expired reports whether a segment of a camera's recording is past what
// the rules keep.
func (r Retention) expired(cam int64, start, end, now time.Time) bool {
	if r.protected(cam, start, end) {
		return false
	}
	if days := r.days(cam); days > 0 && end.Before(now.Add(-time.Duration(days)*24*time.Hour)) {
		return true
	}
	if keep := r.KeepAllDays[cam]; keep > 0 && end.Before(now.Add(-time.Duration(keep)*24*time.Hour)) {
		return !overlaps(r.Events[cam], start, end) && !overlaps(r.Forced[cam], start, end)
	}
	return r.eventless(cam, start, end, now)
}

// pathCamera returns the camera ID in a path name such as cam12_hi.
func pathCamera(path string) int64 {
	id, _, _ := strings.Cut(strings.TrimPrefix(path, "cam"), "_")
	n, _ := strconv.ParseInt(id, 10, 64)
	return n
}

// ApplyRetention deletes recording segments under dir that ended longer
// ago than their camera's retention, and, for cameras that keep only
// their events after KeepAllDays, older segments with no event in them.
// A bookmark keeps what it covers. Folders left empty are removed. Only folders and files named the way the
// server names them are touched. The segment being recorded is never old
// enough to go, since MediaMTX writes to it every second. It returns how many files it deleted.
func ApplyRetention(dir string, r Retention, now time.Time) (int, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	deleted := 0
	var firstErr error
	for _, e := range entries {
		if !e.IsDir() || !pathDir.MatchString(e.Name()) {
			continue
		}
		cam := pathCamera(e.Name())
		if _, onEvents := r.OnEvents[cam]; !onEvents && r.days(cam) <= 0 && r.KeepAllDays[cam] <= 0 {
			continue
		}
		sub := filepath.Join(dir, e.Name())
		files, err := os.ReadDir(sub)
		if err != nil {
			firstErr = errors.Join(firstErr, err)
			continue
		}
		left := 0
		for _, f := range files {
			start, ok := segmentStart(f.Name())
			info, err := f.Info()
			if !ok || err != nil || !f.Type().IsRegular() {
				left++
				continue
			}
			// A segment's last change is when it ended.
			end := info.ModTime()
			if !r.expired(cam, start, end, now) {
				left++
				continue
			}
			if err := os.Remove(filepath.Join(sub, f.Name())); err != nil {
				firstErr = errors.Join(firstErr, err)
				left++
				continue
			}
			deleted++
		}
		if left == 0 {
			_ = os.Remove(sub) // only succeeds when empty
		}
	}
	return deleted, firstErr
}

// RunRetention applies retention every interval until ctx ends. policy
// returns the current rules.
func (m *Manager) RunRetention(ctx context.Context, interval time.Duration, policy func(context.Context) (Retention, error)) {
	t := time.NewTicker(interval)
	defer t.Stop()
	since := sinceStart()
	for {
		// Round(0) drops the monotonic reading: the wall clock is what
		// retention goes by, and what may jump.
		m.sweep(ctx, policy, time.Now().Round(0), since())
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// SweepForTests applies retention once, as RunRetention does, at wall
// clock time now and mono after sweeping began, for other packages'
// tests.
func (m *Manager) SweepForTests(ctx context.Context, policy func(context.Context) (Retention, error), now time.Time, mono time.Duration) {
	m.sweep(ctx, policy, now, mono)
}

// sinceStart returns a function that tells the time since it was made,
// on a clock that never jumps and, where the system has one, goes on
// while the computer sleeps, as the wall clock does: so waking from sleep
// is not taken for the clock jumping.
func sinceStart() func() time.Duration {
	start := time.Now()
	boot, ok := sinceBoot()
	return func() time.Duration {
		if ok {
			if now, ok := sinceBoot(); ok && now >= boot {
				return now - boot
			}
		}
		return time.Since(start)
	}
}

// sweep applies retention once, at wall clock time now; mono is the time
// since sweeping began, on a clock that never jumps.
func (m *Manager) sweep(ctx context.Context, policy func(context.Context) (Retention, error), now time.Time, mono time.Duration) {
	m.mu.Lock()
	jumped := m.clock.observe(now, mono)
	paused, shift := m.clock.paused()
	m.mu.Unlock()
	if jumped {
		if paused {
			m.log.Error("the clock jumped forward; old recordings are not deleted until it is set right or the server restarts", "by", shift)
		} else {
			m.log.Warn("the clock is back; deleting old recordings again")
		}
	}
	if paused || !m.RecordingsOffline().IsZero() {
		return
	}
	r, err := policy(ctx)
	if err != nil {
		if ctx.Err() == nil {
			m.log.Warn("cannot read the retention rules", "err", err)
		}
		return
	}
	n, err := ApplyRetention(m.RecordingsDir(), r, now)
	if n > 0 {
		m.log.Info("deleted recordings past their retention", "files", n)
	}
	if err != nil {
		m.log.Warn("cannot delete some old recordings", "err", err)
	}
}

// ClockJumpLimit is how far the wall clock may move forward between
// sweeps, beyond the time that really passed, before deleting old
// recordings is paused.
const ClockJumpLimit = 24 * time.Hour

// clockSlack is drift between sweeps that is not counted as a jump (time
// servers correct clocks by fractions of a second at a time).
const clockSlack = time.Minute

// clockGrace is how long after the server starts a jump is taken as the
// clock being set, as a time server does once the network is up on a
// computer without a clock battery (a Raspberry Pi starts at the time it
// was shut down). The server takes the clock as it is when it starts, so
// this is no less safe.
const clockGrace = 15 * time.Minute

// clockWatch notices the wall clock jumping. Retention goes by the wall
// clock, so a failed clock battery or a bad time server that sets the
// date a year ahead would make every recording look a year old and
// delete it all in one sweep. The wall clock's moves are compared with
// a clock that never jumps; while it is more than ClockJumpLimit ahead
// of where it should be, deleting is paused. It resumes when the clock
// is set back, when an admin says the new time is right (AcceptClock),
// or at a restart.
// Jumps in the first minutes after starting (clockGrace) are the clock
// being set, and not counted.
type clockWatch struct {
	wall time.Time
	mono time.Duration
	// shift is how far the wall clock has jumped, in all, since the
	// server started; since is when it first went past the limit.
	shift time.Duration
	since time.Time
}

// observe takes one reading and reports whether the clock jumped by
// enough to pause or resume deleting.
func (c *clockWatch) observe(wall time.Time, mono time.Duration) bool {
	first := c.wall.IsZero()
	prevWall, prevMono := c.wall, c.mono
	c.wall, c.mono = wall, mono
	if first {
		return false
	}
	jump := wall.Sub(prevWall) - (mono - prevMono)
	if jump > -clockSlack && jump < clockSlack || prevMono < clockGrace {
		return false
	}
	was, _ := c.paused()
	c.shift += jump
	now, _ := c.paused()
	switch {
	case now && !was:
		c.since = wall
	case !now:
		c.since = time.Time{}
	}
	return now != was
}

// paused reports whether deleting is paused, and by how far the clock
// jumped.
func (c *clockWatch) paused() (bool, time.Duration) {
	return c.shift > ClockJumpLimit, c.shift
}

// accept takes the wall clock as last read to be right: the jumps so far
// are forgotten. It reports whether deleting was paused, and by how far
// the clock had jumped.
func (c *clockWatch) accept() (bool, time.Duration) {
	p, by := c.paused()
	if p {
		c.shift, c.since = 0, time.Time{}
	}
	return p, by
}

// ClockJump says whether deleting old recordings is paused because the
// wall clock jumped forward: how far, and when it was noticed.
type ClockJump struct {
	Paused bool          `json:"paused"`
	By     time.Duration `json:"-"`
	Since  time.Time     `json:"since,omitzero"`
}

// RetentionPaused says whether deleting old recordings is paused because
// the clock jumped forward.
func (m *Manager) RetentionPaused() ClockJump {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, by := m.clock.paused()
	if !p {
		return ClockJump{}
	}
	return ClockJump{Paused: true, By: by, Since: m.clock.since}
}

// AcceptClock is an admin saying the server's clock is right after it
// jumped forward, as when it had been wrong for a long time and was set
// right while the server ran. The jump is forgotten and the next sweep
// deletes old recordings past their retention at the new time. It
// returns how far the clock had jumped, and false when deleting was not
// paused (nothing is changed then). It is safe while retention runs.
func (m *Manager) AcceptClock() (time.Duration, bool) {
	m.mu.Lock()
	paused, by := m.clock.accept()
	m.mu.Unlock()
	if !paused {
		return 0, false
	}
	m.log.Warn("the new time is taken as right; deleting old recordings again", "jumped", by)
	return by, true
}
