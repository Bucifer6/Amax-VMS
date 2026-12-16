// Adapted from MediaMTX v1.22.1 (MIT licence, Copyright (c) 2019 aler9). See LICENSE.mediamtx.
// Source: FindSegments in internal/recordstore/segment.go.
//
// Changes: several root folders per path, read in parallel, each with a
// deadline; only <root>/<path> itself is read (not recursive), regular
// files only; a missing path folder holds nothing; the same file name in
// two roots counts once; the sort is stable on start, name and root.

package recordings

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"sort"
	"sync"
	"time"

	amp4 "github.com/abema/go-mp4"
)

// segment is one recording segment file.
type segment struct {
	ru    *rootUse
	name  string
	path  string
	start time.Time
}

func isVersionError(err error) bool {
	return errors.Is(err, amp4.ErrUnsupportedBoxVersion)
}

// pathDir joins a checked path name to a root folder, and makes sure the
// result stays inside it.
func pathDir(root, path string) (string, bool) {
	rel := filepath.FromSlash(path)
	if !filepath.IsLocal(rel) {
		return "", false
	}
	return filepath.Join(root, rel), true
}

// readRoot lists the segments of one root folder that start at or before
// end.
func (s *Server) readRoot(ctx context.Context, ru *rootUse, path string, end *time.Time) []*segment {
	dir, ok := pathDir(ru.dir, path)
	if !ok {
		return nil
	}

	fi, err := call(ctx, ru, func() (fs.FileInfo, error) { return s.fs.Lstat(dir) }, nil)
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, errStalled) || errors.Is(err, errGone) {
			return nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			ru.giveUp(err)
			return nil
		}

		// The path folder is missing. That is normal when nothing was
		// recorded there, but not when the root folder itself is missing
		// (for example a disk that is not mounted).
		_, err = call(ctx, ru, func() (fs.FileInfo, error) { return s.fs.Stat(ru.dir) }, nil)
		if err != nil && ctx.Err() == nil && !errors.Is(err, errStalled) && !errors.Is(err, errGone) {
			ru.giveUp(err)
		}
		return nil
	}

	if fi.Mode()&fs.ModeSymlink != 0 || !fi.IsDir() {
		s.logRateLimited("notdir:"+dir, "Recording folder skipped, because it is not a plain folder", "folder", dir)
		return nil
	}

	entries, err := call(ctx, ru, func() ([]fs.DirEntry, error) { return s.fs.ReadDir(dir) }, nil)
	if err != nil {
		if ctx.Err() == nil && !errors.Is(err, errStalled) && !errors.Is(err, errGone) {
			ru.giveUp(err)
		}
		return nil
	}

	var out []*segment
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}

		name := e.Name()
		start, ok := SegmentStart(name)
		if !ok {
			continue
		}

		// gather all segments that start before the end of the playback
		if end != nil && end.Before(start) {
			continue
		}

		out = append(out, &segment{ru: ru, name: name, path: filepath.Join(dir, name), start: start})
	}
	return out
}

// findSegments returns the segments of path in the request's roots,
// selected as MediaMTX selects them: those that start at or before end,
// from the one that may contain start. It returns ErrNotFound when there
// are none.
func (s *Server) findSegments(
	ctx context.Context,
	rq *request,
	path string,
	start *time.Time,
	end *time.Time,
) ([]*segment, error) {
	// double protection against directory traversal attacks
	if err := checkPathName(path); err != nil {
		return nil, badPathError(path, err)
	}

	perRoot := make([][]*segment, len(rq.roots))
	var wg sync.WaitGroup
	for i, ru := range rq.roots {
		wg.Add(1)
		go func() {
			defer wg.Done()
			perRoot[i] = s.readRoot(ctx, ru, path, end)
		}()
	}
	wg.Wait()

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	segments := s.mergeRoots(ctx, perRoot)

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if len(segments) == 0 {
		return nil, ErrNotFound
	}

	sort.SliceStable(segments, func(i, j int) bool {
		a, b := segments[i], segments[j]
		if !a.start.Equal(b.start) {
			return a.start.Before(b.start)
		}
		if a.name != b.name {
			return a.name < b.name
		}
		return a.ru.index < b.ru.index
	})

	if start != nil {
		if start.Before(segments[0].start) {
			return segments, nil
		}

		// find the segment that may contain the start of the playback and remove all previous ones
		found := false
		for i := 0; i < len(segments)-1; i++ {
			if !start.Before(segments[i].start) && start.Before(segments[i+1].start) {
				segments = segments[i:]
				found = true
				break
			}
		}

		// otherwise, keep the last segment only and check if it may contain the start of the playback
		if !found {
			segments = segments[len(segments)-1:]
			if segments[len(segments)-1].start.After(*start) {
				return nil, ErrNotFound
			}
		}
	}

	return segments, nil
}

// mergeRoots joins the roots' lists. The same file name in two roots
// counts once: the larger file is kept, and on a tie (or when a size
// cannot be read) the earlier root.
func (s *Server) mergeRoots(ctx context.Context, perRoot [][]*segment) []*segment {
	var out []*segment
	byName := map[string]int{}

	for _, list := range perRoot {
		for _, seg := range list {
			j, dup := byName[seg.name]
			if !dup {
				byName[seg.name] = len(out)
				out = append(out, seg)
				continue
			}

			kept := out[j]
			if s.segmentSize(ctx, seg) > s.segmentSize(ctx, kept) {
				out[j] = seg
			}
		}
	}

	return out
}

// segmentSize returns a segment's size, or -1 when it cannot be read.
func (s *Server) segmentSize(ctx context.Context, seg *segment) int64 {
	fi, err := call(ctx, seg.ru, func() (fs.FileInfo, error) { return s.fs.Lstat(seg.path) }, nil)
	if err != nil {
		return -1
	}
	return fi.Size()
}
