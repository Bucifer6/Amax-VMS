package relay

import (
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
)

//go:embed admin
var adminFiles embed.FS

// serveEnrol lets a server ask to use the relay without the join key. It
// presents its certificate, which names its site, and may bring a one-time
// enrolment code; without one it waits for the owner to approve it.
func (r *Relay) serveEnrol(w http.ResponseWriter, req *http.Request) {
	if req.TLS == nil || len(req.TLS.PeerCertificates) == 0 {
		http.Error(w, "present the server's certificate", http.StatusUnauthorized)
		return
	}
	if r.limiter().tooMany(remoteIP(req.RemoteAddr)) {
		http.Error(w, "too many requests; try again in a minute", http.StatusTooManyRequests)
		return
	}
	id := SiteID(req.TLS.PeerCertificates[0].Raw)
	var body struct {
		Name string `json:"name"`
		Code string `json:"code"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, req.Body, 4<<10)).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		http.Error(w, "invalid JSON body", http.StatusBadRequest)
		return
	}
	if r.JoinKey == "" {
		// An open relay lets everyone on.
		writeJSON(w, http.StatusOK, map[string]any{"approved": true, "site_id": id})
		return
	}
	if r.Sites == nil {
		http.Error(w, "this relay takes servers with its join key only", http.StatusForbidden)
		return
	}
	approved, err := r.Sites.Enrol(id, body.Name, remoteIP(req.RemoteAddr), body.Code)
	if errors.Is(err, ErrBadCode) {
		r.log().Info("relay: wrong enrolment code", "site", id, "from", req.RemoteAddr)
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	if approved {
		if body.Code != "" {
			r.log().Info("relay: server joined with an enrolment code", "site", id, "name", cleanName(body.Name))
		}
		writeJSON(w, http.StatusOK, map[string]any{"approved": true, "site_id": id})
		return
	}
	r.log().Info("relay: server waiting for approval", "site", id, "name", cleanName(body.Name), "from", req.RemoteAddr)
	writeJSON(w, http.StatusAccepted, map[string]any{"approved": false, "site_id": id, "match": MatchCode(id)})
}

func (r *Relay) adminRoutes(mux *http.ServeMux) {
	page := func(name, typ string) http.HandlerFunc {
		return func(w http.ResponseWriter, req *http.Request) {
			if r.AdminKey == "" {
				http.NotFound(w, req)
				return
			}
			b, err := adminFiles.ReadFile("admin/" + name)
			if err != nil {
				http.NotFound(w, req)
				return
			}
			h := w.Header()
			h.Set("Content-Type", typ)
			h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
			h.Set("X-Content-Type-Options", "nosniff")
			h.Set("Referrer-Policy", "no-referrer")
			h.Set("Cache-Control", "no-store")
			w.Write(b)
		}
	}
	mux.HandleFunc("GET /admin", page("index.html", "text/html; charset=utf-8"))
	mux.HandleFunc("GET /admin/", page("index.html", "text/html; charset=utf-8"))
	mux.HandleFunc("GET /admin/app.js", page("app.js", "text/javascript; charset=utf-8"))
	mux.HandleFunc("GET /admin/app.css", page("app.css", "text/css; charset=utf-8"))
	mux.HandleFunc("GET /admin/api/sites", r.admin(func(w http.ResponseWriter, _ *http.Request) {
		l := r.Sites.List()
		r.mu.Lock()
		online := map[string]int{}
		for id, s := range r.sites {
			online[id] = len(s.idle)
		}
		r.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"approved": l.Approved, "pending": l.Pending, "codes": l.Codes, "online": online})
	}))
	mux.HandleFunc("POST /admin/api/sites/{id}/approve", r.admin(func(w http.ResponseWriter, req *http.Request) {
		id := req.PathValue("id")
		if err := r.Sites.Approve(id); err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		r.log().Info("relay: server approved", "site", id)
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("DELETE /admin/api/sites/{id}", r.admin(func(w http.ResponseWriter, req *http.Request) {
		id := req.PathValue("id")
		if err := r.Sites.Remove(id); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		r.drop(id)
		r.log().Info("relay: server removed", "site", id)
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("POST /admin/api/codes", r.admin(func(w http.ResponseWriter, req *http.Request) {
		var body struct {
			Note string `json:"note"`
		}
		json.NewDecoder(http.MaxBytesReader(w, req.Body, 4<<10)).Decode(&body)
		code, exp, err := r.Sites.NewCode(body.Note)
		if err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"code": code, "expires": exp})
	}))
}

// admin guards an admin API route with the admin key.
func (r *Relay) admin(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		if r.AdminKey == "" || r.Sites == nil {
			http.NotFound(w, req)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		key, _ := strings.CutPrefix(req.Header.Get("Authorization"), "Bearer ")
		if subtle.ConstantTimeCompare([]byte(strings.TrimSpace(key)), []byte(r.AdminKey)) != 1 {
			if r.limiter().tooMany(remoteIP(req.RemoteAddr)) {
				http.Error(w, "too many tries; wait a minute", http.StatusTooManyRequests)
				return
			}
			http.Error(w, "wrong admin key", http.StatusUnauthorized)
			return
		}
		h(w, req)
	}
}

// drop closes a site's waiting connections, so a removed server is off at
// once rather than when it next reconnects.
func (r *Relay) drop(id string) {
	r.mu.Lock()
	var idle []*idleConn
	if s := r.sites[id]; s != nil {
		idle, s.idle = s.idle, nil
		r.forget(id)
	}
	r.mu.Unlock()
	for _, ic := range idle {
		ic.mu.Lock()
		ic.dead = true
		ic.conn.Close()
		ic.mu.Unlock()
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
