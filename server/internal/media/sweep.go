package media

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// MediaMTX deletes old recordings only for paths in its configuration, so
// recordings of a removed camera would stay forever. The sweep applies
// the same retention to them: each file is deleted once it is older than
// the retention period, never sooner, so removing a camera doesn't
// destroy footage that may be needed.

var (
	pathDir     = regexp.MustCompile(`^cam\d+_(hi|lo)$`)
	segmentFile = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}_\d{2}-\d{2}-\d{2}-\d+\.mp4$`)
)

// SweepOrphans deletes recording segments older than maxAge in path
// folders under dir that are not in active, and removes folders left
// empty. Only folders and files named the way the server names them are
// touched. It returns how many files it deleted.
func SweepOrphans(dir string, active map[string]bool, maxAge time.Duration, now time.Time) (int, error) {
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
		if !e.IsDir() || !pathDir.MatchString(e.Name()) || active[e.Name()] {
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
			info, err := f.Info()
			if err != nil || !f.Type().IsRegular() || !segmentFile.MatchString(f.Name()) || now.Sub(info.ModTime()) < maxAge {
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

// activePaths returns the set of path names the cameras record to.
func activePaths(cams []store.Camera) map[string]bool {
	out := map[string]bool{}
	for _, p := range Paths(cams) {
		out[p.Path] = true
	}
	return out
}

// RunSweeper sweeps orphaned recordings every interval until ctx ends.
// cameras returns the current camera list. Nothing is swept when
// retention is unlimited (RetentionDays <= 0).
func (m *Manager) RunSweeper(ctx context.Context, interval time.Duration, cameras func(context.Context) ([]store.Camera, error)) {
	if m.set.RetentionDays <= 0 {
		return
	}
	maxAge := time.Duration(m.set.RetentionDays) * 24 * time.Hour
	dir := filepath.Join(m.set.DataDir, "recordings")
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		cams, err := cameras(ctx)
		if err == nil {
			n, err := SweepOrphans(dir, activePaths(cams), maxAge, time.Now())
			if n > 0 {
				m.log.Info("deleted old recordings of removed cameras", "files", n)
			}
			if err != nil {
				m.log.Warn("cannot delete some old recordings", "err", err)
			}
		} else if ctx.Err() == nil {
			m.log.Warn("cannot list cameras for the recordings sweep", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
