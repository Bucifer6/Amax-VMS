package media

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// segmentIdle is how long a segment must go unchanged before the
// unreadable check looks at it. MediaMTX adds to the segment it records
// every second, so one idle this long is finished.
const segmentIdle = 2 * time.Minute

// maxSegmentInit bounds the ftyp and moov boxes checkSegment reads. A
// MediaMTX segment's are under a few kilobytes.
const maxSegmentInit = 16 << 20

// checkSegment reads a recording segment the way MediaMTX's playback
// server does (recordstore.SegmentFMP4ReadHeaderAndDuration in v1.22) and
// says why it cannot be read, or nil. The playback server answers 500 to
// a list of recordings that includes one segment it cannot read, so one
// such file hides all of a camera's recordings around it.
//
// A segment is unreadable when its ftyp or moov box is missing or cut
// off, or when its header gives no duration (MediaMTX writes that when
// it closes the segment) and it holds no whole fragment of video either.
// That is what a write that failed for want of disk space leaves.
func checkSegment(path string) error {
	f, err := os.Open(path)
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

	ftypSize, kind, err := box()
	if err != nil || kind != "ftyp" {
		return fmt.Errorf("no ftyp box: %w", eofIfNil(err))
	}
	if _, err := f.Seek(ftypSize, io.SeekStart); err != nil {
		return err
	}
	moovSize, kind, err := box()
	if err != nil || kind != "moov" {
		return fmt.Errorf("no moov box: %w", eofIfNil(err))
	}
	if moovSize < 8 || ftypSize+moovSize > min(size, maxSegmentInit) {
		return errors.New("moov box cut off")
	}
	moov := make([]byte, moovSize-8)
	if _, err := io.ReadFull(f, moov); err != nil {
		return fmt.Errorf("moov box cut off: %w", err)
	}

	// mvhd comes first in moov. The playback server reads the version 0
	// duration and divides by the time scale.
	if len(moov) < 28 || string(moov[4:8]) != "mvhd" || int(binary.BigEndian.Uint32(moov[:4])) > len(moov) {
		return errors.New("no mvhd box")
	}
	var timescale, duration uint32
	if moov[8] == 0 {
		timescale = binary.BigEndian.Uint32(moov[20:24])
		duration = binary.BigEndian.Uint32(moov[24:28])
	} else if len(moov) >= 32 {
		timescale = binary.BigEndian.Uint32(moov[28:32])
	}
	if timescale == 0 {
		return errors.New("no time scale")
	}
	if duration != 0 {
		return nil
	}

	// No duration: the playback server needs at least one moof box
	// followed by the start of an mdat box. What comes after may be cut
	// off: it reads up to there.
	moofSize, kind, err := box()
	if err != nil || kind != "moof" || moofSize < 16 {
		return errors.New("no video in it")
	}
	if _, err := f.Seek(moofSize-8, io.SeekCurrent); err != nil {
		return err
	}
	if _, kind, err := box(); err != nil || kind != "mdat" {
		return errors.New("no video in it")
	}
	return nil
}

// eofIfNil gives the playback server's reason for a box that is missing
// rather than cut off.
func eofIfNil(err error) error {
	if err == nil {
		return errors.New("wrong box")
	}
	return err
}

// RemoveUnreadable deletes the recording segments under dir that
// MediaMTX's playback server cannot read (see checkSegment). They hold no
// video that anything could play, and each one makes the server answer
// 500 to every list of recordings that includes it.
//
// It checks segments last changed after since and no later than idle,
// since MediaMTX may still be writing newer ones. With since zero it
// checks every segment. Only folders and files named the way the server
// names them are touched. It returns the paths it deleted.
func RemoveUnreadable(dir string, since, idle time.Time) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var removed []string
	var firstErr error
	for _, e := range entries {
		if !e.IsDir() || !pathDir.MatchString(e.Name()) {
			continue
		}
		sub := filepath.Join(dir, e.Name())
		files, err := os.ReadDir(sub)
		if err != nil {
			firstErr = errors.Join(firstErr, err)
			continue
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
			if mod := info.ModTime(); !mod.After(since) || mod.After(idle) {
				continue
			}
			p := filepath.Join(sub, f.Name())
			if checkSegment(p) == nil {
				continue
			}
			if err := os.Remove(p); err != nil {
				firstErr = errors.Join(firstErr, err)
				continue
			}
			removed = append(removed, p)
		}
	}
	return removed, firstErr
}

// removeUnreadable is the storage guard's unreadable check: it deletes the
// segments MediaMTX's playback server cannot read that changed since the
// last pass and have gone idle (see RemoveUnreadable). The first pass
// after the server starts checks every segment.
func (m *Manager) removeUnreadable(now time.Time) {
	if !m.CheckRecordingsDisk() {
		return
	}
	idle := now.Add(-segmentIdle)
	removed, err := RemoveUnreadable(m.RecordingsDir(), m.unreadableTo, idle)
	if len(removed) > 0 {
		m.log.Warn("deleted recordings that could not be read, with no video in them, so they do not hide the recordings around them",
			"files", len(removed), "first", removed[0])
	}
	if err != nil {
		m.log.Warn("cannot check recordings for unreadable files", "err", err)
	}
	// On, even after an error: what failed is retried by no pass, but
	// every pass would otherwise read every recording again.
	m.unreadableTo = idle
}
