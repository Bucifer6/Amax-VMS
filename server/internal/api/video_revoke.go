package api

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// MediaMTX asks the server once, when a stream opens, whether the viewer
// may watch it. Without more, a stream opened before the viewer's
// session ended, or before they were disabled, removed or had cameras
// taken from them, played on until it closed. The server notes which
// session token opened each stream and closes the streams whose viewer
// may no longer watch them: at once after the changes that end access
// here, and on a sweep for the rest (camera groups, a restored backup, a
// session that ended by itself).

// openVideo is a stream MediaMTX let a viewer open.
type openVideo struct {
	token string
	path  string
	at    time.Time
}

// videoStreams notes the open streams by MediaMTX's session id.
type videoStreams struct {
	mu   sync.Mutex
	open map[string]openVideo
	soon chan struct{}
}

// maxOpenVideo bounds the notes, in case MediaMTX's lists can't be read
// for long and nothing is pruned.
const maxOpenVideo = 20000

// noteVideo records that MediaMTX opened the stream id with token.
func (s *Server) noteVideo(id, token, path string) {
	if id == "" || token == "" {
		return
	}
	v := &s.video
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.open == nil {
		v.open = map[string]openVideo{}
	}
	if _, ok := v.open[id]; !ok && len(v.open) >= maxOpenVideo {
		return
	}
	v.open[id] = openVideo{token: token, path: path, at: time.Now()}
}

func (v *videoStreams) trigger() chan struct{} {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.soon == nil {
		v.soon = make(chan struct{}, 1)
	}
	return v.soon
}

// closeRevokedVideoSoon asks for a sweep now, after a change that may
// end someone's access to video they have open.
func (s *Server) closeRevokedVideoSoon() {
	select {
	case s.video.trigger() <- struct{}{}:
	default:
	}
}

// RunVideoRevocation closes revoked video every interval, and soon after
// a change that ends someone's access, until ctx ends.
func (s *Server) RunVideoRevocation(ctx context.Context, interval time.Duration) {
	soon := s.video.trigger()
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		if _, err := s.CloseRevokedVideo(ctx); err != nil && ctx.Err() == nil {
			s.Log.Warn("closing revoked video", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-soon:
		}
	}
}

// CloseRevokedVideo closes the open streams whose viewer may no longer
// watch them, and returns how many it closed.
func (s *Server) CloseRevokedVideo(ctx context.Context) (int, error) {
	if s.Monitor == nil || s.Store == nil {
		return 0, nil
	}
	s.video.mu.Lock()
	open := make(map[string]openVideo, len(s.video.open))
	for id, o := range s.video.open {
		open[id] = o
	}
	s.video.mu.Unlock()
	if len(open) == 0 {
		return 0, nil
	}
	sessions, err := s.Monitor.Sessions(ctx)
	if err != nil {
		return 0, err
	}
	viewers := map[string]*principal{} // by token; nil: may no longer watch
	var closed int
	var errs []error
	gone := map[string]bool{}
	present := map[string]bool{}
	for _, ses := range sessions {
		present[ses.ID] = true
		o, ok := open[ses.ID]
		if !ok {
			continue
		}
		path := ses.Path
		if path == "" {
			path = o.path
		}
		p, ok := viewers[o.token]
		if !ok {
			var err error
			p, err = s.viewer(ctx, o.token)
			if err != nil {
				// Not sure: leave the stream alone until the next sweep.
				errs = append(errs, err)
				continue
			}
			viewers[o.token] = p
		}
		if p != nil && s.mayWatchPath(ctx, *p, path) {
			continue
		}
		if err := s.Monitor.Kick(ctx, ses); err != nil {
			errs = append(errs, err)
			continue
		}
		closed++
		gone[ses.ID] = true
		name := ""
		if p != nil {
			name = p.Name
		}
		s.Log.Info("open video closed: the viewer may no longer watch it", "user", name, "path", path, "kind", ses.Kind)
	}
	// Forget the streams that have closed. One MediaMTX doesn't list yet
	// may still be opening.
	now := time.Now()
	s.video.mu.Lock()
	for id, o := range open {
		if gone[id] || !present[id] && now.Sub(o.at) > time.Minute {
			if cur, ok := s.video.open[id]; ok && cur.at.Equal(o.at) {
				delete(s.video.open, id)
			}
		}
	}
	s.video.mu.Unlock()
	return closed, errors.Join(errs...)
}

// viewer is who a session token belongs to now, nil when it may watch
// nothing: the session ended, or the user was disabled or removed.
func (s *Server) viewer(ctx context.Context, token string) (*principal, error) {
	u, _, err := s.Store.SessionUser(ctx, token)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !u.Role.AtLeast(store.RoleViewer) {
		return nil, nil
	}
	return &principal{Name: u.Username, Role: u.Role, UserID: u.ID, Token: token, Access: u.Access}, nil
}

// mediaExpiry is how long MediaMTX may play a stream opened with a
// session before it asks again: until the session would end by itself,
// if nothing else uses it.
func (s *Server) mediaExpiry(ctx context.Context, token string) *time.Time {
	_, ses, err := s.Store.SessionUser(ctx, token)
	if err != nil {
		return nil
	}
	exp := ses.LastUsed.Add(store.SessionIdle)
	if ses.Expires.Before(exp) {
		exp = ses.Expires
	}
	return &exp
}
