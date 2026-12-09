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

	"github.com/Bucifer6/amax-vms/server/internal/media"
	"github.com/Bucifer6/amax-vms/server/internal/onvif"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// Version is the server version reported by the health endpoint.
var Version = "dev"

// DiscoverFunc finds ONVIF devices; it is onvif.Discover in production.
type DiscoverFunc func(ctx context.Context, timeout time.Duration) ([]onvif.Device, error)

// ProbeFunc connects to a camera and reads its details and video profiles.
type ProbeFunc func(ctx context.Context, deviceURL, username, password string) (onvif.DeviceInfo, []onvif.Profile, error)

// Server holds the API's dependencies.
type Server struct {
	AdminToken string
	Discover   DiscoverFunc
	Probe      ProbeFunc
	Store      *store.Store
	// Media is nil when MediaMTX is not installed; cameras can still be added.
	Media *media.Manager
	Log   *slog.Logger
}

// ProbeCamera is the production ProbeFunc, using the ONVIF client.
func ProbeCamera(ctx context.Context, deviceURL, username, password string) (onvif.DeviceInfo, []onvif.Profile, error) {
	c := onvif.NewClient(deviceURL, username, password)
	if err := c.Connect(ctx); err != nil {
		return onvif.DeviceInfo{}, nil, err
	}
	info, err := c.DeviceInformation(ctx)
	if err != nil {
		return onvif.DeviceInfo{}, nil, err
	}
	profiles, err := c.Profiles(ctx)
	return info, profiles, err
}

// Handler returns the API's HTTP handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/health", s.health)
	mux.Handle("POST /api/v1/cameras/discover", s.requireAdmin(http.HandlerFunc(s.discover)))
	mux.Handle("GET /api/v1/cameras", s.requireAdmin(http.HandlerFunc(s.listCameras)))
	mux.Handle("POST /api/v1/cameras", s.requireAdmin(http.HandlerFunc(s.addCamera)))
	mux.Handle("GET /api/v1/cameras/{id}", s.requireAdmin(http.HandlerFunc(s.getCamera)))
	mux.Handle("DELETE /api/v1/cameras/{id}", s.requireAdmin(http.HandlerFunc(s.deleteCamera)))
	mux.Handle("GET /api/v1/media", s.requireAdmin(http.HandlerFunc(s.mediaInfo)))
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
