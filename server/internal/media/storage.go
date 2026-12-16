package media

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/recordings"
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
	// root is the index of the folder it is in, among FreeUp's roots.
	root       int
	path, file string
	start, end time.Time
	size       int64
}

// segments lists every recording segment under dir, in stream folders
// named the way the server names them (recordings.IsStreamPath), with the
// file names MediaMTX writes (recordings.SegmentStart).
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
		if !e.IsDir() || !recordings.IsStreamPath(e.Name()) {
			continue
		}
		files, err := os.ReadDir(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		for _, f := range files {
			start, ok := recordings.SegmentStart(f.Name())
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
	// before its camera's retention was up, and EarlyFrom the start of
	// the oldest.
	Early, EarlyFrom map[int64]time.Time
}

// FreeRoot is one folder FreeUp deletes recordings from.
type FreeRoot struct {
	Dir string
	// Home reports whether a stream records into Dir now: MediaMTX may
	// be writing its newest segment there, which is kept. In a folder a
	// stream does not record into, only its segments changed in the last
	// 2 minutes (segmentIdle) are kept. Nil: no stream records into Dir.
	Home func(path string) bool
}

// EveryStream is FreeRoot.Home for the folder every stream records into.
func EveryStream(string) bool { return true }

// FreeUp deletes recording segments under the roots until space reports
// at least want bytes free. The roots share that space (the folders of
// one disk), so their segments go in one order. The newest segment of
// each stream in the folder it records into is never deleted, since
// MediaMTX may still be writing it, nor a segment changed in the last 2
// minutes in another folder, and neither is recording that keep protects
// with a bookmark.
//
// Segments go in order of how far through their camera's retention they
// are (their age divided by the camera's retention), not oldest first:
// the retention sweep has already trimmed cameras kept for a short time,
// so oldest first would always take the video of cameras kept longest,
// such as 90 days of a cash office, while 14-day cameras kept all of
// theirs. Cameras kept until the disk needs the space count as kept for
// the longest retention set; with none set, the oldest go first. Ties go
// by start, then stream, then the order of the roots.
func FreeUp(roots []FreeRoot, want uint64, space func() (Disk, error), keep Retention, now time.Time) (Freed, error) {
	out := Freed{Early: map[int64]time.Time{}, EarlyFrom: map[int64]time.Time{}}
	d, err := space()
	if err != nil || d.Free >= want {
		return out, err
	}
	var segs []segment
	for i, r := range roots {
		list, err := segments(r.Dir)
		if err != nil {
			return out, err
		}
		for j := range list {
			list[j].root = i
		}
		segs = append(segs, list...)
	}
	// The newest segment of each stream in each folder.
	type rootPath struct {
		root int
		path string
	}
	newest := map[rootPath]time.Time{}
	for _, s := range segs {
		if k := (rootPath{s.root, s.path}); s.start.After(newest[k]) {
			newest[k] = s.start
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
		if c := strings.Compare(segs[i].path, segs[j].path); c != 0 {
			return c < 0
		}
		return segs[i].root < segs[j].root
	})
	for _, i := range order {
		s := segs[i]
		r := roots[s.root]
		cam := pathCamera(s.path)
		if r.Home != nil && r.Home(s.path) {
			if s.start.Equal(newest[rootPath{s.root, s.path}]) {
				continue
			}
		} else if now.Sub(s.end) < segmentIdle {
			continue
		}
		if keep.protected(cam, s.start, s.end) {
			continue
		}
		if err := os.Remove(filepath.Join(r.Dir, s.path, s.file)); err != nil {
			continue
		}
		out.Files++
		out.Bytes += s.size
		if d := keep.days(cam); d > 0 && s.end.After(now.Add(-time.Duration(d)*24*time.Hour)) {
			if s.end.After(out.Early[cam]) {
				out.Early[cam] = s.end
			}
			if from, ok := out.EarlyFrom[cam]; !ok || s.start.Before(from) {
				out.EarlyFrom[cam] = s.start
			}
		}
		if d, err = space(); err != nil || d.Free >= want {
			return out, err
		}
	}
	return out, nil
}

// guardSpace is one pass of the storage guard over the folders of one
// space: when it has less free than reserve, the recordings furthest
// through their retention are deleted (FreeUp) until reserve and
// FreeMargin are free. reserve gives the free space to keep on a disk of
// that size. The cameras that lost recording before their retention was
// up are noted in up. It returns what was deleted, and the space after.
func guardSpace(ctx context.Context, roots []FreeRoot, space func() (Disk, error), reserve func(Disk) uint64,
	policy func(context.Context) (Retention, error), up *upkeep, now time.Time, log *slog.Logger) (Freed, Disk) {
	d, err := space()
	if err != nil {
		log.Warn("cannot read free disk space", "dir", roots[0].Dir, "err", err)
		return Freed{}, d
	}
	want := reserve(d)
	if d.Free >= want {
		return Freed{}, d
	}
	keep, err := policy(ctx)
	if err != nil {
		log.Warn("cannot free disk space", "dir", roots[0].Dir, "err", err)
		return Freed{}, d
	}
	freed, err := FreeUp(roots, want+FreeMargin(d), space, keep, now)
	up.noteEarly(freed, now)
	if freed.Files > 0 {
		d, _ = space()
		log.Warn("disk nearly full: deleted the oldest recordings", "dir", roots[0].Dir, "files", freed.Files, "bytes", freed.Bytes, "free", d.Free)
	}
	if err != nil {
		log.Warn("cannot free disk space", "dir", roots[0].Dir, "err", err)
	}
	return freed, d
}

// RunStorageGuard keeps free space on the recordings disk, checking every
// interval until ctx ends. minFree of 0 uses MinFree. policy gives the
// bookmarked recordings to keep and each camera's retention. report is
// called after old recordings were deleted. Each pass also checks that
// the recordings disk is connected (see CheckRecordingsDisk), and deletes
// recordings that a full disk left unreadable (see RemoveUnreadable).
//
// This is the guard of a Manager's one recordings folder, as before
// recording disks. The server runs the guard of each recording disk in
// Disks instead (build step 5 of docs/product/recording-disks-design.md).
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
	reserve := func(d Disk) uint64 {
		if minFree == 0 {
			return MinFree(d)
		}
		return minFree
	}
	freed, d := guardSpace(ctx, []FreeRoot{{Dir: dir, Home: EveryStream}}, func() (Disk, error) { return diskSpace(dir) }, reserve, policy, &m.up, time.Now(), m.log)
	if freed.Files > 0 && report != nil {
		report(freed.Files, freed.Bytes, d)
	}
}

// DeletedEarly lists, by camera, the recording the storage guard deleted
// before the camera's retention was up, since the server started: the
// camera keeps less than its retention.
func (m *Manager) DeletedEarly() map[int64]Early { return m.up.deletedEarly() }

// RecordingsDir is the folder MediaMTX records into.
func (m *Manager) RecordingsDir() string { return m.set.RecordingsDir }
