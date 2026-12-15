package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/onvif"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// PTZController moves cameras. Every method returns onvif.ErrNoPTZ for a
// camera without pan, tilt or zoom.
type PTZController interface {
	Presets(ctx context.Context, cam store.Camera) ([]onvif.Preset, error)
	Move(ctx context.Context, cam store.Camera, pan, tilt, zoom float64) error
	Stop(ctx context.Context, cam store.Camera) error
	GotoPreset(ctx context.Context, cam store.Camera, token string) error
	// Point turns the camera to a click or a box on its picture, and says
	// how (onvif.PointFOV, PointHikvision or PointEstimate).
	Point(ctx context.Context, cam store.Camera, aim onvif.Aim) (string, error)
}

// MoveTimeout is how long a camera keeps moving after the last move
// request. Clients repeat the request while a button is held, so a lost
// connection can't leave a camera turning.
const MoveTimeout = time.Second

// ONVIFPTZ is the production PTZController. It keeps one connected ONVIF
// client per camera, so held buttons don't reconnect on every request.
type ONVIFPTZ struct {
	mu    sync.Mutex
	conns map[int64]*ptzConn
}

type ptzConn struct {
	key     string // device URL, username and password it was made with
	client  *onvif.Client
	profile string

	// Learnt on the first point move: the node's spaces, and whether a
	// Hikvision camera does 3D positioning.
	pointMu   sync.Mutex
	pointKnow bool
	spaces    onvif.PTZSpaces
	hik3D     bool
}

func (p *ONVIFPTZ) conn(ctx context.Context, cam store.Camera) (*ptzConn, error) {
	key := cam.DeviceURL + "\x00" + cam.Username + "\x00" + cam.Password
	p.mu.Lock()
	c := p.conns[cam.ID]
	p.mu.Unlock()
	if c != nil && c.key == key {
		return c, nil
	}
	cl := onvif.NewClient(cam.DeviceURL, cam.Username, cam.Password).Pin(cam.TLSFingerprint)
	cl.HTTP.Timeout = 5 * time.Second
	if err := cl.Connect(ctx); err != nil {
		return nil, err
	}
	prof, err := cl.PTZProfile(ctx)
	if err != nil {
		return nil, err
	}
	c = &ptzConn{key: key, client: cl, profile: prof}
	p.mu.Lock()
	if p.conns == nil {
		p.conns = map[int64]*ptzConn{}
	}
	p.conns[cam.ID] = c
	p.mu.Unlock()
	return c, nil
}

// do runs f on the camera's connection, reconnecting once if it fails, as
// the camera may have restarted since.
func (p *ONVIFPTZ) do(ctx context.Context, cam store.Camera, f func(*ptzConn) error) error {
	c, err := p.conn(ctx, cam)
	if err != nil {
		return err
	}
	if err = f(c); err == nil || errors.Is(err, onvif.ErrNoPTZ) {
		return err
	}
	p.mu.Lock()
	delete(p.conns, cam.ID)
	p.mu.Unlock()
	if c, err = p.conn(ctx, cam); err != nil {
		return err
	}
	return f(c)
}

func (p *ONVIFPTZ) Presets(ctx context.Context, cam store.Camera) (out []onvif.Preset, err error) {
	err = p.do(ctx, cam, func(c *ptzConn) error {
		out, err = c.client.Presets(ctx, c.profile)
		return err
	})
	return out, err
}

func (p *ONVIFPTZ) Move(ctx context.Context, cam store.Camera, pan, tilt, zoom float64) error {
	return p.do(ctx, cam, func(c *ptzConn) error {
		return c.client.ContinuousMove(ctx, c.profile, pan, tilt, zoom, MoveTimeout)
	})
}

func (p *ONVIFPTZ) Stop(ctx context.Context, cam store.Camera) error {
	return p.do(ctx, cam, func(c *ptzConn) error { return c.client.Stop(ctx, c.profile) })
}

func (p *ONVIFPTZ) GotoPreset(ctx context.Context, cam store.Camera, token string) error {
	return p.do(ctx, cam, func(c *ptzConn) error { return c.client.GotoPreset(ctx, c.profile, token) })
}

func (p *ONVIFPTZ) Point(ctx context.Context, cam store.Camera, aim onvif.Aim) (how string, err error) {
	err = p.do(ctx, cam, func(c *ptzConn) error {
		c.pointMu.Lock()
		if !c.pointKnow {
			sp, err := c.client.Spaces(ctx)
			if err != nil {
				// A camera without GetNodes still gets the estimate.
				sp = onvif.PTZSpaces{GenericZoom: true}
			}
			c.spaces = sp
			if strings.Contains(strings.ToLower(cam.Manufacturer), "hikvision") {
				c.hik3D, _ = c.client.HikvisionHas3D(ctx)
			}
			c.pointKnow = true
		}
		sp, hik := c.spaces, c.hik3D
		c.pointMu.Unlock()
		switch {
		case hik:
			how = onvif.PointHikvision
			return c.client.PointHikvision(ctx, aim)
		case sp.FOVPanTilt != "":
			how = onvif.PointFOV
			return c.client.PointFOV(ctx, c.profile, sp, aim)
		default:
			how = onvif.PointEstimate
			return c.client.PointEstimate(ctx, c.profile, sp, aim)
		}
	})
	return how, err
}

// GotoHome turns the camera to its home position.
func (p *ONVIFPTZ) GotoHome(ctx context.Context, cam store.Camera) error {
	return p.do(ctx, cam, func(c *ptzConn) error { return c.client.GotoHome(ctx, c.profile) })
}

// ptzCamera loads the camera named in the path, writing the error if it
// can't.
func (s *Server) ptzCamera(w http.ResponseWriter, r *http.Request) (store.Camera, bool) {
	id, ok := pathID(w, r)
	if !ok {
		return store.Camera{}, false
	}
	cam, ok := s.cameraOr404(w, r, id)
	if !ok {
		return store.Camera{}, false
	}
	if s.PTZ == nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": onvif.ErrNoPTZ.Error()})
		return store.Camera{}, false
	}
	return cam, true
}

// ptzError answers for a camera's PTZ failure: 409 when it can't move,
// 502 when it refused the login or did not respond.
func (s *Server) ptzError(w http.ResponseWriter, cam store.Camera, err error) {
	switch {
	case errors.Is(err, onvif.ErrNoPTZ):
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
	case errors.Is(err, onvif.ErrUnauthorized):
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "the camera refused its stored username or password"})
	default:
		s.Log.Warn("ptz", "camera", cam.ID, "err", err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "the camera did not respond: " + err.Error()})
	}
}

// ptzInfo says whether the camera can move, and lists its presets.
func (s *Server) ptzInfo(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	cam, ok := s.cameraOr404(w, r, id)
	if !ok {
		return
	}
	if s.PTZ == nil {
		writeJSON(w, http.StatusOK, map[string]any{"supported": false})
		return
	}
	presets, err := s.PTZ.Presets(r.Context(), cam)
	if errors.Is(err, onvif.ErrNoPTZ) {
		writeJSON(w, http.StatusOK, map[string]any{"supported": false})
		return
	}
	if err != nil {
		s.ptzError(w, cam, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"supported": true, "presets": presets})
}

// ptzMove starts a camera moving at the given pan, tilt and zoom speeds,
// each from -1 to 1, until ptzStop.
func (s *Server) ptzMove(w http.ResponseWriter, r *http.Request) {
	cam, ok := s.ptzCamera(w, r)
	if !ok {
		return
	}
	var req struct {
		Pan, Tilt, Zoom float64
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	for _, v := range []float64{req.Pan, req.Tilt, req.Zoom} {
		if v < -1 || v > 1 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "pan, tilt and zoom must be between -1 and 1"})
			return
		}
	}
	if req.Pan == 0 && req.Tilt == 0 && req.Zoom == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "give a pan, tilt or zoom speed; use stop to stop"})
		return
	}
	if err := s.PTZ.Move(r.Context(), cam, req.Pan, req.Tilt, req.Zoom); err != nil {
		s.ptzError(w, cam, err)
		return
	}
	s.auditMove(r, cam)
	w.WriteHeader(http.StatusNoContent)
}

// ptzStop stops a camera's pan, tilt and zoom.
func (s *Server) ptzStop(w http.ResponseWriter, r *http.Request) {
	cam, ok := s.ptzCamera(w, r)
	if !ok {
		return
	}
	if err := s.PTZ.Stop(r.Context(), cam); err != nil {
		s.ptzError(w, cam, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ptzPreset turns a camera to one of its saved positions (presets).
func (s *Server) ptzPreset(w http.ResponseWriter, r *http.Request) {
	cam, ok := s.ptzCamera(w, r)
	if !ok {
		return
	}
	var req struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil || strings.TrimSpace(req.Token) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "give the preset's token"})
		return
	}
	if err := s.PTZ.GotoPreset(r.Context(), cam, req.Token); err != nil {
		s.ptzError(w, cam, err)
		return
	}
	s.audit(r, "", "ptz.preset", fmt.Sprintf("camera %d (%s) preset %s", cam.ID, cam.Name, req.Token))
	w.WriteHeader(http.StatusNoContent)
}

// ptzPoint turns the camera to a click or a box on its picture: x and y
// are the click or the box's middle, w and h the box's size, all as
// fractions of the picture from its top-left corner. out zooms out.
func (s *Server) ptzPoint(w http.ResponseWriter, r *http.Request) {
	cam, ok := s.ptzCamera(w, r)
	if !ok {
		return
	}
	var req struct {
		X, Y, W, H, Aspect float64
		Out                bool
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	in := func(v float64) bool { return v >= 0 && v <= 1 }
	if !in(req.X) || !in(req.Y) || !in(req.W) || !in(req.H) || req.Aspect < 0 || req.Aspect > 10 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "x, y, w and h must be between 0 and 1"})
		return
	}
	aim := onvif.Aim{X: req.X, Y: req.Y, W: req.W, H: req.H, Out: req.Out, Aspect: req.Aspect}
	how, err := s.PTZ.Point(r.Context(), cam, aim)
	if err != nil {
		s.ptzError(w, cam, err)
		return
	}
	s.auditMove(r, cam)
	writeJSON(w, http.StatusOK, map[string]any{"method": how, "exact": how != onvif.PointEstimate})
}

// auditMove writes "ptz.move" to the audit log at most once a minute per
// user and camera: a held button sends a request every half second.
func (s *Server) auditMove(r *http.Request, cam store.Camera) {
	key := fmt.Sprintf("%s/%d", who(r).Name, cam.ID)
	now := time.Now()
	if last, ok := s.ptzAudited.Load(key); ok && now.Sub(last.(time.Time)) < time.Minute {
		return
	}
	s.ptzAudited.Store(key, now)
	s.audit(r, "", "ptz.move", fmt.Sprintf("camera %d (%s)", cam.ID, cam.Name))
}
