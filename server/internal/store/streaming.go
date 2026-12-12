package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// StreamLimits keep live video from overloading the server or its
// network when many people watch at once. Each camera is pulled from the
// camera once whatever the number of viewers; these limit what goes out.
type StreamLimits struct {
	// MaxOutboundMbps is how much live video the server sends to apps
	// in all, in megabits per second; 0 means no limit. Near it, new
	// full-quality streams are refused and apps use the small stream;
	// past it by a fifth, new streams of any kind are refused.
	MaxOutboundMbps float64 `json:"max_outbound_mbps"`
	// MaxStreamsPerUser is how many live streams one user may watch at
	// once, over all their devices; 0 means no limit.
	MaxStreamsPerUser int `json:"max_streams_per_user"`
	// MaxViewersPerStream caps viewers of any one camera stream; 0 means
	// no limit. MediaMTX enforces it.
	MaxViewersPerStream int `json:"max_viewers_per_stream"`
}

// DefaultStreamLimits suit a typical site: up to four 4×4 walls for one
// user, no bandwidth cap until an admin sets one for their network.
var DefaultStreamLimits = StreamLimits{MaxStreamsPerUser: 64}

const streamLimitsKey = "stream_limits"

// Validate checks the limits are sensible.
func (l StreamLimits) Validate() error {
	if l.MaxOutboundMbps < 0 || l.MaxOutboundMbps > 100000 {
		return fmt.Errorf("max_outbound_mbps must be 0 to 100000")
	}
	if l.MaxStreamsPerUser < 0 || l.MaxStreamsPerUser > 1000 {
		return fmt.Errorf("max_streams_per_user must be 0 to 1000")
	}
	if l.MaxViewersPerStream < 0 || l.MaxViewersPerStream > 1000 {
		return fmt.Errorf("max_viewers_per_stream must be 0 to 1000")
	}
	return nil
}

// StreamLimits returns the live video limits, or the defaults.
func (s *Store) StreamLimits(ctx context.Context) (StreamLimits, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, streamLimitsKey).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return DefaultStreamLimits, nil
	}
	if err != nil {
		return StreamLimits{}, err
	}
	l := DefaultStreamLimits
	if err := json.Unmarshal([]byte(v), &l); err != nil {
		return DefaultStreamLimits, nil
	}
	return l, nil
}

// SetStreamLimits saves the live video limits.
func (s *Store) SetStreamLimits(ctx context.Context, l StreamLimits) error {
	if err := l.Validate(); err != nil {
		return err
	}
	b, _ := json.Marshal(l)
	_, err := s.db.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, streamLimitsKey, string(b))
	return err
}
