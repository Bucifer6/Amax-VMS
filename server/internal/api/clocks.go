package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
	"github.com/Bucifer6/amax-vms/server/internal/timesync"
)

// ClockKeeper keeps cameras' clocks on the server's time.
type ClockKeeper interface {
	SyncAll(ctx context.Context)
	SyncCamera(ctx context.Context, cam store.Camera) store.CameraClock
	NTPStatus(ctx context.Context) timesync.NTPStatus
	ServerZone() (name, posix string)
	Kick()
}

type cameraClockView struct {
	store.CameraClock
	Name string `json:"name"`
}

func (s *Server) clocksView(ctx context.Context) (map[string]any, error) {
	set, err := s.Store.TimeSync(ctx)
	if err != nil {
		return nil, err
	}
	clocks, err := s.Store.CameraClocks(ctx)
	if err != nil {
		return nil, err
	}
	cams, err := s.Store.Cameras(ctx)
	if err != nil {
		return nil, err
	}
	names := map[int64]string{}
	for _, c := range cams {
		names[c.ID] = c.Name
	}
	list := make([]cameraClockView, 0, len(clocks))
	for _, k := range clocks {
		list = append(list, cameraClockView{CameraClock: k, Name: names[k.CameraID]})
	}
	zone, posix := s.Clocks.ServerZone()
	return map[string]any{
		"settings": set,
		"server": map[string]any{
			"time":     time.Now().UTC(),
			"zone":     zone,
			"posix_tz": posix,
			"ntp":      s.Clocks.NTPStatus(ctx),
		},
		"cameras": list,
	}, nil
}

// clocksOff answers 409 and reports true when this server has no camera
// clock sync.
func (s *Server) clocksOff(w http.ResponseWriter) bool {
	if s.Clocks == nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "camera clock sync is not available on this server"})
		return true
	}
	return false
}

// getClocks returns how the server keeps camera clocks right, the server's
// own time and time zone, and each camera's clock as last checked.
func (s *Server) getClocks(w http.ResponseWriter, r *http.Request) {
	if s.clocksOff(w) {
		return
	}
	v, err := s.clocksView(r.Context())
	if err != nil {
		s.internalError(w, "read camera clocks", err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// putClocks saves how camera clocks are kept right and applies the new
// settings now.
func (s *Server) putClocks(w http.ResponseWriter, r *http.Request) {
	if s.clocksOff(w) {
		return
	}
	var req store.TimeSync
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	set, err := s.Store.SetTimeSync(r.Context(), req)
	if errors.Is(err, store.ErrBadTimeSync) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err != nil {
		s.internalError(w, "save camera clock settings", err)
		return
	}
	s.audit(r, "", "clocks.settings", fmt.Sprintf("mode %s, every %d min, drift %d s, time zone %t", set.Mode, set.IntervalMinutes, set.MaxDriftSeconds, set.SetTimeZone))
	// Apply the new settings now.
	s.Clocks.Kick()
	v, err := s.clocksView(r.Context())
	if err != nil {
		s.internalError(w, "read camera clocks", err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// syncClocks checks and corrects every camera's clock now.
func (s *Server) syncClocks(w http.ResponseWriter, r *http.Request) {
	if s.clocksOff(w) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	s.Clocks.SyncAll(ctx)
	s.audit(r, "", "clocks.sync", "all cameras")
	v, err := s.clocksView(r.Context())
	if err != nil {
		s.internalError(w, "read camera clocks", err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// putCameraClock turns keeping one camera's clock on or off, then checks
// it.
func (s *Server) putCameraClock(w http.ResponseWriter, r *http.Request) {
	if s.clocksOff(w) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req struct {
		Sync *bool `json:"sync"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil || req.Sync == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "send {\"sync\": true} or {\"sync\": false}"})
		return
	}
	cam, ok := s.cameraOr404(w, r, id)
	if !ok {
		return
	}
	if err := s.Store.SetCameraClockSync(r.Context(), id, *req.Sync); err != nil {
		s.internalError(w, "save camera clock setting", err)
		return
	}
	what := "off"
	if *req.Sync {
		what = "on"
	}
	s.audit(r, "", "clocks.camera", fmt.Sprintf("camera %d (%s): keep clock %s", cam.ID, cam.Name, what))
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	k := s.Clocks.SyncCamera(ctx, cam)
	writeJSON(w, http.StatusOK, cameraClockView{CameraClock: k, Name: cam.Name})
}

// syncCameraClock checks and corrects one camera's clock now.
func (s *Server) syncCameraClock(w http.ResponseWriter, r *http.Request) {
	if s.clocksOff(w) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	cam, ok := s.cameraOr404(w, r, id)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	k := s.Clocks.SyncCamera(ctx, cam)
	writeJSON(w, http.StatusOK, cameraClockView{CameraClock: k, Name: cam.Name})
}
