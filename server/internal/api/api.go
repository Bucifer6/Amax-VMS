// Package api serves the server's HTTPS REST API.
package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/onvif"
)

// Version is the server version reported by the health endpoint.
var Version = "dev"

// DiscoverFunc finds ONVIF devices; it is onvif.Discover in production.
type DiscoverFunc func(ctx context.Context, timeout time.Duration) ([]onvif.Device, error)

// Server holds the API's dependencies.
type Server struct {
	AdminToken string
	Discover   DiscoverFunc
	Log        *slog.Logger
}

// Handler returns the API's HTTP handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/health", s.health)
	mux.Handle("POST /api/v1/cameras/discover", s.requireAdmin(http.HandlerFunc(s.discover)))
	return securityHeaders(mux)
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "version": Version})
}

func (s *Server) discover(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	devices, err := s.Discover(ctx, 3*time.Second)
	if err != nil {
		s.Log.Error("camera discovery failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "discovery failed"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": devices})
}

// requireAdmin accepts only requests carrying "Authorization: Bearer <admin token>".
func (s *Server) requireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || s.AdminToken == "" ||
			subtle.ConstantTimeCompare([]byte(got), []byte(s.AdminToken)) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="amax-vms"`)
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Strict-Transport-Security", "max-age=31536000")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
