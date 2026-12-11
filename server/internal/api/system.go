package api

import (
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/media"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// StoragePruned tells admins the disk was nearly full and the oldest
// recordings were deleted early.
const StoragePruned = "storage.pruned"

// usageCache keeps the last count of recordings on disk for a short while,
// since counting walks every segment file.
type usageCache struct {
	mu    sync.Mutex
	at    time.Time
	usage map[string]media.PathUsage
}

func (c *usageCache) get(dir string, maxAge time.Duration) (map[string]media.PathUsage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.usage != nil && time.Since(c.at) < maxAge {
		return c.usage, nil
	}
	u, err := media.Usage(dir)
	if err != nil {
		return nil, err
	}
	c.usage, c.at = u, time.Now()
	return u, nil
}

// CameraStorage is what one camera's recordings take up.
type CameraStorage struct {
	CameraID int64  `json:"camera_id"`
	Name     string `json:"name"`
	Bytes    int64  `json:"bytes"`
	// Oldest is when its oldest kept recording starts; zero if none.
	Oldest time.Time `json:"oldest,omitzero"`
	// PerDay estimates how much it records in a day, from what is kept.
	PerDay int64 `json:"per_day"`
}

// cameraStorage adds up recordings by camera. Paths of removed cameras are
// returned as the second result.
func cameraStorage(cams []store.Camera, usage map[string]media.PathUsage) ([]CameraStorage, int64) {
	byID := map[int64]*CameraStorage{}
	out := make([]CameraStorage, len(cams))
	for i, c := range cams {
		out[i] = CameraStorage{CameraID: c.ID, Name: c.Name}
		byID[c.ID] = &out[i]
	}
	span := map[int64][2]time.Time{}
	var removed int64
	for path, u := range usage {
		idText, _, ok := strings.Cut(strings.TrimPrefix(path, "cam"), "_")
		id, err := strconv.ParseInt(idText, 10, 64)
		cs := byID[id]
		if !ok || err != nil || cs == nil {
			removed += u.Bytes
			continue
		}
		cs.Bytes += u.Bytes
		s := span[id]
		if s[0].IsZero() || u.Oldest.Before(s[0]) {
			s[0] = u.Oldest
		}
		if u.Newest.After(s[1]) {
			s[1] = u.Newest
		}
		span[id] = s
	}
	for i := range out {
		s, ok := span[out[i].CameraID]
		if !ok {
			continue
		}
		out[i].Oldest = s[0]
		// The newest segment runs up to 10 minutes past its start.
		kept := s[1].Add(10 * time.Minute).Sub(s[0])
		kept = max(kept, time.Hour)
		out[i].PerDay = int64(float64(out[i].Bytes) / kept.Hours() * 24)
	}
	return out, removed
}

// systemInfo answers GET /api/v1/system: version, disk space and what
// each camera's recordings take up.
func (s *Server) systemInfo(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{
		"version":         Version,
		"started_at":      s.Started,
		"media_available": s.Media != nil,
		"ai":              s.AI,
	}
	cams, err := s.Store.Cameras(r.Context())
	if err != nil {
		s.internalError(w, "list cameras", err)
		return
	}
	out["cameras_total"] = len(cams)
	if s.Media != nil {
		dir := s.Media.RecordingsDir()
		out["retention_days"] = s.Media.Settings().RetentionDays
		if d, err := media.DiskSpace(dir); err == nil {
			minFree := s.MinFree
			if minFree == 0 {
				minFree = media.MinFree(d)
			}
			out["disk"] = d
			out["min_free"] = minFree
		} else {
			s.Log.Warn("cannot read free disk space", "err", err)
		}
		usage, err := s.usage.get(dir, 30*time.Second)
		if err != nil {
			s.internalError(w, "count recordings", err)
			return
		}
		perCam, removed := cameraStorage(cams, usage)
		var total int64
		for _, u := range usage {
			total += u.Bytes
		}
		out["recordings_bytes"] = total
		out["removed_cameras_bytes"] = removed
		out["cameras"] = perCam
	}
	writeJSON(w, http.StatusOK, out)
}
