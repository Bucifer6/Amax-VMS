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
	segmentFile = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}_\d{2}-\d{2}-\d{2}-\d+([+-]\d{4})?\.mp4$`)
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
		return !overlaps(r.Events[cam], start, end)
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
	for {
		r, err := policy(ctx)
		if err == nil {
			n, err := ApplyRetention(m.RecordingsDir(), r, time.Now())
			if n > 0 {
				m.log.Info("deleted recordings past their retention", "files", n)
			}
			if err != nil {
				m.log.Warn("cannot delete some old recordings", "err", err)
			}
		} else if ctx.Err() == nil {
			m.log.Warn("cannot read the retention rules", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
