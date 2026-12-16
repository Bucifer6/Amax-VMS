package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Bucifer6/amax-vms/server/internal/events"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/onvif"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

type addCameraRequest struct {
	// Address is an IP, host:port or full ONVIF device service URL.
	Address  string `json:"address"`
	Username string `json:"username"`
	Password string `json:"password"`
	// Name is optional; the camera model is used when it is empty.
	Name string `json:"name"`
	// Group is optional, such as "Head office/Car park".
	Group string `json:"group"`
}

// listCameras lists the cameras the user may see. Admins get each camera in
// full; others get a cameraView.
func (s *Server) listCameras(w http.ResponseWriter, r *http.Request) {
	cams, err := s.Store.Cameras(r.Context())
	if err != nil {
		s.internalError(w, "list cameras", err)
		return
	}
	p := who(r)
	cams = visibleCameras(p, cams)
	if p.Role.AtLeast(store.RoleAdmin) {
		writeJSON(w, http.StatusOK, map[string]any{"cameras": cams})
		return
	}
	out := make([]cameraView, len(cams))
	for i, c := range cams {
		out[i] = viewOf(c)
	}
	writeJSON(w, http.StatusOK, map[string]any{"cameras": out})
}

// getCamera returns one camera the user may see: in full for admins, as a
// cameraView for others.
func (s *Server) getCamera(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	cam, ok := s.cameraOr404(w, r, id)
	if !ok {
		return
	}
	if !who(r).Role.AtLeast(store.RoleAdmin) {
		writeJSON(w, http.StatusOK, viewOf(cam))
		return
	}
	writeJSON(w, http.StatusOK, cam)
}

// cameraView is a camera as users below admin see it. It leaves out
// what would let them reach the camera itself, around the server: the
// username the server signs in with, the camera's own address, its
// certificates and its direct stream addresses, and the firmware and
// serial number that help attack it. They watch through the server,
// which applies their limits, privacy areas and the audit log.
type cameraView struct {
	store.Camera
	// These empty fields hide the camera's own with the same JSON names.
	DeviceURL      string       `json:"device_url,omitempty"`
	Username       string       `json:"username,omitempty"`
	TLSFingerprint string       `json:"tls_fingerprint,omitempty"`
	Firmware       string       `json:"firmware,omitempty"`
	Serial         string       `json:"serial,omitempty"`
	Streams        []streamView `json:"streams"`
}

// streamView is a stream without its address on the camera.
type streamView struct {
	store.Stream
	RTSPURL        string `json:"rtsp_url,omitempty"`
	TLSFingerprint string `json:"tls_fingerprint,omitempty"`
}

func viewOf(c store.Camera) cameraView {
	v := cameraView{Camera: c, Streams: make([]streamView, len(c.Streams))}
	for i, st := range c.Streams {
		v.Streams[i] = streamView{Stream: st}
	}
	return v
}

// deleteCamera removes a camera, and the media server stops its streams.
// Its recordings stay, for the server's retention. As that stops it
// recording, it asks for the admin's password again, unless they signed
// in moments ago (confirmIdentity); a password the request carries is
// always checked (confirmTyped), as the app asks for it every time.
func (s *Server) deleteCamera(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	cam, err := s.Store.Camera(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "camera not found"})
		return
	}
	if err != nil {
		s.internalError(w, "read camera", err)
		return
	}
	name := cam.Name
	if !s.confirmTyped(w, r, "remove a camera") {
		return
	}
	err = s.Store.DeleteCamera(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "camera not found"})
		return
	}
	if err != nil {
		s.internalError(w, "delete camera", err)
		return
	}
	s.Log.Info("camera deleted", "id", id)
	s.audit(r, "", "camera.delete", "camera "+strconv.FormatInt(id, 10)+" "+name)
	s.publish(events.CameraRemoved, id, map[string]any{"name": name})
	s.syncMedia(r.Context())
	w.WriteHeader(http.StatusNoContent)
}

// videoDays is how long the server keeps recordings, as cameras without
// a retention of their own and removed cameras do.
func (s *Server) videoDays() int {
	if s.Media != nil {
		return s.Media.Settings().RetentionDays
	}
	return 30
}

// cameraUpdateError answers for an error from changing a camera and
// reports whether there was none.
func (s *Server) cameraUpdateError(w http.ResponseWriter, err error) bool {
	switch {
	case err == nil:
		return true
	case errors.Is(err, store.ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "camera not found"})
	case errors.Is(err, store.ErrBadName), errors.Is(err, store.ErrBadGroup), errors.Is(err, store.ErrBadLocation), errors.Is(err, store.ErrBadRetention), errors.Is(err, store.ErrBadRecordStreams), errors.Is(err, store.ErrBadRecordMode), errors.Is(err, store.ErrBadSchedule), errors.Is(err, store.ErrBadAnalytics), errors.Is(err, store.ErrBadTemplate), errors.Is(err, store.ErrBadTurn):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	default:
		s.internalError(w, "update camera", err)
	}
	return false
}

// updateCamera renames a camera or moves it to another group, or changes
// how it records. A change that keeps less of its video (see
// store.KeepsLessVideo) asks for the admin's password again, unless they
// signed in moments ago (confirmIdentity).
func (s *Server) updateCamera(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req struct {
		Name          *string `json:"name"`
		Group         *string `json:"group"`
		Location      *string `json:"location"`
		RecordingOff  *bool   `json:"recording_off"`
		RecordStreams *string `json:"record_streams"`
		RecordMode    *string `json:"record_mode"`
		PreEvent      *int    `json:"pre_event_seconds"`
		PostEvent     *int    `json:"post_event_seconds"`
		RetentionDays *int    `json:"retention_days"`
		KeepAllDays   *int    `json:"keep_all_days"`
		// RecordSchedule is null to record all the time, or a weekly window.
		RecordSchedule json.RawMessage `json:"record_schedule"`
		// RecordTemplate names a recording schedule; "" uses RecordSchedule.
		RecordTemplate *string `json:"record_template"`
		// Analytics is null to turn the server's analytics off.
		Analytics json.RawMessage `json:"analytics"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	before, err := s.Store.Camera(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "camera not found"})
		return
	}
	if err != nil {
		s.internalError(w, "read camera", err)
		return
	}
	up := store.CameraUpdate{
		Name: req.Name, Group: req.Group, Location: req.Location, RecordingOff: req.RecordingOff, RecordStreams: req.RecordStreams, RetentionDays: req.RetentionDays,
		KeepAllDays: req.KeepAllDays, RecordTemplate: req.RecordTemplate,
		RecordMode: req.RecordMode, PreEventSeconds: req.PreEvent, PostEventSeconds: req.PostEvent,
	}
	if req.RecordSchedule != nil {
		up.SetSchedule = true
		if string(req.RecordSchedule) != "null" {
			up.Schedule = &store.RuleSchedule{}
			if err := json.Unmarshal(req.RecordSchedule, up.Schedule); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": store.ErrBadSchedule.Error()})
				return
			}
		}
	}
	if req.Analytics != nil {
		up.SetAnalytics = true
		if string(req.Analytics) != "null" {
			// Fields left out keep their stored values, so an older app's
			// save doesn't reset the ones it doesn't know.
			if up.Analytics, err = store.PatchAnalytics(before.Analytics, req.Analytics); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": store.ErrBadAnalytics.Error()})
				return
			}
		}
	}
	// What would be refused anyway is, before the password is asked for.
	after, err := s.Store.CameraAfterUpdate(r.Context(), before, up)
	if !s.cameraUpdateError(w, err) {
		return
	}
	if store.KeepsLessVideo(before, after, s.videoDays()) && !s.confirmIdentity(w, r, "", "", "keep less video") {
		return
	}
	cam, err := s.Store.UpdateCamera(r.Context(), id, up)
	if !s.cameraUpdateError(w, err) {
		return
	}
	if cam.RecordingOff != before.RecordingOff || cam.RecordStreams != before.RecordStreams || up.SetSchedule || cam.RecordTemplate != before.RecordTemplate || cam.RecordMode != before.RecordMode {
		// MediaMTX starts or stops recording when its configuration changes.
		s.syncMedia(r.Context())
	}
	schedule := "always"
	if sc := cam.RecordSchedule; sc != nil {
		schedule = fmt.Sprintf("days %v %s-%s", sc.Days, sc.From, sc.To)
	}
	if cam.RecordTemplate != "" {
		schedule = fmt.Sprintf("%q", cam.RecordTemplate)
	}
	analytics := "off"
	if a := cam.Analytics; a != nil {
		off := 0
		for _, r := range a.Rules {
			if r.Off {
				off++
			}
		}
		analytics = fmt.Sprintf("motion %t sensitivity %d threshold %d motion seconds %d zones %d ignored %d objects %t detection sensitivity %d targets %v rules %d (%d off)", a.Motion, a.Sensitivity, a.Threshold, a.MotionSeconds, len(a.Zones), len(a.IgnoreZones), a.Objects, a.DetectSensitivity, a.Targets, len(a.Rules), off)
	}
	s.audit(r, "", "camera.update", fmt.Sprintf("camera %d: name %q, group %q, location %q, recording off %t, records %s, %s, schedule %s, retention %d days, keep all %d days, analytics %s",
		cam.ID, cam.Name, cam.Group, cam.Location, cam.RecordingOff, recordStreamsText(cam.RecordStreams), recordModeText(cam), schedule, cam.RetentionDays, cam.KeepAllDays, analytics))
	s.publish(events.CameraChanged, cam.ID, map[string]any{
		"name": cam.Name, "group": cam.Group, "location": cam.Location, "recording_off": cam.RecordingOff, "record_streams": cam.RecordStreams, "retention_days": cam.RetentionDays,
		"keep_all_days": cam.KeepAllDays, "record_schedule": cam.RecordSchedule, "record_template": cam.RecordTemplate, "analytics": cam.Analytics,
		"record_mode": cam.RecordMode, "pre_event_seconds": cam.PreEventSeconds, "post_event_seconds": cam.PostEventSeconds,
	})
	writeJSON(w, http.StatusOK, cam)
}

// recordModeText says what video a camera keeps, for the audit log.
func recordModeText(c store.Camera) string {
	switch c.RecordMode {
	case store.RecordMotion:
		return fmt.Sprintf("on motion (%s before, %s after)", c.PreEvent(), c.PostEvent())
	case store.RecordDetections:
		return fmt.Sprintf("on detections (%s before, %s after)", c.PreEvent(), c.PostEvent())
	}
	return "all the time"
}

// recordStreamsText says which streams a camera records, for the audit log.
func recordStreamsText(v string) string {
	switch v {
	case "hi":
		return "main stream only"
	}
	return "both streams"
}

// addCamera adds an ONVIF camera by its address: the server signs in, reads
// its details and streams, and saves it to record on motion. A camera
// already added is refused.
func (s *Server) addCamera(w http.ResponseWriter, r *http.Request) {
	var req addCameraRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	cam, status, msg := s.addCameraFrom(r, req)
	if msg != "" {
		writeJSON(w, status, map[string]string{"error": msg})
		return
	}
	writeJSON(w, http.StatusCreated, cam)
}

// addCameraFrom adds the camera req describes, as addCamera. When it
// can't, it returns the HTTP status and why.
func (s *Server) addCameraFrom(r *http.Request, req addCameraRequest) (store.Camera, int, string) {
	req.Address = strings.TrimSpace(req.Address)
	if req.Address == "" {
		return store.Camera{}, http.StatusBadRequest, "address is required"
	}
	deviceURL := onvif.DeviceURLForHost(req.Address)

	exists, err := s.Store.HasDeviceURL(r.Context(), deviceURL)
	if err == nil && !exists {
		exists, err = s.Store.HasDeviceURL(r.Context(), otherScheme(deviceURL))
	}
	if err != nil {
		s.Log.Error("check camera", "err", err)
		return store.Camera{}, http.StatusInternalServerError, "check camera failed"
	}
	if exists {
		return store.Camera{}, http.StatusConflict, "this camera has already been added"
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	info, profiles, err := s.Probe(ctx, deviceURL, req.Username, req.Password)
	if errors.Is(err, onvif.ErrUnauthorized) {
		return store.Camera{}, http.StatusUnprocessableEntity, "the camera rejected the username or password"
	}
	if err != nil {
		s.Log.Warn("cannot read camera", "device_url", deviceURL, "err", err)
		return store.Camera{}, http.StatusBadGateway, "cannot read the camera over ONVIF: " + err.Error()
	}

	group, err := store.CleanGroup(req.Group)
	if err != nil {
		return store.Camera{}, http.StatusBadRequest, err.Error()
	}
	deviceURL, fingerprint := reachedAt(deviceURL, info)
	cam := store.Camera{
		Group:          group,
		Name:           strings.TrimSpace(req.Name),
		DeviceURL:      deviceURL,
		TLSFingerprint: fingerprint,
		Username:       req.Username,
		Password:       req.Password,
		Manufacturer:   info.Manufacturer,
		Model:          info.Model,
		Firmware:       info.FirmwareVersion,
		Serial:         info.SerialNumber,
	}
	if cam.Name == "" {
		cam.Name = strings.TrimSpace(info.Manufacturer + " " + info.Model)
	}
	if cam.Streams, err = streamsFrom(profiles); err != nil {
		return store.Camera{}, http.StatusBadGateway, noStreamsText(err)
	}
	// New cameras record on motion, at full resolution only.
	store.NewCameraDefaults(&cam)
	if err := s.Store.AddCamera(r.Context(), &cam); err != nil {
		s.Log.Error("save camera", "err", err)
		return store.Camera{}, http.StatusInternalServerError, "save camera failed"
	}
	cam.Secure = cam.Encryption()
	s.Log.Info("camera added", "id", cam.ID, "model", cam.Model, "streams", len(cam.Streams), "control", cam.Secure.Control, "video", cam.Secure.Video)
	s.audit(r, "", "camera.add", "camera "+strconv.FormatInt(cam.ID, 10)+" "+cam.Name)
	s.publish(events.CameraAdded, cam.ID, map[string]any{"name": cam.Name, "model": cam.Model})
	s.syncMedia(r.Context())
	// Its MAC address and ports, for the devices table.
	s.checkDeviceSoon(cam.ID)
	return cam, 0, ""
}

// pathID reads the {id} in the path. It answers 400 and returns false when
// that is not a positive number.
func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid id"})
		return 0, false
	}
	return id, true
}

// internalError logs err and answers 500 with "<what> failed", keeping
// the details out of the answer.
func (s *Server) internalError(w http.ResponseWriter, what string, err error) {
	s.Log.Error(what, "err", err)
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": what + " failed"})
}
