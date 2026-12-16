package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// Who is signed in now (Settings > Users > Signed in now): each session
// with what signed in, from where, and the live video it has open, and
// a way to sign some or all of them out.

// Session events, for admins and webhooks.
const (
	// SessionStarted is someone signing in.
	SessionStarted = "session.started"
	// SessionEnded is a session ending because its user signed out or
	// someone ended it. Sessions that run out of time, or end with a new
	// password or a user who may no longer sign in, have none.
	SessionEnded = "session.ended"
)

// ClientHeader is the header an app names itself in when it signs in,
// such as "Amax app 0.22; Windows". A sign-in without it is recorded as
// OlderApp when it comes from an app before v0.22, and as "API"
// otherwise, such as a script.
const ClientHeader = "X-Amax-Client"

// OlderApp is the client recorded for an Amax app from before v0.22,
// which signs in without ClientHeader. The app shows it as "App (older
// version)".
const OlderApp = "Amax app (older)"

// sessionFrom is where a sign-in by r comes from; device is the
// computer's name the request gave.
func (s *Server) sessionFrom(r *http.Request, device string) store.SessionFrom {
	f := store.SessionFrom{IP: clientIP(r), Client: r.Header.Get(ClientHeader), Device: device}.Clean()
	if f.Client == "" {
		// Apps up to v0.21 send no header, but sign in with Dart's own
		// HTTP client, which names itself "Dart/3.5 (dart:io)". A site
		// often upgrades the server before its apps, so those are not
		// shown as scripts.
		if strings.HasPrefix(r.UserAgent(), "Dart/") {
			f.Client = OlderApp
		} else {
			f.Client = "API"
		}
	}
	return f
}

// sessionStarted announces a sign-in as u with token.
func (s *Server) sessionStarted(ctx context.Context, u store.User, token string, from store.SessionFrom) {
	if s.Bus == nil {
		return
	}
	id := ""
	if _, ses, err := s.Store.SessionUser(ctx, token); err == nil {
		id = ses.ID
	}
	s.publish(SessionStarted, 0, map[string]any{"id": id, "user_id": u.ID, "user": u.Username, "role": u.Role,
		"client": from.Client, "device": from.Device, "ip": from.IP})
}

// sessionEnded announces that x ended, for reason ("signed_out" or
// "ended"), by the user named by.
func (s *Server) sessionEnded(x store.SignedIn, reason, by string) {
	s.publish(SessionEnded, 0, map[string]any{"id": x.ID, "user_id": x.UserID, "user": x.Username,
		"client": x.Client, "device": x.Device, "ip": x.IP, "reason": reason, "by": by})
}

func (s *Server) sessionsEnded(ended []store.SignedIn, reason, by string) {
	for _, x := range ended {
		s.sessionEnded(x, reason, by)
	}
}

// signedInRow is one session in GET /api/v1/sessions.
type signedInRow struct {
	store.SignedIn
	// LiveStreams is how many live video streams the session has open,
	// and Cameras the cameras they show.
	LiveStreams int     `json:"live_streams"`
	Cameras     []int64 `json:"cameras"`
	// This is the session the request was made with.
	This bool `json:"this"`
}

// listSessions answers GET /api/v1/sessions: everyone signed in now.
func (s *Server) listSessions(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.SignedInSessions(r.Context())
	if err != nil {
		s.internalError(w, "list sessions", err)
		return
	}
	watching := s.watching(r.Context())
	me := who(r).SessionID
	rows := make([]signedInRow, 0, len(list))
	for _, x := range list {
		row := signedInRow{SignedIn: x, Cameras: []int64{}, This: me != "" && x.ID == me}
		if v := watching[x.TokenHash]; v != nil {
			row.LiveStreams = v.streams
			row.Cameras = v.cameras
		}
		rows = append(rows, row)
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": rows})
}

// watch is the live video one session has open.
type watch struct {
	streams int
	cameras []int64
}

// watchingWait bounds asking the media server which streams are open.
const watchingWait = 3 * time.Second

// watching is the live video open now, by session token hash. Streams
// noted when they opened are checked against the media server's list,
// so ones that have closed don't count; when it can't be asked, the
// notes alone are used. A stream that opened moments ago counts even
// before the media server lists it.
func (s *Server) watching(ctx context.Context) map[string]*watch {
	s.video.mu.Lock()
	open := make(map[string]openVideo, len(s.video.open))
	for id, o := range s.video.open {
		open[id] = o
	}
	s.video.mu.Unlock()
	out := map[string]*watch{}
	if len(open) == 0 {
		return out
	}
	var present map[string]string // stream id -> path
	if s.Monitor != nil {
		c, cancel := context.WithTimeout(ctx, watchingWait)
		list, err := s.Monitor.Sessions(c)
		cancel()
		if err == nil {
			present = make(map[string]string, len(list))
			for _, ses := range list {
				present[ses.ID] = ses.Path
			}
		}
	}
	hashes := map[string]string{} // token -> hash
	seen := map[string]map[int64]bool{}
	now := time.Now()
	for id, o := range open {
		path := o.path
		if present != nil {
			p, ok := present[id]
			if !ok && now.Sub(o.at) > 10*time.Second {
				continue // closed
			}
			if p != "" {
				path = p
			}
		}
		h, ok := hashes[o.token]
		if !ok {
			h = store.TokenHash(o.token)
			hashes[o.token] = h
		}
		v := out[h]
		if v == nil {
			v = &watch{}
			out[h] = v
			seen[h] = map[int64]bool{}
		}
		v.streams++
		if m := mediaPathCamera.FindStringSubmatch(path); m != nil {
			if cam, err := strconv.ParseInt(m[1], 10, 64); err == nil && !seen[h][cam] {
				seen[h][cam] = true
				v.cameras = append(v.cameras, cam)
			}
		}
	}
	for _, v := range out {
		slices.Sort(v.cameras)
		if v.cameras == nil {
			v.cameras = []int64{}
		}
	}
	return out
}

// sessionIDPattern is a session's public id.
var sessionIDPattern = regexp.MustCompile(`^[0-9a-f]{24}$`)

// endOneSession answers DELETE /api/v1/sessions/{id}: signs one session
// out.
func (s *Server) endOneSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !sessionIDPattern.MatchString(id) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such session"})
		return
	}
	s.endSessions(w, r, []string{id}, false, true)
}

// endSessionList answers POST /api/v1/sessions/end with {"ids": [...]}
// or {"all_but_me": true}.
func (s *Server) endSessionList(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs      []string `json:"ids"`
		AllButMe bool     `json:"all_but_me"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	switch {
	case req.AllButMe && len(req.IDs) > 0:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "send ids or all_but_me, not both"})
		return
	case !req.AllButMe && len(req.IDs) == 0:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "say which sessions to end: ids, or all_but_me"})
		return
	case len(req.IDs) > store.MaxEndSessions:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("at most %d sessions at a time", store.MaxEndSessions)})
		return
	}
	for _, id := range req.IDs {
		if !sessionIDPattern.MatchString(id) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "a session id is 24 hex characters"})
			return
		}
	}
	s.endSessions(w, r, req.IDs, req.AllButMe, false)
}

// endSessions signs out the sessions ids, or with allBut everyone but
// the one the request was made with, after the admin's password, and
// closes their live video at once. one answers 404 when the session
// had already ended.
func (s *Server) endSessions(w http.ResponseWriter, r *http.Request, ids []string, allBut, one bool) {
	p := who(r)
	if !allBut && p.SessionID != "" && slices.Contains(ids, p.SessionID) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "that is your own session: sign out instead"})
		return
	}
	if !s.confirmTyped(w, r, "sign people out") {
		return
	}
	ended, err := s.Store.EndSessionsByID(r.Context(), ids, allBut, p.SessionID)
	if err != nil {
		s.internalError(w, "end sessions", err)
		return
	}
	if one && len(ended) == 0 {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "that session has already ended"})
		return
	}
	s.audit(r, "", "sessions.end", endedText(ended, allBut))
	s.sessionsEnded(ended, "ended", p.Name)
	s.closeRevokedVideoSoon()
	writeJSON(w, http.StatusOK, map[string]any{"ended": len(ended)})
}

// endedText says which sessions ended, for the audit log: each one when
// there are few, else the users.
func endedText(ended []store.SignedIn, allBut bool) string {
	var b strings.Builder
	if allBut {
		b.WriteString("everyone else: ")
	}
	if len(ended) == 1 {
		b.WriteString("1 session: ")
	} else {
		fmt.Fprintf(&b, "%d sessions", len(ended))
		if len(ended) > 0 {
			b.WriteString(": ")
		}
	}
	if len(ended) <= 3 {
		for i, x := range ended {
			if i > 0 {
				b.WriteString("; ")
			}
			b.WriteString(x.Username)
			if x.Device != "" {
				b.WriteString(" on " + x.Device)
			}
			var from []string
			for _, f := range []string{x.Client, x.IP} {
				if f != "" {
					from = append(from, f)
				}
			}
			if len(from) > 0 {
				b.WriteString(" (" + strings.Join(from, ", ") + ")")
			}
		}
		return b.String()
	}
	var names []string
	for _, x := range ended {
		if !slices.Contains(names, x.Username) {
			names = append(names, x.Username)
		}
	}
	const most = 10
	if len(names) > most {
		names = append(names[:most], fmt.Sprintf("and %d more", len(names)-most))
	}
	b.WriteString(strings.Join(names, ", "))
	return b.String()
}
