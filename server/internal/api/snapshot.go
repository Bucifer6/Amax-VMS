package api

import (
	"bytes"
	"context"
	"errors"
	"image/jpeg"
	"net/http"
	"strconv"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/analytics"
	"github.com/Bucifer6/amax-vms/server/internal/onvif"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// ONVIFSnapshot takes a still JPEG from the camera's smallest profile, the
// one the server's analytics look at.
func ONVIFSnapshot(ctx context.Context, cam store.Camera) ([]byte, error) {
	if len(cam.Streams) == 0 {
		return nil, errors.New("camera has no video profiles")
	}
	profile := cam.Streams[0]
	for _, s := range cam.Streams {
		if s.Width > 0 && (profile.Width == 0 || s.Width < profile.Width) {
			profile = s
		}
	}
	c := onvif.NewClient(cam.DeviceURL, cam.Username, cam.Password).Pin(cam.TLSFingerprint)
	if err := c.Connect(ctx); err != nil {
		return nil, err
	}
	uri, err := c.SnapshotURI(ctx, profile.ProfileToken)
	if err != nil {
		return nil, err
	}
	return c.Snapshot(ctx, uri)
}

// snapshot sends a still picture from a camera, for drawing analytics
// zones and for saving a picture.
func (s *Server) snapshot(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid camera id"})
		return
	}
	cam, ok := s.cameraOr404(w, r, id)
	if !ok {
		return
	}
	take := s.Snapshot
	if take == nil {
		take = ONVIFSnapshot
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	b, err := take(ctx, cam)
	if err != nil {
		s.Log.Info("snapshot failed", "camera", id, "err", err)
		msg := "the camera did not send a picture"
		if errors.Is(err, onvif.ErrUnauthorized) {
			msg = "the camera rejected its saved username or password"
		}
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": msg})
		return
	}
	ct := http.DetectContentType(b)
	if ct != "image/jpeg" && ct != "image/png" {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "the camera sent something that is not a picture"})
		return
	}
	if covered, err := coverPrivacy(cam, b); err != nil {
		s.Log.Info("snapshot: cannot cover privacy zones", "camera", id, "err", err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "the camera sent a picture the server cannot read"})
		return
	} else if len(covered) > 0 {
		b, ct = covered, "image/jpeg"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Content-Length", strconv.Itoa(len(b)))
	_, _ = w.Write(b)
}

// coverPrivacy covers the camera's privacy zones in a picture it sent, so
// a still never shows what live view hides. It returns the covered JPEG,
// or nothing when the camera has no privacy zones.
func coverPrivacy(cam store.Camera, b []byte) ([]byte, error) {
	if cam.Privacy == nil || len(cam.Privacy.Zones) == 0 {
		return nil, nil
	}
	img, err := analytics.Decode(b)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, analytics.Mask(img, cam.Privacy), &jpeg.Options{Quality: 90}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
