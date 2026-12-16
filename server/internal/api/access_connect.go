package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/Bucifer6/amax-vms/server/internal/accessctl"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// AccessRunner keeps the server connected to access control systems that
// it reaches with an integration user.
type AccessRunner interface {
	Reload()
	Status() map[int64]accessctl.Status
	Open(ctx context.Context, systemID int64, door string) error
	Test(ctx context.Context, sys store.AccessSystem) (string, []store.SystemDoor, error)
}

type accessSystemView struct {
	store.AccessSystem
	Status *accessctl.Status `json:"status,omitempty"`
}

func (s *Server) reloadAccess() {
	if s.Access != nil {
		s.Access.Reload()
	}
}

// accessRequest is what an admin sends to add, change or test a system.
type accessRequest struct {
	// ID, when testing a saved system, lets a blank password mean the
	// saved one.
	ID       int64   `json:"id"`
	Name     *string `json:"name"`
	Kind     string  `json:"kind"`
	Address  *string `json:"address"`
	Username *string `json:"username"`
	Password *string `json:"password"`
	ClientID *string `json:"client_id"`
	Disabled *bool   `json:"disabled"`
	// SilentMinutes is how often a system that sends its events must
	// send something; 0 for no check.
	SilentMinutes *int `json:"silent_minutes"`
	// TrustNewCertificate forgets the pinned certificate.
	TrustNewCertificate bool `json:"trust_new_certificate"`
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// addConnectedSystem adds a system the server connects to with an
// integration user.
func (s *Server) addConnectedSystem(w http.ResponseWriter, r *http.Request, req accessRequest) {
	if req.SilentMinutes != nil && s.doorError(w, "add access system", store.CheckAccessSilentMinutes(req.Kind, *req.SilentMinutes)) {
		return
	}
	sys, err := s.Store.AddConnectedAccessSystem(r.Context(), deref(req.Name), store.AccessConnection{
		Kind: req.Kind, Address: deref(req.Address), Username: deref(req.Username), Password: req.Password, ClientID: deref(req.ClientID),
	})
	if s.doorError(w, "add access system", err) {
		return
	}
	s.audit(r, "", "access.system.add", fmt.Sprintf("system %d %q %s %s", sys.ID, sys.Name, sys.Kind, sys.Address))
	s.reloadAccess()
	writeJSON(w, http.StatusCreated, sys)
}

// updateAccessSystem changes a system: its name, whether it is on, how
// often it must send something, and for a connected system how it is
// reached. A new address needs the password again.
func (s *Server) updateAccessSystem(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req accessRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	cur, err := s.Store.AccessSystem(r.Context(), id)
	if s.doorError(w, "update access system", err) {
		return
	}
	u := store.AccessSystemUpdate{Name: req.Name, Disabled: req.Disabled, SilentMinutes: req.SilentMinutes, ResetCertificate: req.TrustNewCertificate}
	if req.Address != nil || req.Username != nil || req.Password != nil || req.ClientID != nil {
		c := store.AccessConnection{Kind: req.Kind, Address: cur.Address, Username: cur.Username, ClientID: cur.ClientID, Password: req.Password}
		if req.Address != nil {
			c.Address = *req.Address
		}
		if req.Username != nil {
			c.Username = *req.Username
		}
		if req.ClientID != nil {
			c.ClientID = *req.ClientID
		}
		u.Connection = &c
	}
	sys, err := s.Store.UpdateAccessSystem(r.Context(), id, u)
	if s.doorError(w, "update access system", err) {
		return
	}
	note := fmt.Sprintf("system %d %q", sys.ID, sys.Name)
	if u.Connection != nil {
		note += " address=" + sys.Address + " user=" + sys.Username
		if req.Password != nil && *req.Password != "" {
			note += " password changed"
		}
	}
	if req.Disabled != nil {
		note += fmt.Sprintf(" disabled=%v", sys.Disabled)
	}
	if req.SilentMinutes != nil {
		note += fmt.Sprintf(" silent_minutes=%d", sys.SilentMinutes)
	}
	if req.TrustNewCertificate {
		note += " trust new certificate"
	}
	s.audit(r, "", "access.system.update", note)
	s.reloadAccess()
	writeJSON(w, http.StatusOK, s.accessView(sys))
}

// testAccessSystem connects to a system once, without saving, and says
// what it found: the admin checks the address and user before saving.
func (s *Server) testAccessSystem(w http.ResponseWriter, r *http.Request) {
	var req accessRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	if s.Access == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "this server does not connect to access systems"})
		return
	}
	sys := store.AccessSystem{Name: deref(req.Name), Kind: req.Kind, Username: strings.TrimSpace(deref(req.Username)),
		Password: deref(req.Password), ClientID: strings.TrimSpace(deref(req.ClientID))}
	savedAddress := ""
	if req.ID > 0 {
		list, err := s.Store.ConnectedAccessSystems(r.Context())
		if err != nil {
			s.internalError(w, "test access system", err)
			return
		}
		found := false
		for _, a := range list {
			if a.ID == req.ID {
				found, savedAddress = true, a.Address
				if sys.Password == "" {
					sys.Password = a.Password
				}
				if sys.Kind == "" {
					sys.Kind = a.Kind
				}
				if req.Address == nil {
					sys.Address = a.Address
				}
				if req.Username == nil {
					sys.Username = a.Username
				}
				if req.ClientID == nil {
					sys.ClientID = a.ClientID
				}
				// Keep the pin unless the address changes.
				if req.Address == nil || !req.TrustNewCertificate {
					sys.Fingerprint = a.Fingerprint
				}
			}
		}
		if !found {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
			return
		}
	}
	if req.Address != nil {
		addr, err := store.CleanAccessAddress(*req.Address)
		if s.doorError(w, "test access system", err) {
			return
		}
		if savedAddress != "" && addr != savedAddress {
			// The saved password is only ever sent to the address it was
			// entered for: a test against another one needs it again.
			if req.Password == nil || *req.Password == "" {
				s.audit(r, "", "access.system.test.refused", fmt.Sprintf("system %d saved password not sent to %s", req.ID, addr))
				s.doorError(w, "test access system", store.ErrPasswordForNewAddress)
				return
			}
			sys.Fingerprint = ""
		}
		sys.Address = addr
	}
	if sys.Kind == "" || sys.Kind == store.AccessPush || sys.Address == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "choose the kind of system and enter its address"})
		return
	}
	info, doors, err := s.Access.Test(r.Context(), sys)
	if err != nil {
		s.audit(r, "", "access.system.test.failed", fmt.Sprintf("%s %s", sys.Kind, sys.Address))
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	type doorView struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		CanOpen bool   `json:"can_open"`
	}
	out := make([]doorView, 0, len(doors))
	for _, d := range doors {
		out = append(out, doorView{ID: d.ExternalID, Name: d.Name, CanOpen: d.Controlled})
	}
	writeJSON(w, http.StatusOK, map[string]any{"info": info, "doors": out})
}

func (s *Server) accessView(a store.AccessSystem) accessSystemView {
	v := accessSystemView{AccessSystem: a}
	if s.Access != nil && a.Connected() {
		if st, ok := s.Access.Status()[a.ID]; ok {
			v.Status = &st
		} else if a.Disabled {
			v.Status = &accessctl.Status{Error: "turned off"}
		}
	}
	return v
}

// AccessSink is what the access manager reports to.
type AccessSink struct{ s *Server }

// AccessSink returns the server's sink for connected access systems.
func (s *Server) AccessSink() AccessSink { return AccessSink{s} }

// Access system connection events, for the site logs. Admins' apps get
// them live too.
const (
	AccessSystemConnected    = "access_system.connected"
	AccessSystemDisconnected = "access_system.disconnected"
)

// Connected announces that the server connected to a system, with what
// the system says it is.
func (a AccessSink) Connected(sys store.AccessSystem, info string) {
	a.s.publish(AccessSystemConnected, 0, map[string]any{"access_system_id": sys.ID, "name": sys.Name, "info": info})
}

// Disconnected announces that the server lost a system, or could not
// connect to it at first, and why.
func (a AccessSink) Disconnected(sys store.AccessSystem, err error) {
	a.s.publish(AccessSystemDisconnected, 0, map[string]any{"access_system_id": sys.ID, "name": sys.Name, "error": err.Error()})
}

var _ accessctl.ConnectionSink = AccessSink{}

// SyncDoors saves a system's doors. A new door is linked to the cameras
// at the system's own address, such as a 2N intercom's camera.
func (a AccessSink) SyncDoors(ctx context.Context, sys store.AccessSystem, doors []store.SystemDoor) error {
	added, err := a.s.Store.SyncSystemDoors(ctx, sys.ID, doors)
	if err != nil || len(added) == 0 {
		return err
	}
	host := hostOf(sys.Address)
	cams, err := a.s.Store.Cameras(ctx)
	if err != nil {
		return err
	}
	var linked []int64
	for _, c := range cams {
		if host != "" && hostOf(c.DeviceURL) == host {
			linked = append(linked, c.ID)
		}
	}
	for _, d := range added {
		a.s.Log.Info("access system: new door", "system", sys.ID, "door", d.ID, "name", d.Name)
		if len(linked) > 0 && len(d.Cameras) == 0 {
			if _, err := a.s.Store.UpdateDoor(ctx, d.ID, store.DoorUpdate{SetCameras: true, Cameras: linked}); err != nil {
				return err
			}
		}
	}
	return nil
}

func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

// DoorEvent records an event a connected system reported.
func (a AccessSink) DoorEvent(ctx context.Context, systemID int64, e accessctl.Event) {
	d, err := a.s.Store.SystemDoorByExternal(ctx, systemID, e.Door)
	if errors.Is(err, store.ErrNotFound) {
		a.s.Log.Debug("access system: event for an unknown door", "system", systemID, "door", e.Door)
		return
	}
	if err != nil {
		a.s.Log.Warn("access system: event", "system", systemID, "err", err)
		return
	}
	ev := store.DoorEvent{DoorID: d.ID, Kind: e.Kind, Person: truncate(e.Person, 200), Credential: truncate(e.Credential, 200), At: e.At}
	if err := a.s.recordDoorEvent(ctx, d, &ev); err != nil {
		a.s.Log.Warn("access system: event", "system", systemID, "err", err)
	}
}

func truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	r := []rune(s)
	for len(string(r)) > n {
		r = r[:len(r)-1]
	}
	return string(r)
}
