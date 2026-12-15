package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// Which events each operator sees: their own choices, kept on the server
// so they follow them to every device, and admin defaults per role.

// myEventPrefs returns the events the user is told about, where that choice
// comes from, and their role's default.
func (s *Server) myEventPrefs(w http.ResponseWriter, r *http.Request) {
	p := who(r)
	if p.UserID == 0 {
		prefs, from, err := s.Store.RoleEventPrefs(r.Context(), p.Role)
		if err != nil {
			s.internalError(w, "read event preferences", err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"prefs": prefs, "source": from, "role_default": prefs})
		return
	}
	prefs, from, err := s.Store.EventPrefsFor(r.Context(), p.UserID, p.Role)
	if err != nil {
		s.internalError(w, "read event preferences", err)
		return
	}
	def, _, err := s.Store.RoleEventPrefs(r.Context(), p.Role)
	if err != nil {
		s.internalError(w, "read event preferences", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"prefs": prefs, "source": from, "role_default": def})
}

// setMyEventPrefs saves the user's own choice of the events they are told
// about.
func (s *Server) setMyEventPrefs(w http.ResponseWriter, r *http.Request) {
	p := who(r)
	if p.UserID == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "sign in as a user to save your own choices"})
		return
	}
	var prefs store.EventPrefs
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&prefs); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	if err := prefs.Validate(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	saved, err := s.Store.SetEventPrefs(r.Context(), p.UserID, prefs)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "user not found"})
		return
	}
	if err != nil {
		s.internalError(w, "save event preferences", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"prefs": saved, "source": store.PrefsMine})
}

// clearMyEventPrefs drops the user's own choice of events, so their role's
// default applies again.
func (s *Server) clearMyEventPrefs(w http.ResponseWriter, r *http.Request) {
	p := who(r)
	if p.UserID != 0 {
		if err := s.Store.ClearEventPrefs(r.Context(), p.UserID); err != nil {
			s.internalError(w, "reset event preferences", err)
			return
		}
	}
	prefs, from, err := s.Store.RoleEventPrefs(r.Context(), p.Role)
	if err != nil {
		s.internalError(w, "read event preferences", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"prefs": prefs, "source": from, "role_default": prefs})
}

// eventDefaults lists the default for every role, filling in the
// built-in default where an admin has set none.
func (s *Server) eventDefaults(w http.ResponseWriter, r *http.Request) {
	m, err := s.Store.EventDefaults(r.Context())
	if err != nil {
		s.internalError(w, "read event defaults", err)
		return
	}
	roles := map[store.Role]any{}
	for _, role := range []store.Role{store.RoleViewer, store.RoleOperator, store.RoleAdmin} {
		p, set := m[role]
		if !set {
			p = store.DefaultEventPrefs()
		}
		roles[role] = map[string]any{"prefs": p, "custom": set}
	}
	writeJSON(w, http.StatusOK, map[string]any{"roles": roles, "built_in": store.DefaultEventPrefs()})
}

// setEventDefaults saves each role's default choice of events. With
// reset_users it also drops users' own choices, so the defaults apply to
// everyone.
func (s *Server) setEventDefaults(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Roles      map[store.Role]store.EventPrefs `json:"roles"`
		ResetUsers bool                            `json:"reset_users"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	if req.Roles == nil {
		req.Roles = map[store.Role]store.EventPrefs{}
	}
	if err := s.Store.SetEventDefaults(r.Context(), req.Roles, req.ResetUsers); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	var roles []string
	for role := range req.Roles {
		roles = append(roles, string(role))
	}
	sort.Strings(roles)
	target := strings.Join(roles, ", ")
	if req.ResetUsers {
		target += " (users reset)"
	}
	s.audit(r, "", "settings.event_defaults", target)
	s.eventDefaults(w, r)
}
