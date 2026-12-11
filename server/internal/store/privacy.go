package store

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// Privacy is a camera's privacy zones: areas, such as a neighbour's
// window, hidden from operators.
type Privacy struct {
	Zones []Zone `json:"zones"`
	// OnCamera is true when the camera draws the masks itself, so live
	// video, recordings and exports all hide them. When false the app
	// covers them in live view and playback only.
	OnCamera bool `json:"on_camera"`
	// Error says why the camera could not draw them.
	Error string `json:"error,omitempty"`
	// Tokens are the camera's own ids for the masks the server made, to
	// replace them later.
	Tokens []string `json:"tokens,omitempty"`
}

// MaxPrivacyZones is the most privacy zones a camera can have.
const MaxPrivacyZones = 8

// Validate checks and tidies the zones.
func (p *Privacy) Validate() error {
	if len(p.Zones) > MaxPrivacyZones {
		return fmt.Errorf("%w: at most %d privacy zones", ErrBadAnalytics, MaxPrivacyZones)
	}
	a := Analytics{Sensitivity: 5, Zones: slices.Clone(p.Zones)}
	if err := a.Validate(); err != nil {
		return err
	}
	p.Zones = a.Zones
	for i := range p.Zones {
		if strings.HasPrefix(p.Zones[i].Name, "Zone ") {
			p.Zones[i].Name = fmt.Sprintf("Privacy %d", i+1)
		}
	}
	return nil
}

// SetPrivacy saves a camera's privacy zones; nil removes them.
func (s *Store) SetPrivacy(ctx context.Context, id int64, p *Privacy) (Camera, error) {
	enc := ""
	if p != nil && (len(p.Zones) > 0 || len(p.Tokens) > 0) {
		b, err := json.Marshal(p)
		if err != nil {
			return Camera{}, err
		}
		enc = string(b)
	}
	res, err := s.db.ExecContext(ctx, `UPDATE cameras SET privacy = ? WHERE id = ?`, enc, id)
	if err != nil {
		return Camera{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Camera{}, ErrNotFound
	}
	return s.Camera(ctx, id)
}
