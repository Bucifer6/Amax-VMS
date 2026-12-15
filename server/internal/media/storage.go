package media

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// PathUsage is how much recording one stream path keeps on disk.
type PathUsage struct {
	Path  string `json:"path"`
	Bytes int64  `json:"bytes"`
	Files int    `json:"files"`
	// Oldest and Newest are the start times of the first and last segments.
	Oldest time.Time `json:"oldest"`
	Newest time.Time `json:"newest"`
}

// Disk is the size and free space of the disk that holds the recordings.
type Disk struct {
	Total uint64 `json:"total"`
	Free  uint64 `json:"free"`
}

type segment struct {
	path, file string
	start, end time.Time
	size       int64
}

// segmentStart reads a segment's start time from its name, which MediaMTX
// writes in the server's local time followed by its UTC offset, or Z when
// that is zero (names from before v0.16 have no offset and are read as
// local time).
func segmentStart(name string) (time.Time, bool) {
	m := segmentFile.FindStringSubmatch(name)
	if m == nil {
		return time.Time{}, false
	}
	if m[1] == "Z" {
		t, err := time.ParseInLocation("2006-01-02_15-04-05", name[:19], time.UTC)
		return t, err == nil
	}
	if z := m[1]; z != "" {
		t, err := time.Parse("2006-01-02_15-04-05-0700", name[:19]+z)
		return t, err == nil
	}
	t, err := time.ParseInLocation("2006-01-02_15-04-05", name[:19], time.Local)
	return t, err == nil
}

// segments lists every recording segment under dir, in path folders named
// the way the server names them.
func segments(dir string) ([]segment, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []segment
	for _, e := range entries {
		if !e.IsDir() || !pathDir.MatchString(e.Name()) {
			continue
		}
		files, err := os.ReadDir(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		for _, f := range files {
			start, ok := segmentStart(f.Name())
			if !ok || !f.Type().IsRegular() {
				continue
			}
			info, err := f.Info()
			if err != nil {
				continue
			}
			out = append(out, segment{path: e.Name(), file: f.Name(), start: start, end: info.ModTime(), size: info.Size()})
		}
	}
	return out, nil
}

// Usage adds up the recordings under dir by stream path.
func Usage(dir string) (map[string]PathUsage, error) {
	segs, err := segments(dir)
	if err != nil {
		return nil, err
	}
	out := map[string]PathUsage{}
	for _, s := range segs {
		u := out[s.path]
		u.Path = s.path
		u.Bytes += s.size
		u.Files++
		if u.Oldest.IsZero() || s.start.Before(u.Oldest) {
			u.Oldest = s.start
		}
		if s.start.After(u.Newest) {
			u.Newest = s.start
		}
		out[s.path] = u
	}
	return out, nil
}

// MinFree is how much free space the storage guard keeps when none is
// set: 5% of the disk, at least 1 GiB and at most 50 GiB.
func MinFree(d Disk) uint64 {
	return min(max(d.Total/20, 1<<30), 50<<30)
}

// FreeMargin is how much more than its minimum free space the storage
// guard frees once it has to delete: 1% of the disk, at most 10 GiB. A
// guard that stopped exactly at the minimum would list, read and sort
// every recording again a minute later to delete one more minute's
// worth.
func FreeMargin(d Disk) uint64 {
	return min(d.Total/100, 10<<30)
}

// Freed is what FreeUp deleted.
type Freed struct {
	Files int
	Bytes int64
	// Early is, by camera, the end of the newest recording deleted
	// before its camera's retention was up.
	Early map[int64]time.Time
}

// FreeUp deletes recording segments under dir until space reports at
// least want bytes free. The newest segment of each path is never
// deleted, since MediaMTX may still be writing it, and neither is
// recording that keep protects with a bookmark.
//
// Segments go in order of how far through their camera's retention they
// are (their age divided by the camera's retention), not oldest first:
// the retention sweep has already trimmed cameras kept for a short time,
// so oldest first would always take the video of cameras kept longest,
// such as 90 days of a cash office, while 14-day cameras kept all of
// theirs. Cameras kept until the disk needs the space count as kept for
// the longest retention set; with none set, the oldest go first.
func FreeUp(dir string, want uint64, space func() (Disk, error), keep Retention, now time.Time) (Freed, error) {
	out := Freed{Early: map[int64]time.Time{}}
	d, err := space()
	if err != nil || d.Free >= want {
		return out, err
	}
	segs, err := segments(dir)
	if err != nil {
		return out, err
	}
	newest := map[string]time.Time{}
	for _, s := range segs {
		if s.start.After(newest[s.path]) {
			newest[s.path] = s.start
		}
	}
	longest := keep.DefaultDays
	for _, days := range keep.CameraDays {
		longest = max(longest, days)
	}
	longest = max(longest, 1)
	days := func(cam int64) int {
		if d := keep.days(cam); d > 0 {
			return d
		}
		return longest
	}
	// How far through its retention each segment is.
	used := make([]float64, len(segs))
	for i, s := range segs {
		used[i] = float64(now.Sub(s.end)) / float64(days(pathCamera(s.path)))
	}
	order := make([]int, len(segs))
	for i := range order {
		order[i] = i
	}
	sort.Slice(order, func(a, b int) bool {
		i, j := order[a], order[b]
		if used[i] != used[j] {
			return used[i] > used[j]
		}
		if !segs[i].start.Equal(segs[j].start) {
			return segs[i].start.Before(segs[j].start)
		}
		return strings.Compare(segs[i].path, segs[j].path) < 0
	})
	for _, i := range order {
		s := segs[i]
		cam := pathCamera(s.path)
		if s.start.Equal(newest[s.path]) || keep.protected(cam, s.start, s.end) {
			continue
		}
		if err := os.Remove(filepath.Join(dir, s.path, s.file)); err != nil {
			continue
		}
		out.Files++
		out.Bytes += s.size
		if d := keep.days(cam); d > 0 && s.end.After(now.Add(-time.Duration(d)*24*time.Hour)) && s.end.After(out.Early[cam]) {
			out.Early[cam] = s.end
		}
		if d, err = space(); err != nil || d.Free >= want {
			return out, err
		}
	}
	return out, nil
}

// RunStorageGuard keeps free space on the recordings disk, checking every
// interval until ctx ends. minFree of 0 uses MinFree. policy gives the
// bookmarked recordings to keep and each camera's retention. report is
// called after old recordings were deleted. Each pass also checks that
// the recordings disk is connected (see CheckRecordingsDisk), and deletes
// recordings that a full disk left unreadable (see RemoveUnreadable).
func (m *Manager) RunStorageGuard(ctx context.Context, interval time.Duration, minFree uint64, policy func(context.Context) (Retention, error), report func(files int, bytes int64, d Disk)) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		m.guard(ctx, minFree, policy, report)
		m.removeUnreadable(ctx, time.Now(), policy)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// guard is one pass of RunStorageGuard.
func (m *Manager) guard(ctx context.Context, minFree uint64, policy func(context.Context) (Retention, error), report func(files int, bytes int64, d Disk)) {
	if !m.CheckRecordingsDisk() {
		// What is mounted there now is the system disk: leave it alone.
		return
	}
	dir := m.RecordingsDir()
	diskSpace := DiskSpace
	if m.diskSpace != nil {
		diskSpace = m.diskSpace
	}
	space := func() (Disk, error) { return diskSpace(dir) }
	d, err := space()
	if err != nil {
		m.log.Warn("cannot read free disk space", "err", err)
		return
	}
	want := minFree
	if want == 0 {
		want = MinFree(d)
	}
	if d.Free >= want {
		return
	}
	keep, err := policy(ctx)
	if err != nil {
		m.log.Warn("cannot free disk space", "err", err)
		return
	}
	freed, err := FreeUp(dir, want+FreeMargin(d), space, keep, time.Now())
	if len(freed.Early) > 0 {
		m.mu.Lock()
		if m.early == nil {
			m.early = map[int64]time.Time{}
		}
		for cam, end := range freed.Early {
			if end.After(m.early[cam]) {
				m.early[cam] = end
			}
		}
		m.mu.Unlock()
	}
	if freed.Files > 0 {
		d, _ = space()
		m.log.Warn("disk nearly full: deleted the oldest recordings", "files", freed.Files, "bytes", freed.Bytes, "free", d.Free)
		if report != nil {
			report(freed.Files, freed.Bytes, d)
		}
	}
	if err != nil {
		m.log.Warn("cannot free disk space", "err", err)
	}
}

// DeletedEarly lists, by camera, the end of the newest recording the
// storage guard deleted before the camera's retention was up, since the
// server started: the camera keeps less than its retention.
func (m *Manager) DeletedEarly() map[int64]time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[int64]time.Time, len(m.early))
	for cam, end := range m.early {
		out[cam] = end
	}
	return out
}

// RecordingsDir is the folder MediaMTX records into.
func (m *Manager) RecordingsDir() string { return m.set.RecordingsDir }
