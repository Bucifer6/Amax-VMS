package api

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// HistorySettingsChanged tells admins' apps how long event history is
// kept has changed.
const HistorySettingsChanged = "history_settings.changed"

// historySettingsView is how long event history is kept, with the limits
// and the days that applies to now.
type historySettingsView struct {
	store.HistorySettings
	// KeptDays is how many days history is kept now; 0 when it is kept
	// while a camera keeps event-only video until the disk is full.
	KeptDays             int `json:"kept_days"`
	DefaultRetentionDays int `json:"default_retention_days"`
	MinRetentionDays     int `json:"min_retention_days"`
	MaxRetentionDays     int `json:"max_retention_days"`
	// SiteLogs says the site logs' system events are part of event
	// history (servers after 0.21), so apps can say they go with it.
	SiteLogs bool `json:"site_logs"`
}

func (s *Server) historyView(r *http.Request, h store.HistorySettings) (historySettingsView, error) {
	cams, err := s.Store.Cameras(r.Context())
	if err != nil {
		return historySettingsView{}, err
	}
	video := 0
	if s.Media != nil {
		video = s.Media.Settings().RetentionDays
	}
	return historySettingsView{HistorySettings: h, KeptDays: h.Days(video, cams), DefaultRetentionDays: store.DefaultHistoryDays,
		MinRetentionDays: store.MinHistoryDays, MaxRetentionDays: store.MaxHistoryDays, SiteLogs: true}, nil
}

// getHistorySettings returns how long event history is kept, how many days
// that is now, and the default and the shortest and longest allowed.
func (s *Server) getHistorySettings(w http.ResponseWriter, r *http.Request) {
	set, err := s.Store.HistorySettings(r.Context())
	if err == nil {
		var v historySettingsView
		if v, err = s.historyView(r, set); err == nil {
			writeJSON(w, http.StatusOK, v)
			return
		}
	}
	s.internalError(w, "read history settings", err)
}

// putHistorySettings changes how long event history is kept. Keeping it
// for a set time where it followed the video, or for less time, needs the
// admin's password again, unless they signed in moments ago, as older
// history is deleted at the next daily prune.
func (s *Server) putHistorySettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		RetentionDays *int   `json:"retention_days"`
		Password      string `json:"password"`
		Code          string `json:"code"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	if req.RetentionDays == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "retention_days is needed"})
		return
	}
	set := store.HistorySettings{RetentionDays: *req.RetentionDays}
	if err := set.Check(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	old, err := s.Store.HistorySettings(r.Context())
	if err != nil {
		s.internalError(w, "read history settings", err)
		return
	}
	if keepsLess(set.RetentionDays, old.RetentionDays) && !s.confirmIdentity(w, r, req.Password, req.Code, "keep event history, site log entries included, for less time") {
		return
	}
	if err := s.Store.SetHistorySettings(r.Context(), set); err != nil {
		s.internalError(w, "save history settings", err)
		return
	}
	words := func(days int) string {
		if days == 0 {
			return "as long as video"
		}
		return fmt.Sprintf("%d days", days)
	}
	s.audit(r, "", "settings.history", fmt.Sprintf("keep event history %s, was %s", words(set.RetentionDays), words(old.RetentionDays)))
	s.publish(HistorySettingsChanged, 0, map[string]any{"retention_days": set.RetentionDays})
	v, err := s.historyView(r, set)
	if err != nil {
		s.internalError(w, "read history settings", err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}
