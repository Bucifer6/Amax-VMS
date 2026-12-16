package media

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// segmentIdle is how long a segment must go unchanged before the
// unreadable check looks at it. MediaMTX adds to the segment it records
// every second, so one idle this long is finished.
const segmentIdle = 2 * time.Minute

// maxSegmentInit bounds the ftyp and moov boxes checkSegment reads. A
// MediaMTX segment's are under a few kilobytes.
const maxSegmentInit = 16 << 20

// UnplayableFolder, in the recordings folder, holds segments MediaMTX's
// playback server can't read that a bookmark or an incident keeps. It is
// not named like a camera's folder, so MediaMTX doesn't list it, nor do
// retention or the storage guard delete what is in it.
const UnplayableFolder = "unplayable"

// errUnplayable marks a segment whose own contents show that the
// playback server can't read it.
var errUnplayable = errors.New("MediaMTX can't play it")

// checkSegment reads a recording segment the way MediaMTX's playback
// server does (recordstore.SegmentFMP4ReadHeaderAndDuration in v1.22) and
// says why it cannot be read, or nil. The playback server answers 500 to
// a list of recordings that includes one segment it cannot read, so one
// such file hides all of a camera's recordings around it.
//
// A segment is unreadable when its ftyp or moov box is missing or cut
// off, or when its header gives no duration (MediaMTX writes that when
// it closes the segment) and it holds no whole fragment of video either.
// That is what a write that failed for want of disk space leaves. Such a
// fault is an error that is errUnplayable. The file ending early (io.EOF,
// io.ErrUnexpectedEOF) is the only read error that counts as one: any
// other error opening or reading the file (no permission, a failing disk,
// a network share that dropped out) says nothing about the video in it,
// and is returned as it is.
func checkSegment(path string) error {
	f, err := openSegment(path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	size := info.Size()
	box := func() (int64, string, error) {
		var b [8]byte
		if _, err := io.ReadFull(f, b[:]); err != nil {
			return 0, "", err
		}
		return int64(binary.BigEndian.Uint32(b[:4])), string(b[4:]), nil
	}
	fault := func(why string, err error) error {
		if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
			return err
		}
		if err != nil {
			return fmt.Errorf("%w: %s: %w", errUnplayable, why, err)
		}
		return fmt.Errorf("%w: %s", errUnplayable, why)
	}

	ftypSize, kind, err := box()
	if err != nil || kind != "ftyp" {
		return fault("no ftyp box", err)
	}
	if _, err := f.Seek(ftypSize, io.SeekStart); err != nil {
		return err
	}
	moovSize, kind, err := box()
	if err != nil || kind != "moov" {
		return fault("no moov box", err)
	}
	if moovSize < 8 || ftypSize+moovSize > min(size, maxSegmentInit) {
		return fault("moov box cut off", nil)
	}
	moov := make([]byte, moovSize-8)
	if _, err := io.ReadFull(f, moov); err != nil {
		return fault("moov box cut off", err)
	}

	// mvhd comes first in moov. The playback server reads the version 0
	// duration and divides by the time scale.
	if len(moov) < 28 || string(moov[4:8]) != "mvhd" || int(binary.BigEndian.Uint32(moov[:4])) > len(moov) {
		return fault("no mvhd box", nil)
	}
	var timescale, duration uint32
	if moov[8] == 0 {
		timescale = binary.BigEndian.Uint32(moov[20:24])
		duration = binary.BigEndian.Uint32(moov[24:28])
	} else if len(moov) >= 32 {
		timescale = binary.BigEndian.Uint32(moov[28:32])
	}
	if timescale == 0 {
		return fault("no time scale", nil)
	}
	if duration != 0 {
		return nil
	}

	// No duration: the playback server needs at least one moof box
	// followed by the start of an mdat box. What comes after may be cut
	// off: it reads up to there.
	moofSize, kind, err := box()
	if err != nil || kind != "moof" || moofSize < 16 {
		return fault("no video in it", err)
	}
	if _, err := f.Seek(moofSize-8, io.SeekCurrent); err != nil {
		return err
	}
	if _, kind, err := box(); err != nil || kind != "mdat" {
		return fault("no video in it", err)
	}
	return nil
}

// segmentReader is an open segment file.
type segmentReader interface {
	io.ReadSeekCloser
	Stat() (fs.FileInfo, error)
}

// openSegment opens a segment for checkSegment. Tests replace it.
var openSegment = func(path string) (segmentReader, error) { return os.Open(path) }

// UnreadableCheck is one pass of RemoveUnreadable.
type UnreadableCheck struct {
	// Since and Idle bound the segments checked by when they last
	// changed: after Since (zero for every segment) and no later than
	// Idle, since MediaMTX may still be writing newer ones.
	Since, Idle time.Time
	// Retry are segments, or camera folders, that an earlier pass could
	// not read: they are checked again whenever they last changed.
	Retry []string
	// Held reports whether a bookmark or an incident keeps a camera's
	// recording from start to end. Nil holds nothing.
	Held func(cam int64, start, end time.Time) bool
}

// UnreadableResult is what a pass of RemoveUnreadable did.
type UnreadableResult struct {
	// Removed are the segments deleted.
	Removed []string
	// SetAside are where the segments a bookmark or an incident keeps
	// were moved to, in UnplayableFolder.
	SetAside []string
	// Unchecked are the segments, and camera folders, that could not be
	// read, with why. They are kept, and want checking again.
	Unchecked map[string]error
}

// RemoveUnreadable deletes the recording segments under dir that
// MediaMTX's playback server cannot read (see checkSegment). They hold no
// video that anything could play, and each one makes the server answer
// 500 to every list of recordings that includes it. A segment that a
// bookmark or an incident keeps (c.Held) is not deleted but moved into
// UnplayableFolder, where it no longer hides the others. A segment that
// can't be opened or read is kept, whatever the reason, and reported in
// Unchecked.
//
// Only folders and files named the way the server names them are
// touched. The error is about folders it could not move a segment into.
func RemoveUnreadable(dir string, c UnreadableCheck) (UnreadableResult, error) {
	res := UnreadableResult{Unchecked: map[string]error{}}
	var firstErr error
	check := func(sub, name string, start time.Time, end time.Time) {
		p := filepath.Join(sub, name)
		err := checkSegment(p)
		switch {
		case err == nil:
			return
		case errors.Is(err, fs.ErrNotExist):
			// Gone since it was listed.
			return
		case !errors.Is(err, errUnplayable):
			res.Unchecked[p] = err
			return
		}
		cam := pathCamera(filepath.Base(sub))
		if c.Held != nil && c.Held(cam, start, end) {
			to := filepath.Join(dir, UnplayableFolder, filepath.Base(sub), name)
			err := os.MkdirAll(filepath.Dir(to), 0o700)
			if err == nil {
				err = os.Rename(p, to)
			}
			if err != nil {
				firstErr = errors.Join(firstErr, err)
				return
			}
			res.SetAside = append(res.SetAside, to)
			return
		}
		if err := os.Remove(p); err != nil {
			firstErr = errors.Join(firstErr, err)
			return
		}
		res.Removed = append(res.Removed, p)
	}
	scan := func(sub string, since time.Time) {
		files, err := os.ReadDir(sub)
		if errors.Is(err, fs.ErrNotExist) {
			return
		}
		if err != nil {
			res.Unchecked[sub] = err
			return
		}
		for _, f := range files {
			start, ok := segmentStart(f.Name())
			if !ok || !f.Type().IsRegular() {
				continue
			}
			// A segment runs ten minutes, so one that started hours
			// before the last pass ended before it: skip it without
			// reading its time.
			if !since.IsZero() && start.Before(since.Add(-6*time.Hour)) {
				continue
			}
			info, err := f.Info()
			if err != nil {
				continue
			}
			if mod := info.ModTime(); !mod.After(since) || mod.After(c.Idle) {
				continue
			}
			check(sub, f.Name(), start, info.ModTime())
		}
	}

	// What an earlier pass could not read: a folder is gone through
	// again from the start, a segment checked again.
	retried := map[string]bool{}
	for _, p := range c.Retry {
		info, err := os.Lstat(p)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			continue
		case err != nil:
			res.Unchecked[p] = err
		case info.IsDir():
			if isStreamFolder(dir, p) {
				scan(p, time.Time{})
			}
		case info.Mode().IsRegular():
			start, ok := segmentStart(filepath.Base(p))
			sub := filepath.Dir(p)
			if ok && isStreamFolder(dir, sub) {
				check(sub, filepath.Base(p), start, info.ModTime())
			}
		}
		retried[p] = true
	}

	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return res, firstErr
	}
	if err != nil {
		res.Unchecked[dir] = err
		return res, firstErr
	}
	since := c.Since
	if retried[dir] {
		// The recordings folder itself could not be read before.
		since = time.Time{}
	}
	for _, e := range entries {
		if !e.IsDir() || !pathDir.MatchString(e.Name()) {
			continue
		}
		sub := filepath.Join(dir, e.Name())
		if retried[sub] {
			continue
		}
		scan(sub, since)
	}
	slices.Sort(res.Removed)
	res.Removed = slices.Compact(res.Removed)
	return res, firstErr
}

// isStreamFolder reports whether folder is a stream's folder (cam1_hi)
// right in the recordings folder dir. It joins the two rather than
// comparing prefixes or parent folders, so it holds when dir is the root
// of a volume, such as E:\ or /, which filepath.Clean leaves ending in a
// separator, and when it is a network share's root, such as \\nas\video,
// which it leaves without one.
func isStreamFolder(dir, folder string) bool {
	name := filepath.Base(folder)
	return pathDir.MatchString(name) && filepath.Join(dir, name) == filepath.Clean(folder)
}

// UncheckedRecordings is what the storage guard could not read to check.
type UncheckedRecordings struct {
	// Count is how many segments and camera folders.
	Count int
	// First is one of them, and Err why it could not be read.
	First string
	Err   error
	// Since is when the first of them could not be read.
	Since time.Time
}

// UncheckedRecordings returns the recordings the storage guard could not
// read on its last pass, which it keeps (see RemoveUnreadable).
func (m *Manager) UncheckedRecordings() UncheckedRecordings {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := UncheckedRecordings{Count: len(m.unchecked)}
	for p, u := range m.unchecked {
		if out.Since.IsZero() || u.since.Before(out.Since) || (u.since.Equal(out.Since) && p < out.First) {
			out.First, out.Err, out.Since = p, u.err, u.since
		}
	}
	return out
}

// NoteUncheckedForTests records path as a recording the storage guard
// could not read since since, for other packages' tests.
func (m *Manager) NoteUncheckedForTests(path string, err error, since time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.unchecked == nil {
		m.unchecked = map[string]unchecked{}
	}
	m.unchecked[path] = unchecked{err: err, since: since}
}

// SetAsideRecordings returns how many segments are in the recordings
// folder's UnplayableFolder, and where that is.
func (m *Manager) SetAsideRecordings() (int, string) {
	aside := filepath.Join(m.RecordingsDir(), UnplayableFolder)
	subs, _ := os.ReadDir(aside)
	n := 0
	for _, s := range subs {
		if !s.IsDir() {
			continue
		}
		files, _ := os.ReadDir(filepath.Join(aside, s.Name()))
		for _, f := range files {
			if f.Type().IsRegular() {
				n++
			}
		}
	}
	return n, aside
}

// unchecked is a recording the storage guard could not read.
type unchecked struct {
	err   error
	since time.Time
}

// removeUnreadable is the storage guard's unreadable check (see
// RemoveUnreadable): it checks the segments that changed since the last
// pass and have gone idle, and again those it could not read before. The
// first pass after the server starts checks every segment. policy gives
// the bookmarks, and so the incidents, that keep recordings: it is read
// only when a segment turns out unplayable, and when it can't be read
// every such segment is kept as if held.
func (m *Manager) removeUnreadable(ctx context.Context, now time.Time, policy func(context.Context) (Retention, error)) {
	if !m.CheckRecordingsDisk() {
		return
	}
	idle := now.Add(-segmentIdle)
	var keep *Retention
	held := func(cam int64, start, end time.Time) bool {
		if keep == nil {
			r, err := policy(ctx)
			if err != nil {
				m.log.Warn("cannot read the bookmarks that keep recordings; unplayable recordings are moved aside, not deleted", "err", err)
				return true
			}
			keep = &r
		}
		return keep.protected(cam, start, end)
	}
	m.mu.Lock()
	retry := make([]string, 0, len(m.unchecked))
	for p := range m.unchecked {
		retry = append(retry, p)
	}
	m.mu.Unlock()
	slices.Sort(retry)
	res, err := RemoveUnreadable(m.RecordingsDir(), UnreadableCheck{Since: m.unreadableTo, Idle: idle, Retry: retry, Held: held})
	if len(res.Removed) > 0 {
		m.log.Warn("deleted recordings that MediaMTX could not play (cut off, or with no video in them), so they do not hide the recordings around them",
			"files", len(res.Removed), "first", res.Removed[0])
	}
	if len(res.SetAside) > 0 {
		m.log.Warn("moved recordings that MediaMTX could not play out of its folders: a bookmark or an incident keeps them, so they are not deleted",
			"files", len(res.SetAside), "first", res.SetAside[0], "folder", filepath.Join(m.RecordingsDir(), UnplayableFolder))
	}
	if err != nil {
		m.log.Warn("cannot move unplayable recordings aside; they are kept where they are", "err", err)
	}
	m.mu.Lock()
	was := m.unchecked
	m.unchecked = make(map[string]unchecked, len(res.Unchecked))
	var fresh []string
	for p, err := range res.Unchecked {
		u, ok := was[p]
		if !ok {
			u.since = now
			fresh = append(fresh, p)
		}
		u.err = err
		m.unchecked[p] = u
	}
	// What the recorded-video server noted while this pass ran (see
	// NoteSkipped) was not in retry, so the pass may not have looked at
	// it: it is kept, with when it was found, for the next pass. The
	// server tells of a file only once every 10 minutes.
	for p, u := range was {
		if _, ok := m.unchecked[p]; ok {
			continue
		}
		if _, tried := slices.BinarySearch(retry, p); !tried {
			m.unchecked[p] = u
		}
	}
	m.mu.Unlock()
	if len(fresh) > 0 {
		slices.Sort(fresh)
		m.log.Warn("cannot read recordings to check them; they are kept, and checked again on the next pass",
			"files", len(fresh), "first", fresh[0], "err", res.Unchecked[fresh[0]])
	}
	// On: what could not be read is in m.unchecked and tried again, and
	// every pass would otherwise read every recording again.
	m.unreadableTo = idle
}
