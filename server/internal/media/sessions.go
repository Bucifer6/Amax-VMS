package media

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// SessionKinds are MediaMTX's lists of viewers' open sessions: RTSPS,
// plain RTSP (off on this server), WebRTC and HLS.
var SessionKinds = []string{"rtspssessions", "rtspsessions", "webrtcsessions", "hlssessions"}

// Session is a viewer's open session on MediaMTX.
type Session struct {
	// Kind is the list it is in, one of SessionKinds.
	Kind string
	// ID is the session's id, as MediaMTX gave it when it asked whether
	// the viewer may watch.
	ID   string
	Path string
}

// errNoList means MediaMTX has no such list: that kind of server is off.
var errNoList = errors.New("no such list")

func (m *Monitor) client() *http.Client {
	if m.HTTP != nil {
		return m.HTTP
	}
	return &http.Client{Timeout: 5 * time.Second}
}

// Sessions lists the viewers' sessions open on MediaMTX. A kind of
// server that is off has none.
func (m *Monitor) Sessions(ctx context.Context) ([]Session, error) {
	client := m.client()
	var out []Session
	for _, kind := range SessionKinds {
		err := m.getAll(ctx, client, "/v3/"+kind+"/list", func(raw json.RawMessage) error {
			var page []struct {
				ID   string `json:"id"`
				Path string `json:"path"`
			}
			if err := json.Unmarshal(raw, &page); err != nil {
				return err
			}
			for _, it := range page {
				out = append(out, Session{Kind: kind, ID: it.ID, Path: it.Path})
			}
			return nil
		})
		if errors.Is(err, errNoList) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("list %s: %w", kind, err)
		}
	}
	return out, nil
}

// Kick closes a viewer's session. One already gone is not an error.
func (m *Monitor) Kick(ctx context.Context, s Session) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.APIURL+"/v3/"+url.PathEscape(s.Kind)+"/kick/"+url.PathEscape(s.ID), nil)
	if err != nil {
		return err
	}
	if m.APIUser != "" {
		req.SetBasicAuth(m.APIUser, m.APIPass)
	}
	res, err := m.client().Do(req)
	if err != nil {
		return err
	}
	res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK, http.StatusNotFound:
		return nil
	}
	return fmt.Errorf("media API returned %d", res.StatusCode)
}
