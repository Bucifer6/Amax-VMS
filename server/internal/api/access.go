package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// allowsAll reports whether p sees every camera: admins, the admin token
// and users with no camera list.
func (p principal) allowsAll() bool {
	return p.Access == nil || p.Role.AtLeast(store.RoleAdmin)
}

// mayUse reports whether p may see camera c.
func (p principal) mayUse(c store.Camera) bool {
	return p.allowsAll() || p.Access.Allows(c)
}

// restriction returns the ids of the cameras p may see, or nil for all.
func (s *Server) restriction(ctx context.Context, p principal) (store.Restriction, error) {
	if p.allowsAll() {
		return nil, nil
	}
	cams, err := s.Store.Cameras(ctx)
	if err != nil {
		return nil, err
	}
	ids := store.Restriction{}
	for _, c := range cams {
		if p.Access.Allows(c) {
			ids = append(ids, c.ID)
		}
	}
	return ids, nil
}

// alarmRestriction is what restriction is for alarms: the alarms of the
// cameras p may see, and alarms with no camera (a point or door with no
// camera, a rule's own alarm), which everyone who gets alarms is sent
// live. Nil means every alarm.
func (s *Server) alarmRestriction(ctx context.Context, p principal) (store.Restriction, error) {
	only, err := s.restriction(ctx, p)
	if err != nil || only == nil {
		return only, err
	}
	return append(only, 0), nil
}

// mayHandleAlarm checks p may see an alarm on camera id, as
// alarmRestriction does, returning errNoCamera when not.
func (s *Server) mayHandleAlarm(ctx context.Context, p principal, id int64) error {
	if id == 0 || p.allowsAll() {
		return nil
	}
	_, err := s.camera(ctx, p, id)
	return err
}

// visibleCameras filters cams to the ones p may see.
func visibleCameras(p principal, cams []store.Camera) []store.Camera {
	out := make([]store.Camera, 0, len(cams))
	for _, c := range cams {
		if p.mayUse(c) {
			out = append(out, c)
		}
	}
	return out
}

// errNoCamera is returned for a camera that does not exist or that the
// user may not see; the two look the same to the user.
var errNoCamera = errors.New("camera not found")

// camera loads a camera the request's user may see.
func (s *Server) camera(ctx context.Context, p principal, id int64) (store.Camera, error) {
	cam, err := s.Store.Camera(ctx, id)
	if errors.Is(err, store.ErrNotFound) || err == nil && !p.mayUse(cam) {
		return store.Camera{}, errNoCamera
	}
	return cam, err
}

// cameraOr404 loads a camera the user may see, writing the error if it
// can't.
func (s *Server) cameraOr404(w http.ResponseWriter, r *http.Request, id int64) (store.Camera, bool) {
	cam, err := s.camera(r.Context(), who(r), id)
	if errors.Is(err, errNoCamera) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "camera not found"})
		return store.Camera{}, false
	}
	if err != nil {
		s.internalError(w, "read camera", err)
		return store.Camera{}, false
	}
	return cam, true
}

var mediaPathCamera = regexp.MustCompile(`^cam([0-9]{1,18})_[a-z]+$`)

// mayWatchPath reports whether p may watch a MediaMTX path. Paths that are
// not a camera's are only for users who see every camera.
func (s *Server) mayWatchPath(ctx context.Context, p principal, path string) bool {
	if p.allowsAll() {
		return true
	}
	m := mediaPathCamera.FindStringSubmatch(path)
	if m == nil {
		return false
	}
	id, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil {
		return false
	}
	_, err = s.camera(ctx, p, id)
	return err == nil
}

// decodeAccess reads a camera_access field: absent leaves it as is, null
// means all cameras, an object lists cameras and groups.
func decodeAccess(raw json.RawMessage) (set bool, a *store.CameraAccess, err error) {
	if raw == nil {
		return false, nil, nil
	}
	if string(raw) == "null" {
		return true, nil, nil
	}
	a = &store.CameraAccess{}
	if err := json.Unmarshal(raw, a); err != nil {
		return false, nil, store.ErrBadAccess
	}
	return true, a, nil
}
