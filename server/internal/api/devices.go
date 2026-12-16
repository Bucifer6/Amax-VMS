package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/events"
	"github.com/Bucifer6/amax-vms/server/internal/onvif"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// DeviceAdmin looks after the cameras themselves: their network details,
// restarts and passwords.
type DeviceAdmin interface {
	Network(ctx context.Context, cam store.Camera) ([]onvif.NetworkInterface, error)
	Reboot(ctx context.Context, cam store.Camera) error
	// SetPassword changes the camera's password for the user the server
	// signs in as.
	SetPassword(ctx context.Context, cam store.Camera, password string) error
	// SetPrivacyMasks has the camera hide areas itself, replacing the
	// masks it made before (old, hiding cam's zones), and returns the
	// new masks' ids. On error it returns the ids of the masks it made
	// that are left on the camera.
	SetPrivacyMasks(ctx context.Context, cam store.Camera, old []string, zones []store.Zone) ([]string, error)
}

// ONVIFDevices is the DeviceAdmin for ONVIF cameras.
type ONVIFDevices struct{}

func (ONVIFDevices) client(ctx context.Context, cam store.Camera) (*onvif.Client, error) {
	c := onvif.NewClient(cam.DeviceURL, cam.Username, cam.Password).Pin(cam.TLSFingerprint)
	c.HTTP.Timeout = 8 * time.Second
	return c, c.Connect(ctx)
}

// Network reads the camera's network ports.
func (o ONVIFDevices) Network(ctx context.Context, cam store.Camera) ([]onvif.NetworkInterface, error) {
	c, err := o.client(ctx, cam)
	if err != nil {
		return nil, err
	}
	return c.NetworkInterfaces(ctx)
}

// Reboot restarts the camera.
func (o ONVIFDevices) Reboot(ctx context.Context, cam store.Camera) error {
	c, err := o.client(ctx, cam)
	if err != nil {
		return err
	}
	return c.Reboot(ctx)
}

// SetPassword changes the camera's password.
func (o ONVIFDevices) SetPassword(ctx context.Context, cam store.Camera, password string) error {
	c, err := o.client(ctx, cam)
	if err != nil {
		return err
	}
	return c.SetPassword(ctx, password)
}

// SetPrivacyMasks draws privacy masks on the camera.
func (o ONVIFDevices) SetPrivacyMasks(ctx context.Context, cam store.Camera, old []string, zones []store.Zone) ([]string, error) {
	c, err := o.client(ctx, cam)
	if err != nil {
		return old, err
	}
	var before []store.Zone
	if cam.Privacy != nil {
		before = cam.Privacy.Zones
	}
	return c.SetPrivacyMasks(ctx, old, maskAreas(before), maskAreas(zones))
}

func maskAreas(zones []store.Zone) []onvif.MaskArea {
	areas := make([]onvif.MaskArea, len(zones))
	for i, z := range zones {
		areas[i] = z.Points
	}
	return areas
}

func (s *Server) devices() DeviceAdmin {
	if s.Devices != nil {
		return s.Devices
	}
	return ONVIFDevices{}
}

// deviceInfo is what the devices page shows about one camera beyond its
// saved details: how the server reaches it and its network ports.
type deviceInfo struct {
	CameraID int64  `json:"camera_id"`
	Address  string `json:"address"`
	// Secure is true when the server talks to the camera over HTTPS.
	Secure  bool                     `json:"secure"`
	Network []onvif.NetworkInterface `json:"network"`
	// Error says why the camera could not be read; the rest is still sent.
	Error string `json:"error,omitempty"`
}

func deviceAddress(deviceURL string) (string, bool) {
	u, err := url.Parse(deviceURL)
	if err != nil {
		return deviceURL, false
	}
	return u.Hostname(), u.Scheme == "https"
}

// getDevice returns a camera's address and its network interfaces as the
// camera reports them. When the camera can't be asked, error says why.
func (s *Server) getDevice(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	cam, ok := s.cameraOr404(w, r, id)
	if !ok {
		return
	}
	info := deviceInfo{CameraID: cam.ID, Network: []onvif.NetworkInterface{}}
	info.Address, info.Secure = deviceAddress(cam.DeviceURL)
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	net, err := s.devices().Network(ctx, cam)
	if err != nil {
		info.Error = deviceError(err)
	} else {
		info.Network = net
	}
	writeJSON(w, http.StatusOK, info)
}

func deviceError(err error) string {
	if errors.Is(err, onvif.ErrUnauthorized) {
		return "the camera rejected the saved username or password"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return deviceNoAnswer
	}
	return deviceUnreachable
}

// What deviceError says when a camera can't be reached; the devices
// table shows a camera whose last check said so as not present.
const (
	deviceNoAnswer    = "the camera did not answer"
	deviceUnreachable = "cannot reach the camera over ONVIF"
)

// rebootDevice asks a camera to restart.
func (s *Server) rebootDevice(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	cam, ok := s.cameraOr404(w, r, id)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	if err := s.devices().Reboot(ctx, cam); err != nil {
		s.Log.Warn("camera reboot failed", "camera", cam.ID, "err", err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": deviceError(err)})
		return
	}
	s.audit(r, "", "camera.reboot", fmt.Sprintf("camera %d (%s)", cam.ID, cam.Name))
	writeJSON(w, http.StatusOK, map[string]string{"status": "restarting"})
}

// MinCameraPassword is the shortest camera password the app sets.
const MinCameraPassword = 8

// setDevicePassword changes the password of the user the server signs in to
// a camera as: first on the camera, then in the server.
func (s *Server) setDevicePassword(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	if len(req.Password) < MinCameraPassword || len(req.Password) > 64 || strings.ContainsAny(req.Password, "\x00\r\n") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("a camera password is %d to 64 characters", MinCameraPassword)})
		return
	}
	cam, ok := s.cameraOr404(w, r, id)
	if !ok {
		return
	}
	if cam.Username == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "the camera is added without a username, so it has no password to change"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	if err := s.devices().SetPassword(ctx, cam, req.Password); err != nil {
		s.Log.Warn("camera password change failed", "camera", cam.ID, "err", err)
		msg := deviceError(err)
		if errors.Is(err, onvif.ErrNoSuchUser) {
			msg = "the camera does not list the user the server signs in as"
		}
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": msg})
		return
	}
	// The camera has the new password now; save it so the server keeps
	// signing in. If this fails, the admin must type it in Replace.
	if err := s.Store.SetCameraLogin(r.Context(), cam.ID, cam.Username, req.Password); err != nil {
		s.internalError(w, "save camera password", err)
		return
	}
	s.audit(r, "", "camera.password", fmt.Sprintf("camera %d (%s)", cam.ID, cam.Name))
	s.publish(events.CameraChanged, cam.ID, map[string]any{"name": cam.Name, "what": "password"})
	s.syncMedia(r.Context())
	writeJSON(w, http.StatusOK, map[string]string{"status": "changed"})
}

// deviceFree answers 409 and reports false when a camera other than id
// already uses one of the device addresses.
func (s *Server) deviceFree(w http.ResponseWriter, r *http.Request, id int64, urls ...string) bool {
	cams, err := s.Store.Cameras(r.Context())
	if err != nil {
		s.internalError(w, "check camera", err)
		return false
	}
	for _, c := range cams {
		if c.ID != id && c.DeviceURL != "" && slices.Contains(urls, c.DeviceURL) {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "another camera already uses this device"})
			return false
		}
	}
	return true
}

// replaceDevice moves a camera onto another device, such as a new camera
// fitted in place of a broken one, keeping its name, settings and
// recordings. It is also how a changed address or password is entered.
func (s *Server) replaceDevice(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req addCameraRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	req.Address = strings.TrimSpace(req.Address)
	if req.Address == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "address is required"})
		return
	}
	cam, ok := s.cameraOr404(w, r, id)
	if !ok {
		return
	}
	deviceURL := onvif.DeviceURLForHost(req.Address)
	// The device may be stored on the other scheme: a camera added as
	// 10.0.0.5 that moved to HTTPS is https://10.0.0.5/...
	if !s.deviceFree(w, r, cam.ID, deviceURL, otherScheme(deviceURL)) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	info, profiles, err := s.Probe(ctx, deviceURL, req.Username, req.Password)
	if errors.Is(err, onvif.ErrUnauthorized) {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "the camera rejected the username or password"})
		return
	}
	if err != nil {
		s.Log.Warn("cannot read replacement camera", "device_url", deviceURL, "err", err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "cannot read the camera over ONVIF: " + err.Error()})
		return
	}
	old := cam
	cam.DeviceURL, cam.TLSFingerprint = reachedAt(deviceURL, info)
	if cam.DeviceURL != deviceURL && !s.deviceFree(w, r, cam.ID, cam.DeviceURL) {
		return
	}
	cam.Username, cam.Password = req.Username, req.Password
	cam.Manufacturer, cam.Model, cam.Firmware, cam.Serial = info.Manufacturer, info.Model, info.FirmwareVersion, info.SerialNumber
	if cam.Streams, err = streamsFrom(profiles); err != nil {
		badStreams(w, err)
		return
	}
	if err := s.Store.ReplaceCameraDevice(r.Context(), &cam); err != nil {
		s.internalError(w, "replace camera", err)
		return
	}
	// The devices table shows when, and reads the new device's MAC
	// address and ports again.
	if err := s.Store.NoteDeviceReplaced(r.Context(), cam.ID, time.Now()); err != nil {
		s.Log.Warn("cannot note camera replaced", "camera", cam.ID, "err", err)
	}
	s.checkDeviceSoon(cam.ID)
	oldAddr, _ := deviceAddress(old.DeviceURL)
	newAddr, _ := deviceAddress(cam.DeviceURL)
	s.audit(r, "", "camera.replace", fmt.Sprintf("camera %d (%s): %s %s at %s, now %s %s at %s",
		cam.ID, cam.Name, old.Manufacturer, old.Model, oldAddr, cam.Manufacturer, cam.Model, newAddr))
	if m := s.moveOf(cam.ID); m != nil && m.State != "waiting" {
		// The admin has said where the camera is now.
		s.moves.Delete(cam.ID)
	}
	s.publish(events.CameraChanged, cam.ID, map[string]any{"name": cam.Name, "what": "device"})
	s.syncMedia(r.Context())
	fresh, err := s.Store.Camera(r.Context(), cam.ID)
	if err != nil {
		s.internalError(w, "read camera", err)
		return
	}
	writeJSON(w, http.StatusOK, fresh)
}
