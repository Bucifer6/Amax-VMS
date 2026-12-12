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
// writes in the server's local time followed by its UTC offset (names
// from before v0.16 have no offset and are read as local time).
func segmentStart(name string) (time.Time, bool) {
	m := segmentFile.FindStringSubmatch(name)
	if m == nil {
		return time.Time{}, false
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

// FreeUp deletes the oldest recording segments under dir until space
// reports at least minFree bytes free. The newest segment of each path is
// never deleted, since MediaMTX may still be writing it, and neither is
// recording that keep protects with a bookmark. It returns how many files
// it deleted and how many bytes they held.
func FreeUp(dir string, minFree uint64, space func() (Disk, error), keep Retention) (int, int64, error) {
	d, err := space()
	if err != nil || d.Free >= minFree {
		return 0, 0, err
	}
	segs, err := segments(dir)
	if err != nil {
		return 0, 0, err
	}
	newest := map[string]time.Time{}
	for _, s := range segs {
		if s.start.After(newest[s.path]) {
			newest[s.path] = s.start
		}
	}
	sort.Slice(segs, func(i, j int) bool {
		if !segs[i].start.Equal(segs[j].start) {
			return segs[i].start.Before(segs[j].start)
		}
		return strings.Compare(segs[i].path, segs[j].path) < 0
	})
	files, freed := 0, int64(0)
	for _, s := range segs {
		if s.start.Equal(newest[s.path]) || keep.protected(pathCamera(s.path), s.start, s.end) {
			continue
		}
		if err := os.Remove(filepath.Join(dir, s.path, s.file)); err != nil {
			continue
		}
		files++
		freed += s.size
		if d, err = space(); err != nil || d.Free >= minFree {
			return files, freed, err
		}
	}
	return files, freed, nil
}

// RunStorageGuard keeps free space on the recordings disk, checking every
// interval until ctx ends. minFree of 0 uses MinFree. policy gives the
// bookmarked recordings to keep. report is called after old recordings
// were deleted.
func (m *Manager) RunStorageGuard(ctx context.Context, interval time.Duration, minFree uint64, policy func(context.Context) (Retention, error), report func(files int, bytes int64, d Disk)) {
	dir := m.RecordingsDir()
	space := func() (Disk, error) { return DiskSpace(dir) }
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		if d, err := space(); err != nil {
			m.log.Warn("cannot read free disk space", "err", err)
		} else {
			want := minFree
			if want == 0 {
				want = MinFree(d)
			}
			var files int
			var bytes int64
			if d.Free < want {
				var keep Retention
				if keep, err = policy(ctx); err == nil {
					files, bytes, err = FreeUp(dir, want, space, keep)
				}
			}
			if files > 0 {
				d, _ = space()
				m.log.Warn("disk nearly full: deleted the oldest recordings", "files", files, "bytes", bytes, "free", d.Free)
				if report != nil {
					report(files, bytes, d)
				}
			}
			if err != nil {
				m.log.Warn("cannot free disk space", "err", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// RecordingsDir is the folder MediaMTX records into.
func (m *Manager) RecordingsDir() string { return m.set.RecordingsDir }
