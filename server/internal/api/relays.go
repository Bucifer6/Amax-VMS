package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/onvif"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// RelayController switches cameras' digital outputs.
type RelayController interface {
	Relays(ctx context.Context, cam store.Camera) ([]onvif.Relay, error)
	SetRelay(ctx context.Context, cam store.Camera, token string, active bool) error
	// Pulse switches an output on, and off again after seconds.
	Pulse(ctx context.Context, cam store.Camera, token string, seconds int) error
}

// ONVIFRelays is the production RelayController. Outputs are used rarely,
// so it connects for each request.
type ONVIFRelays struct{}

func (ONVIFRelays) client(ctx context.Context, cam store.Camera) (*onvif.Client, error) {
	c := onvif.NewClient(cam.DeviceURL, cam.Username, cam.Password).Pin(cam.TLSFingerprint)
	c.HTTP.Timeout = 5 * time.Second
	return c, c.Connect(ctx)
}

// Relays lists a camera's outputs.
func (o ONVIFRelays) Relays(ctx context.Context, cam store.Camera) ([]onvif.Relay, error) {
	c, err := o.client(ctx, cam)
	if err != nil {
		return nil, err
	}
	return c.RelayOutputs(ctx)
}

// SetRelay switches an output on or off.
func (o ONVIFRelays) SetRelay(ctx context.Context, cam store.Camera, token string, active bool) error {
	c, err := o.client(ctx, cam)
	if err != nil {
		return err
	}
	return c.SetRelay(ctx, token, active)
}

// Pulse switches an output on now and off after seconds, in the
// background, so a gate opens for a while and closes again.
func (o ONVIFRelays) Pulse(ctx context.Context, cam store.Camera, token string, seconds int) error {
	return pulse(ctx, o, cam, token, seconds)
}

func pulse(ctx context.Context, rc RelayController, cam store.Camera, token string, seconds int) error {
	if err := rc.SetRelay(ctx, cam, token, true); err != nil {
		return err
	}
	go func() {
		time.Sleep(time.Duration(seconds) * time.Second)
		off, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		// Try twice: leaving a gate open is worse than one extra request.
		if rc.SetRelay(off, cam, token, false) != nil {
			_ = rc.SetRelay(off, cam, token, false)
		}
	}()
	return nil
}

func (s *Server) listRelays(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	cam, ok := s.cameraOr404(w, r, id)
	if !ok {
		return
	}
	if s.Relays == nil {
		writeJSON(w, http.StatusOK, map[string]any{"relays": []onvif.Relay{}})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	list, err := s.Relays.Relays(ctx, cam)
	if err != nil {
		s.Log.Info("cannot list camera outputs", "camera", id, "err", err)
		// Many cameras have no outputs and answer with a fault.
		writeJSON(w, http.StatusOK, map[string]any{"relays": []onvif.Relay{}, "error": "the camera did not list any outputs"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"relays": list})
}

// setRelay switches an output: {"active": true} or false, or with
// "seconds" on for that long.
func (s *Server) setRelay(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	cam, ok := s.cameraOr404(w, r, id)
	if !ok {
		return
	}
	token := r.PathValue("token")
	var req struct {
		Active  bool `json:"active"`
		Seconds int  `json:"seconds"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	if token == "" || len(token) > 64 || req.Seconds < 0 || req.Seconds > store.MaxRelaySeconds || (req.Seconds > 0 && !req.Active) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("switch an output on, off, or on for 1 to %d seconds", store.MaxRelaySeconds)})
		return
	}
	if s.Relays == nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "camera outputs are not available"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	var err error
	what := "off"
	switch {
	case req.Seconds > 0:
		err = s.Relays.Pulse(ctx, cam, token, req.Seconds)
		what = "on for " + strconv.Itoa(req.Seconds) + " s"
	default:
		err = s.Relays.SetRelay(ctx, cam, token, req.Active)
		if req.Active {
			what = "on"
		}
	}
	if err != nil {
		s.Log.Info("camera output failed", "camera", id, "output", token, "err", err)
		msg := "the camera did not switch the output"
		if errors.Is(err, onvif.ErrUnauthorized) {
			msg = "the camera rejected its saved username or password"
		}
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": msg})
		return
	}
	s.audit(r, "", "relay.set", fmt.Sprintf("camera %d output %q %s", id, token, what))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
