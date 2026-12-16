// Adapted from MediaMTX v1.22.1 (MIT licence, Copyright (c) 2019 aler9). See LICENSE.mediamtx.
// Source: internal/auth/credentials.go, internal/auth/log_and_delay_error.go
// and Server.doAuth in internal/playback/server.go.
//
// Changes: the decision is the Authorizer's, a hook the Amax server
// supplies; there is no trusted-proxy handling (Amax sets none), so the IP
// is the connection's remote address.

package recordings

import (
	"context"
	"crypto/rand"
	"errors"
	"math/big"
	"net"
	"net/http"
	"strings"
	"time"
)

// Credentials as MediaMTX reads them from the Authorization header.
type Credentials struct{ User, Pass, Token string }

// AuthRequest mirrors the request MediaMTX sends to an HTTP auth endpoint.
type AuthRequest struct {
	Action      string // always "playback"
	Path        string // already passed the path name rules
	Query       string // raw query string
	IP          net.IP // remote address of the connection
	Credentials Credentials
}

// Authorizer allows a request (nil) or refuses it (any error: 401).
type Authorizer func(ctx context.Context, req AuthRequest) error

// credentialsFromHTTP is MediaMTX's Credentials.FromHTTP, unchanged.
func credentialsFromHTTP(h *http.Request) Credentials {
	var c Credentials

	for _, auth := range h.Header["Authorization"] {
		if strings.HasPrefix(auth, "Bearer ") {
			// user:pass in Authorization Bearer
			if parts := strings.SplitN(auth[len("Bearer "):], ":", 2); len(parts) == 2 {
				c.User = parts[0]
				c.Pass = parts[1]
				return c
			}

			// JWT in Authorization Bearer
			c.Token = auth[len("Bearer "):]
			return c
		}
	}

	// user:pass in Authorization Basic
	c.User, c.Pass, _ = h.BasicAuth()
	return c
}

const (
	minAuthPause = 0 * time.Second
	maxAuthPause = 4 * time.Second
)

// randomAuthDelay is the pause of MediaMTX's LogAndDelayError: random
// between 0 and 4 seconds, to slow down password guessing.
func randomAuthDelay() time.Duration {
	n, err := rand.Int(rand.Reader, big.NewInt(int64(maxAuthPause-minAuthPause)))
	if err != nil {
		return maxAuthPause
	}
	return minAuthPause + time.Duration(n.Int64())
}

var errAuthentication = errors.New("authentication error")

// doAuth asks the Authorizer. With no Authorizer every request is refused.
// A refused request without credentials is asked for them at once; one
// with credentials is logged and answered after a random pause.
func (s *Server) doAuth(w http.ResponseWriter, r *http.Request, pathName string) bool {
	creds := credentialsFromHTTP(r)

	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}

	req := AuthRequest{
		Action:      "playback",
		Path:        pathName,
		Query:       r.URL.RawQuery,
		IP:          net.ParseIP(host),
		Credentials: creds,
	}

	authErr := errors.New("no authoriser is set")
	if s.authorize != nil {
		authErr = s.authorize(r.Context(), req)
	}
	if authErr == nil {
		return true
	}

	if creds.User == "" && creds.Pass == "" && creds.Token == "" {
		w.Header().Set("WWW-Authenticate", `Basic realm="mediamtx"`)
		writeJSON(w, http.StatusUnauthorized, &apiError{Status: "error", Error: errAuthentication.Error()})
		return false
	}

	s.log.Warn("Recorded video request refused", "remote", r.RemoteAddr, "path", pathName, "error", authErr)

	if d := s.authDelay(); d > 0 {
		t := time.NewTimer(d)
		select {
		case <-t.C:
		case <-r.Context().Done():
			t.Stop()
		}
	}

	writeJSON(w, http.StatusUnauthorized, &apiError{Status: "error", Error: errAuthentication.Error()})
	return false
}
