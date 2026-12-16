package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/events"
	"github.com/Bucifer6/amax-vms/server/internal/onvif"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// CameraSettings reads and changes a camera's picture and stream settings.
type CameraSettings interface {
	Picture(ctx context.Context, cam store.Camera) (onvif.Picture, onvif.PictureOptions, error)
	SetPicture(ctx context.Context, cam store.Camera, p onvif.Picture) error
	Encoders(ctx context.Context, cam store.Camera) ([]onvif.Encoder, error)
	SetEncoder(ctx context.Context, cam store.Camera, token string, ch onvif.EncoderChange) error
}

// CameraLens moves a camera's motorised lens focus, turns its picture and
// switches its IR lamp. A CameraSettings that is also a CameraLens offers
// these on the camera settings page.
type CameraLens interface {
	Lens(ctx context.Context, cam store.Camera) (onvif.Lens, error)
	// Focus is "near" or "far" (move until "stop"), "stop", or "auto"
	// (focus once by itself).
	Focus(ctx context.Context, cam store.Camera, action string) error
	SetOrientation(ctx context.Context, cam store.Camera, mode string, degree int) error
	SetIRLamp(ctx context.Context, cam store.Camera, state string) error
}

// ONVIFSettings is the production CameraSettings. Settings are changed
// rarely, so it connects for each request.
type ONVIFSettings struct{}

func (ONVIFSettings) client(ctx context.Context, cam store.Camera) (*onvif.Client, error) {
	c := onvif.NewClient(cam.DeviceURL, cam.Username, cam.Password).Pin(cam.TLSFingerprint)
	return c, c.Connect(ctx)
}

// Picture reads the camera's picture settings.
func (o ONVIFSettings) Picture(ctx context.Context, cam store.Camera) (onvif.Picture, onvif.PictureOptions, error) {
	c, err := o.client(ctx, cam)
	if err != nil {
		return onvif.Picture{}, onvif.PictureOptions{}, err
	}
	src, err := c.VideoSource(ctx)
	if err != nil {
		return onvif.Picture{}, onvif.PictureOptions{}, err
	}
	return c.Picture(ctx, src)
}

// SetPicture changes the camera's picture settings.
func (o ONVIFSettings) SetPicture(ctx context.Context, cam store.Camera, p onvif.Picture) error {
	c, err := o.client(ctx, cam)
	if err != nil {
		return err
	}
	src, err := c.VideoSource(ctx)
	if err != nil {
		return err
	}
	return c.SetPicture(ctx, src, p)
}

// Encoders lists the camera's stream settings.
func (o ONVIFSettings) Encoders(ctx context.Context, cam store.Camera) ([]onvif.Encoder, error) {
	c, err := o.client(ctx, cam)
	if err != nil {
		return nil, err
	}
	return c.Encoders(ctx)
}

// SetEncoder changes one stream's settings.
func (o ONVIFSettings) SetEncoder(ctx context.Context, cam store.Camera, token string, ch onvif.EncoderChange) error {
	c, err := o.client(ctx, cam)
	if err != nil {
		return err
	}
	return c.SetEncoder(ctx, token, ch)
}

// Lens reads what the camera offers for its lens, rotation and IR lamp.
func (o ONVIFSettings) Lens(ctx context.Context, cam store.Camera) (onvif.Lens, error) {
	c, err := o.client(ctx, cam)
	if err != nil {
		return onvif.Lens{}, err
	}
	src, _ := c.VideoSource(ctx)
	return c.Lens(ctx, src), nil
}

// Focus moves, stops or auto focuses the lens.
func (o ONVIFSettings) Focus(ctx context.Context, cam store.Camera, action string) error {
	c, err := o.client(ctx, cam)
	if err != nil {
		return err
	}
	src, err := c.VideoSource(ctx)
	if err != nil {
		return err
	}
	switch action {
	case "near":
		return c.FocusMove(ctx, src, -1)
	case "far":
		return c.FocusMove(ctx, src, 1)
	case "stop":
		return c.FocusStop(ctx, src)
	case "auto":
		return c.FocusOnce(ctx, src, 4*time.Second)
	}
	return fmt.Errorf("unknown focus action %q", action)
}

// SetOrientation turns the camera's picture.
func (o ONVIFSettings) SetOrientation(ctx context.Context, cam store.Camera, mode string, degree int) error {
	c, err := o.client(ctx, cam)
	if err != nil {
		return err
	}
	return c.SetOrientation(ctx, mode, degree)
}

// SetIRLamp switches the camera's IR lamp.
func (o ONVIFSettings) SetIRLamp(ctx context.Context, cam store.Camera, state string) error {
	c, err := o.client(ctx, cam)
	if err != nil {
		return err
	}
	return c.SetIRLamp(ctx, state)
}

// cameraWebPage is the camera's own web page, from its device address.
func cameraWebPage(deviceURL string) string {
	u, err := url.Parse(deviceURL)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	return u.Scheme + "://" + u.Host + "/"
}

func cameraError(err error, what string) string {
	switch {
	case errors.Is(err, onvif.ErrUnauthorized):
		return "the camera rejected its saved username or password"
	case errors.Is(err, onvif.ErrNoImaging):
		return "this camera does not offer its picture settings over ONVIF; use its web page"
	}
	return "the camera did not " + what
}

// getCameraSettings returns the picture and stream settings, each with an
// error of its own, since many cameras offer only one of them.
func (s *Server) getCameraSettings(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	cam, ok := s.cameraOr404(w, r, id)
	if !ok {
		return
	}
	out := map[string]any{"web_page": cameraWebPage(cam.DeviceURL)}
	if s.Settings == nil {
		out["picture_error"] = "camera settings are not available"
		out["streams_error"] = "camera settings are not available"
		writeJSON(w, http.StatusOK, out)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	if p, o, err := s.Settings.Picture(ctx, cam); err != nil {
		s.Log.Info("cannot read picture settings", "camera", id, "err", err)
		out["picture_error"] = cameraError(err, "give its picture settings")
	} else {
		out["picture"], out["picture_options"] = p, o
	}
	if list, err := s.Settings.Encoders(ctx, cam); err != nil {
		s.Log.Info("cannot read stream settings", "camera", id, "err", err)
		out["streams_error"] = cameraError(err, "give its stream settings")
	} else {
		out["streams"] = list
	}
	if l, ok := s.Settings.(CameraLens); ok {
		// A lens that can't be read at all still says why its rotation
		// can't be, rather than looking like a camera without rotation.
		lens, err := l.Lens(ctx, cam)
		if err != nil {
			lens = onvif.LensUnreadable(err)
		}
		if err := lens.RotateError(); err != nil {
			s.Log.Info("cannot read rotation", "camera", id, "err", err)
		}
		out["lens"] = lens
	}
	writeJSON(w, http.StatusOK, out)
}

// lensFor finds the camera and the lens control for a request, or writes
// the error.
func (s *Server) lensFor(w http.ResponseWriter, r *http.Request) (store.Camera, CameraLens, bool) {
	id, ok := pathID(w, r)
	if !ok {
		return store.Camera{}, nil, false
	}
	cam, ok := s.cameraOr404(w, r, id)
	if !ok {
		return store.Camera{}, nil, false
	}
	l, ok := s.Settings.(CameraLens)
	if !ok {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "camera lens control is not available"})
		return store.Camera{}, nil, false
	}
	return cam, l, true
}

// cameraFocus moves a motorised lens' focus: near/far until stop, or auto
// to focus once.
func (s *Server) cameraFocus(w http.ResponseWriter, r *http.Request) {
	cam, l, ok := s.lensFor(w, r)
	if !ok {
		return
	}
	var body struct {
		Action string `json:"action"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body); err != nil ||
		!oneOf(body.Action, []string{"near", "far", "stop", "auto"}) || body.Action == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "action must be near, far, stop or auto"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	moving := body.Action == "near" || body.Action == "far"
	if !moving {
		s.focus.disarm(cam.ID)
	}
	if err := l.Focus(ctx, cam, body.Action); err != nil {
		s.Log.Info("cannot move focus", "camera", cam.ID, "action", body.Action, "err", err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": cameraError(err, "move its focus")})
		return
	}
	if moving {
		// A continuous move runs until it is stopped, so if the app's
		// stop never comes (a lost connection) the lens would run to its
		// end and the camera record blurred video. The server stops it
		// itself unless another move renews it.
		s.focus.arm(cam.ID, FocusMoveTimeout, func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := l.Focus(ctx, cam, "stop"); err != nil {
				s.Log.Info("cannot stop a focus move", "camera", cam.ID, "err", err)
			}
		})
	}
	if body.Action == "auto" {
		s.audit(r, "", "camera.focus", fmt.Sprintf("camera %d auto focus", cam.ID))
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// FocusMoveTimeout is how long a focus move runs, after the last near
// or far, before the server stops it.
var FocusMoveTimeout = 5 * time.Second

// focusStops holds one pending call per camera, such as a focus stop: a
// new one replaces the one waiting.
type focusStops struct {
	mu     sync.Mutex
	timers map[int64]*time.Timer
}

// arm stops a camera's focus after d, in place of any stop pending.
func (f *focusStops) arm(cam int64, d time.Duration, stop func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.timers == nil {
		f.timers = map[int64]*time.Timer{}
	}
	if t := f.timers[cam]; t != nil {
		t.Stop()
	}
	var t *time.Timer
	t = time.AfterFunc(d, func() {
		f.mu.Lock()
		current := f.timers[cam] == t
		if current {
			delete(f.timers, cam)
		}
		f.mu.Unlock()
		if current {
			stop()
		}
	})
	f.timers[cam] = t
}

// disarm drops a camera's pending focus stop.
func (f *focusStops) disarm(cam int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if t := f.timers[cam]; t != nil {
		t.Stop()
		delete(f.timers, cam)
	}
}

// setCameraOrientation turns a camera's picture.
func (s *Server) setCameraOrientation(w http.ResponseWriter, r *http.Request) {
	cam, l, ok := s.lensFor(w, r)
	if !ok {
		return
	}
	var body struct {
		Mode   string `json:"rotate"`
		Degree int    `json:"degree"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	body.Mode = strings.ToUpper(strings.TrimSpace(body.Mode))
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	lens, err := l.Lens(ctx, cam)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": cameraError(err, "give its rotation")})
		return
	}
	if len(lens.RotateModes) == 0 && strings.HasPrefix(lens.RotateProblem, onvif.RotationUnreadable) {
		s.Log.Info("cannot read rotation", "camera", cam.ID, "err", lens.RotateError())
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": lens.RotateProblem})
		return
	}
	// The lens offers what ONVIF means: ON without a list of angles is
	// 180, and AUTO only when the camera offers it.
	degreeOK := body.Mode != "ON"
	for _, d := range lens.Degrees {
		degreeOK = degreeOK || d == body.Degree
	}
	if body.Mode == "" || !oneOf(body.Mode, lens.RotateModes) || !degreeOK {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "the camera does not offer that rotation"})
		return
	}
	if err := l.SetOrientation(ctx, cam, body.Mode, body.Degree); err != nil {
		s.Log.Info("cannot turn picture", "camera", cam.ID, "err", err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": cameraError(err, "take the rotation")})
		return
	}
	s.audit(r, "", "camera.rotation", fmt.Sprintf("camera %d %s %d", cam.ID, body.Mode, body.Degree))
	// A quarter turn swaps the picture's width and height, and the apps
	// place privacy covers, detection boxes and click to centre by the
	// stream sizes kept here. Read them again: now, or once a camera that
	// restarts to turn is back.
	if mayReshape(turnedBy(lens.Rotate, lens.Degree), turnedBy(body.Mode, body.Degree)) {
		if lens.RotateReboot {
			s.rereadAfterTurn(cam.ID, TurnRereadWaits)
		} else {
			rctx, rcancel := context.WithTimeout(r.Context(), 20*time.Second)
			if _, err := s.rereadStreamSizes(rctx, cam.ID); err != nil {
				s.Log.Info("cannot read stream sizes after turning the picture", "camera", cam.ID, "err", err)
				s.rereadAfterTurn(cam.ID, TurnRereadWaits)
			}
			rcancel()
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// turnedBy is how far a camera's rotation turns its picture, in degrees:
// 0 for OFF, the angle for ON (180 without one, as ONVIF has it), and -1
// for AUTO, where the camera chooses.
func turnedBy(mode string, degree int) int {
	switch strings.ToUpper(strings.TrimSpace(mode)) {
	case "ON":
		if degree <= 0 || degree >= 360 {
			return 180
		}
		return degree
	case "AUTO":
		return -1
	}
	return 0
}

// mayReshape reports whether turning a picture from one angle to another
// (as turnedBy gives them) can swap its width and height: by a quarter
// turn, by an angle that is not a whole quarter, or as the camera chooses.
func mayReshape(from, to int) bool {
	if from < 0 || to < 0 || from%90 != 0 || to%90 != 0 {
		return true
	}
	return (from/90)%2 != (to/90)%2
}

// TurnRereadWaits are how long the server waits, one after another, to
// read a camera's stream sizes again after it turned its picture and has
// to restart, or did not answer at once: until the sizes change, or the
// waits run out.
var TurnRereadWaits = []time.Duration{45 * time.Second, 30 * time.Second, 45 * time.Second, time.Minute, 2 * time.Minute}

// rereadAfterTurn reads a camera's stream sizes again after each of
// waits in turn, until they change. A later turn of the same camera
// replaces the reads still to come.
func (s *Server) rereadAfterTurn(id int64, waits []time.Duration) {
	if len(waits) == 0 {
		return
	}
	s.turnReads.arm(id, waits[0], func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		changed, err := s.rereadStreamSizes(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			return
		}
		if err != nil {
			s.Log.Info("cannot read stream sizes after turning the picture", "camera", id, "err", err)
		}
		if !changed {
			s.rereadAfterTurn(id, waits[1:])
		}
	})
}

// rereadStreamSizes reads the sizes of a camera's streams from the camera
// and saves those that changed, as after its picture turned a quarter.
// When any did, the media server is told and open apps hear of it as a
// camera.changed with what "rotation", so they place what they draw on
// the picture by the new shape. It reports whether any changed.
func (s *Server) rereadStreamSizes(ctx context.Context, id int64) (bool, error) {
	cam, err := s.Store.Camera(ctx, id)
	if err != nil {
		return false, err
	}
	list, err := s.Settings.Encoders(ctx, cam)
	if err != nil {
		return false, err
	}
	var changed []string
	var saveErr error
	for _, e := range list {
		for _, st := range cam.Streams {
			if st.ProfileToken != e.Profile || e.Width <= 0 || e.Height <= 0 || st.Width == e.Width && st.Height == e.Height {
				continue
			}
			if err := s.Store.SetStreamFormat(ctx, id, st.ProfileToken, e.Width, e.Height, 0, 0); err != nil {
				saveErr = err
				continue
			}
			changed = append(changed, fmt.Sprintf("%s %dx%d to %dx%d", st.ProfileToken, st.Width, st.Height, e.Width, e.Height))
		}
	}
	if len(changed) == 0 {
		return false, saveErr
	}
	s.Log.Info("stream sizes changed with the picture's rotation", "camera", id, "streams", strings.Join(changed, ", "))
	s.syncMedia(ctx)
	s.publish(events.CameraChanged, id, map[string]any{"name": cam.Name, "what": "rotation"})
	return true, saveErr
}

// setCameraIRLamp switches a camera's IR lamp On, Off or Auto.
func (s *Server) setCameraIRLamp(w http.ResponseWriter, r *http.Request) {
	cam, l, ok := s.lensFor(w, r)
	if !ok {
		return
	}
	var body struct {
		State string `json:"state"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body); err != nil ||
		!oneOf(body.State, []string{"On", "Off", "Auto"}) || body.State == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "state must be On, Off or Auto"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	if err := l.SetIRLamp(ctx, cam, body.State); err != nil {
		s.Log.Info("cannot switch IR lamp", "camera", cam.ID, "err", err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": cameraError(err, "switch its IR lamp")})
		return
	}
	s.audit(r, "", "camera.ir_lamp", fmt.Sprintf("camera %d %s", cam.ID, body.State))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func inRange(v *float64, r *onvif.Range) bool {
	return v == nil || r != nil && *v >= r.Min && *v <= r.Max
}

func oneOf(v string, list []string) bool {
	if v == "" {
		return true
	}
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

// setCameraPicture changes a camera's picture settings, such as brightness,
// day and night mode and white balance, after checking each is within what
// the camera allows.
func (s *Server) setCameraPicture(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	cam, ok := s.cameraOr404(w, r, id)
	if !ok {
		return
	}
	var p onvif.Picture
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&p); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	if s.Settings == nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "camera settings are not available"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	_, o, err := s.Settings.Picture(ctx, cam)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": cameraError(err, "give its picture settings")})
		return
	}
	if !inRange(p.Brightness, o.Brightness) || !inRange(p.Contrast, o.Contrast) || !inRange(p.Saturation, o.Saturation) ||
		!inRange(p.Sharpness, o.Sharpness) || !inRange(p.WDRLevel, o.WDRLevel) ||
		!oneOf(p.IRCut, o.IRCut) || !oneOf(p.WDR, o.WDR) || !oneOf(p.Backlight, o.Backlight) ||
		!oneOf(p.Exposure, o.Exposure) || !oneOf(p.Focus, o.Focus) || !oneOf(p.WhiteBalance, o.WhiteBalance) ||
		!oneOf(p.Stabilization, o.Stabilization) || !oneOf(p.Defog, o.Defog) || !oneOf(p.Tone, o.Tone) ||
		!inRange(p.NoiseReduction, o.NoiseReduction) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "a setting is outside what the camera allows"})
		return
	}
	if err := s.Settings.SetPicture(ctx, cam, p); err != nil {
		s.Log.Info("cannot change picture settings", "camera", id, "err", err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": cameraError(err, "take the picture settings")})
		return
	}
	s.audit(r, "", "camera.picture", fmt.Sprintf("camera %d", id))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// setCameraStream changes one of a camera's streams (PUT
// .../settings/streams/{token}), such as its size, frame rate and bitrate,
// after checking the camera allows the change.
func (s *Server) setCameraStream(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	cam, ok := s.cameraOr404(w, r, id)
	if !ok {
		return
	}
	token := r.PathValue("token")
	var ch onvif.EncoderChange
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&ch); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	if s.Settings == nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "camera settings are not available"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	list, err := s.Settings.Encoders(ctx, cam)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": cameraError(err, "give its stream settings")})
		return
	}
	var enc *onvif.Encoder
	for i := range list {
		if list[i].Token == token {
			enc = &list[i]
		}
	}
	if enc == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "the camera has no such stream"})
		return
	}
	if msg := checkEncoderChange(ch, enc.Options); msg != "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": msg})
		return
	}
	if err := s.Settings.SetEncoder(ctx, cam, token, ch); err != nil {
		s.Log.Info("cannot change stream settings", "camera", id, "stream", token, "err", err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": cameraError(err, "take the stream settings")})
		return
	}
	if err := s.Store.SetStreamFormat(r.Context(), id, enc.Profile, ch.Width, ch.Height, ch.FrameRate, ch.Bitrate); err != nil {
		s.Log.Warn("cannot record stream format", "camera", id, "err", err)
	}
	if ch.Width > 0 {
		// A new size can change which stream is recorded and shown large.
		s.syncMedia(r.Context())
	}
	s.audit(r, "", "camera.stream", fmt.Sprintf("camera %d stream %q", id, enc.Name))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// checkEncoderChange says what is wrong with a change, or "" when the
// camera allows it.
func checkEncoderChange(ch onvif.EncoderChange, o onvif.EncoderOptions) string {
	if ch.Width < 0 || ch.Height < 0 || ch.FrameRate < 0 || ch.Bitrate < 0 || ch.GOP < 0 {
		return "settings cannot be negative"
	}
	if (ch.Width > 0) != (ch.Height > 0) {
		return "give both width and height"
	}
	if ch.Width > 0 && len(o.Sizes) > 0 {
		found := false
		for _, s := range o.Sizes {
			found = found || s.Width == ch.Width && s.Height == ch.Height
		}
		if !found {
			return "the camera does not offer that picture size"
		}
	}
	in := func(v int, r *onvif.Range) bool {
		return v == 0 || r == nil || float64(v) >= r.Min && float64(v) <= r.Max
	}
	if !in(ch.FrameRate, o.FrameRate) || ch.FrameRate > 120 {
		return "the camera does not offer that frame rate"
	}
	if !in(ch.GOP, o.GOP) || ch.GOP > 1000 {
		return "the camera does not offer that key frame interval"
	}
	if q := ch.Quality; q != nil && (*q < 0 || *q > 100 || o.Quality != nil && !inRange(q, o.Quality)) {
		return "the camera does not offer that image quality"
	}
	if !in(ch.Bitrate, o.Bitrate) || ch.Bitrate > 100000 || ch.Bitrate > 0 && ch.Bitrate < 32 {
		return "the camera does not offer that bitrate"
	}
	return ""
}
