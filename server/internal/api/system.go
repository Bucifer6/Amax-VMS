package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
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

// systemCamera is a camera's recordings in GET /api/v1/system, with the
// disk each of its recorded streams records onto now, by role
// ({"hi": 2, "lo": 1}).
type systemCamera struct {
	CameraStorage
	RecordsOn map[string]int64 `json:"records_on"`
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
//
// With the recording disks (build step 5), every figure comes from what
// the disks' probes and scans last found, so a disk that hangs can't hold
// the page up: disk and min_free add up the disks that take recordings
// (build step 7; a space group counts once), and the recordings are
// added up over every disk that can be read. disks lists every disk
// (section 10.2, without grant), and each camera says which disk each of
// its streams records onto (records_on).
// They are given whether or not MediaMTX runs, as the recordings play
// and are kept either way.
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
		out["retention_days"] = s.Media.Settings().RetentionDays
	} else if s.RetentionDays > 0 {
		out["retention_days"] = s.RetentionDays
	}
	out["recordings_available"] = s.Recordings != nil && s.Recordings.Listening().Up
	if s.Disks != nil {
		disks := s.Disks.DiskStatuses()
		list, p, on := s.systemDisks(cams, disks)
		if len(p.members) > 0 {
			// The pool of the disks that take recordings (build step 7),
			// which older apps show as the recordings disk.
			out["disk"] = media.Disk{Total: p.Total, Free: p.Free}
			out["min_free"] = p.Reserve
		}
		out["disks"] = list
		usage, _ := diskUsage(disks)
		perCam, removed := cameraStorage(cams, usage)
		var total int64
		for _, u := range usage {
			total += u.Bytes
		}
		out["recordings_bytes"] = total
		out["removed_cameras_bytes"] = removed
		withDisks := make([]systemCamera, len(perCam))
		for i, c := range perCam {
			withDisks[i] = systemCamera{CameraStorage: c, RecordsOn: on[c.CameraID]}
			if withDisks[i].RecordsOn == nil {
				withDisks[i].RecordsOn = map[string]int64{}
			}
		}
		out["cameras"] = withDisks
	} else if s.Media != nil {
		dir := s.Media.RecordingsDir()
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

// acceptClock is an admin saying the server's clock is right after it
// jumped ahead, so deleting old recordings, paused since the jump,
// resumes at the next sweep without restarting the server. As it lets
// recordings be deleted, it needs the admin's password again (and code,
// with two-factor sign-in), unless they signed in moments ago. 204 when
// done; 409 when deleting is not paused for the clock.
func (s *Server) acceptClock(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	notPaused := func() {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "Deleting is not paused for the clock."})
	}
	// The recording disks watch the clock, with or without MediaMTX
	// (build step 5); without them, the media manager does.
	var clock interface {
		RetentionPaused() media.ClockJump
		AcceptClock() (time.Duration, bool)
	}
	switch {
	case s.Disks != nil:
		clock = s.Disks
	case s.Media != nil:
		clock = s.Media
	}
	if clock == nil || !clock.RetentionPaused().Paused {
		notPaused()
		return
	}
	if !s.confirmIdentity(w, r, req.Password, req.Code, "say the new time is right") {
		return
	}
	by, ok := clock.AcceptClock()
	if !ok {
		notPaused() // set right meanwhile, or another admin was first
		return
	}
	s.audit(r, "", "settings.clock_accept", fmt.Sprintf("the new time is right: the clock had jumped %s ahead", plainDuration(by)))
	w.WriteHeader(http.StatusNoContent)
}

// serverLog returns the newest lines of the server's log, including the
// media server's, so administrators can see why a camera or live video
// fails without opening the log file on the server. ?lines= picks how many
// (default 500, at most 3000); ?filter= keeps lines containing that text,
// case ignored.
func (s *Server) serverLog(w http.ResponseWriter, r *http.Request) {
	if s.RecentLog == nil {
		writeJSON(w, http.StatusOK, map[string]any{"lines": []string{}, "kept": false})
		return
	}
	n, _ := strconv.Atoi(r.URL.Query().Get("lines"))
	if n <= 0 {
		n = 500
	}
	n = min(n, 3000)
	filter := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("filter")))
	var lines []string
	if filter == "" {
		lines = s.RecentLog(n)
	} else {
		all := s.RecentLog(0)
		for i := len(all) - 1; i >= 0 && len(lines) < n; i-- {
			if strings.Contains(strings.ToLower(all[i]), filter) {
				lines = append(lines, all[i])
			}
		}
		slices.Reverse(lines)
	}
	if lines == nil {
		lines = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"lines": lines, "kept": true})
}
