package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/media"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// First-run setup: a new server has no user accounts. The app asks
// GET /api/v1/setup, and if setup is needed, creates the first admin
// account and picks the recordings disk with POST /api/v1/setup. An app
// on the server computer itself needs nothing else; one on another
// computer also needs the setup code, which the server shows on its own
// screen (Admin Tool, install output, "amaxvms setup-code"), so nobody
// else on the network can claim a new server. Once an account exists
// both endpoints refuse, and sign-in is by username and password only.

// SetupInfo is what the app shows on the first-run setup screen.
type SetupInfo struct {
	// Needed is true until the first account exists.
	Needed bool `json:"needed"`
	// ThisComputer is true when the app runs on the server computer, so
	// no setup code is needed.
	ThisComputer bool   `json:"this_computer"`
	Host         string `json:"host,omitempty"`
	Version      string `json:"version,omitempty"`
	// Volumes are the disks the recordings can go on.
	Volumes []media.Volume `json:"volumes,omitempty"`
	// Recordings is the folder recordings go in now; empty means the data
	// directory.
	Recordings string `json:"recordings,omitempty"`
	// RecordingsFixed is true when the service was installed with a
	// recordings folder, which setup can't change.
	RecordingsFixed bool `json:"recordings_fixed,omitempty"`
}

// fromThisComputer reports whether a request came from the server
// computer itself. Requests through the relay never do (their address is
// never loopback). Nor do requests a reverse proxy on this computer
// passes on, which say so in a forwarding header: for them the loopback
// address is the proxy's, and the person may be anywhere.
func fromThisComputer(r *http.Request) bool {
	ip := net.ParseIP(clientIP(r))
	if ip == nil || !ip.IsLoopback() {
		return false
	}
	for _, h := range []string{"Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Real-Ip", "Via"} {
		if r.Header.Get(h) != "" {
			return false
		}
	}
	return true
}

func (s *Server) setupNeeded(ctx context.Context) (bool, error) {
	has, err := s.Store.HasUsers(ctx)
	return !has, err
}

// setupInfo answers GET /api/v1/setup, without signing in: whether the
// server still needs its first admin account and, while it does, the
// computer's name, the version and where recordings can go.
func (s *Server) setupInfo(w http.ResponseWriter, r *http.Request) {
	needed, err := s.setupNeeded(r.Context())
	if err != nil {
		s.internalError(w, "setup", err)
		return
	}
	info := SetupInfo{Needed: needed, ThisComputer: fromThisComputer(r)}
	if needed {
		info.Host, _ = os.Hostname()
		info.Version = Version
		info.Recordings, info.RecordingsFixed = s.RecordingsDir, s.RecordingsFixed
		if s.Volumes != nil {
			info.Volumes = s.Volumes()
		}
	}
	writeJSON(w, http.StatusOK, info)
}

// runSetup makes the first admin account and signs it in. From another
// computer it needs the setup code shown on the server computer. It can also
// choose the recordings folder; the server then restarts, where it can, to
// record there.
func (s *Server) runSetup(w http.ResponseWriter, r *http.Request) {
	check := s.beginCheck(w, r, "", "too many wrong setup codes; try again in 15 minutes")
	if check == nil {
		return
	}
	defer check.done()
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		// Code is the setup code, needed from another computer.
		Code string `json:"code"`
		// Recordings is the folder for recordings; empty keeps them in the
		// data directory.
		Recordings string `json:"recordings"`
		// Device is the computer's name, for the list of who is signed in.
		Device string `json:"device"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	if !fromThisComputer(r) {
		code := normalizeCode(req.Code)
		if s.SetupCode == "" || code == "" || subtle.ConstantTimeCompare([]byte(code), []byte(normalizeCode(s.SetupCode))) != 1 {
			if code != "" {
				check.failed()
			}
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "enter the setup code shown on the server computer", "code_needed": true})
			return
		}
	}
	// One setup at a time, so two apps can't both make the first admin.
	s.setupMu.Lock()
	defer s.setupMu.Unlock()
	needed, err := s.setupNeeded(r.Context())
	if err != nil {
		s.internalError(w, "setup", err)
		return
	}
	if !needed {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "this server is already set up; sign in instead"})
		return
	}
	// The account is checked before the recordings folder is saved, so a
	// refused setup changes nothing.
	if err := store.CheckNewUser(req.Username, req.Password); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	rec := strings.TrimSpace(req.Recordings)
	restart := false
	if !s.RecordingsFixed && rec != s.RecordingsDir {
		if s.ChooseRecordings == nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "this server's recordings folder can't be changed here"})
			return
		}
		if err := s.ChooseRecordings(rec); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		restart = s.Restart != nil
	}
	u, err := s.Store.AddUser(r.Context(), req.Username, req.Password, store.RoleAdmin)
	if !s.userError(w, err) {
		return
	}
	from := s.sessionFrom(r, req.Device)
	token, u, exp, err := s.Store.NewSessionFrom(r.Context(), u.ID, from)
	if err != nil {
		s.internalError(w, "setup", err)
		return
	}
	s.sessionStarted(r.Context(), u, token, from)
	s.audit(r, u.Username, "setup", "first admin account"+map[bool]string{true: ", recordings in " + rec, false: ""}[rec != "" && rec != s.RecordingsDir])
	if s.SetupDone != nil {
		s.SetupDone()
	}
	writeJSON(w, http.StatusCreated, map[string]any{"token": token, "expires_at": exp, "user": u, "restarting": restart})
	if restart {
		// The recorder picks up the new folder when the server starts again.
		go func() {
			time.Sleep(time.Second)
			s.Restart()
		}()
	}
}

// normalizeCode drops spaces and dashes and ignores case, so a code can
// be typed as shown or not.
func normalizeCode(c string) string {
	c = strings.ToUpper(c)
	return strings.Map(func(r rune) rune {
		if r == ' ' || r == '-' {
			return -1
		}
		return r
	}, c)
}
