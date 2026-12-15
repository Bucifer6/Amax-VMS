package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/Bucifer6/amax-vms/server/internal/relay"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// RemoteAccess links the server to a relay, so apps can reach it from
// outside its site.
type RemoteAccess interface {
	Apply(address, joinKey string)
	Status() relay.Status
}

// ApplyRemote connects to the saved relay, if any, and tells the media
// server the relay's STUN address for peer-to-peer video. Call it at start.
func (s *Server) ApplyRemote(ctx context.Context) error {
	if s.Remote == nil {
		return nil
	}
	set, err := s.Store.Relay(ctx)
	if err != nil {
		return err
	}
	s.Remote.Apply(set.Address, set.JoinKey)
	if s.Media != nil {
		s.Media.SetICEServers(relay.ICEServers(set.Address))
		s.syncMedia(ctx)
	}
	return nil
}

func (s *Server) remoteView(ctx context.Context) (map[string]any, error) {
	set, err := s.Store.Relay(ctx)
	if err != nil {
		return nil, err
	}
	st := s.Remote.Status()
	view := map[string]any{
		"address":      set.Address,
		"join_key_set": set.JoinKeySet,
		"site_id":      st.SiteID,
		"status":       st,
	}
	if set.Address != "" && st.SiteID != "" {
		// What people type into the app to connect from anywhere.
		view["app_address"] = set.Address + "/" + st.SiteID
	}
	return view, nil
}

// getRemote returns the remote access settings and how the link to the relay
// is doing.
func (s *Server) getRemote(w http.ResponseWriter, r *http.Request) {
	if s.Remote == nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "remote access is not available on this server"})
		return
	}
	view, err := s.remoteView(r.Context())
	if err != nil {
		s.internalError(w, "read remote access settings", err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

// putRemote saves the relay's address and join key and connects with them;
// an empty address turns remote access off. Another relay needs the join
// key again.
func (s *Server) putRemote(w http.ResponseWriter, r *http.Request) {
	if s.Remote == nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "remote access is not available on this server"})
		return
	}
	var req struct {
		Address string `json:"address"`
		JoinKey string `json:"join_key"`
		// ClearJoinKey removes the saved key; an empty key otherwise keeps it.
		ClearJoinKey bool `json:"clear_join_key"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	if req.Address != "" {
		if _, err := relay.Address(req.Address); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": store.ErrBadRelay.Error()})
			return
		}
	}
	set, err := s.Store.SetRelay(r.Context(), store.RelaySettings{Address: req.Address, JoinKey: req.JoinKey}, req.ClearJoinKey)
	if errors.Is(err, store.ErrJoinKeyAgain) {
		s.audit(r, "", "remote.update.refused", "saved join key not sent to "+strings.TrimSpace(req.Address))
	}
	if errors.Is(err, store.ErrBadRelay) || errors.Is(err, store.ErrJoinKeyAgain) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err != nil {
		s.internalError(w, "save remote access settings", err)
		return
	}
	what := "off"
	if set.Address != "" {
		what = set.Address
	}
	s.audit(r, "", "remote.update", what)
	if err := s.ApplyRemote(r.Context()); err != nil {
		s.internalError(w, "apply remote access settings", err)
		return
	}
	view, err := s.remoteView(r.Context())
	if err != nil {
		s.internalError(w, "read remote access settings", err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}
