package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/events"
	"github.com/Bucifer6/amax-vms/server/internal/onvif"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// Encrypted camera links. When a camera is added the server tries HTTPS
// for ONVIF and RTSPS for video, pins the certificates the camera shows,
// and falls back to plain HTTP and RTSP for cameras that can't do TLS.
// ONVIF passwords are never sent in plain text either way (WS-Security
// digest), and MediaMTX answers RTSP digest challenges, not basic ones,
// whenever a camera offers digest.

// ProbeCamera is the production ProbeFunc, using the ONVIF client. It
// prefers HTTPS and RTSPS when the camera offers them.
func ProbeCamera(ctx context.Context, deviceURL, username, password string) (onvif.DeviceInfo, []onvif.Profile, error) {
	if secure := onvif.HTTPSDeviceURL(deviceURL); secure != "" {
		tctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		info, profiles, err := probe(tctx, secure, "", username, password)
		cancel()
		if err == nil {
			return info, profiles, nil
		}
		if errors.Is(err, onvif.ErrUnauthorized) {
			return onvif.DeviceInfo{}, nil, err
		}
		// No HTTPS (or broken ONVIF over it): plain HTTP below.
	}
	return probe(ctx, deviceURL, "", username, password)
}

func probe(ctx context.Context, deviceURL, pinned, username, password string) (onvif.DeviceInfo, []onvif.Profile, error) {
	c := onvif.NewClient(deviceURL, username, password).Pin(pinned)
	if err := c.Connect(ctx); err != nil {
		return onvif.DeviceInfo{}, nil, err
	}
	info, err := c.DeviceInformation(ctx)
	if err != nil {
		return onvif.DeviceInfo{}, nil, err
	}
	profiles, err := c.Profiles(ctx)
	if err != nil {
		return onvif.DeviceInfo{}, nil, err
	}
	info.DeviceURL = deviceURL
	if c.Secure() {
		info.Fingerprint = c.SeenFingerprint()
	}
	secureProfiles(ctx, c, profiles)
	return info, profiles, nil
}

// secureProfiles switches each profile to RTSPS when the camera offers it
// and really answers RTSP over TLS there.
func secureProfiles(ctx context.Context, c *onvif.Client, profiles []onvif.Profile) {
	for i := range profiles {
		u, err := c.SecureStreamURI(ctx, profiles[i].Token)
		if err != nil {
			if i == 0 {
				return // no Media2 or no RTSPS: the camera won't have it for others
			}
			continue
		}
		fp, err := onvif.CheckRTSPS(ctx, u, "")
		if err != nil {
			continue
		}
		profiles[i].StreamURI, profiles[i].Fingerprint = u, fp
	}
}

// streamsFrom turns probed profiles into a camera's streams.
func streamsFrom(profiles []onvif.Profile) []store.Stream {
	var out []store.Stream
	for _, p := range profiles {
		out = append(out, store.Stream{
			ProfileToken: p.Token, Name: p.Name, Encoding: p.Encoding,
			Width: p.Width, Height: p.Height, FrameRate: p.FrameRate, BitrateKbps: p.Bitrate,
			RTSPURL: p.StreamURI, TLSFingerprint: p.Fingerprint,
		})
	}
	return out
}

// reachedAt is where a probe found the camera: the address it asked for,
// unless the camera answered on HTTPS instead.
func reachedAt(asked string, info onvif.DeviceInfo) (string, string) {
	if info.DeviceURL != "" {
		return info.DeviceURL, info.Fingerprint
	}
	return asked, ""
}

// SecureCamera tries to move one camera to encrypted links: HTTPS for
// ONVIF and RTSPS for its streams. With video false it moves its video
// back to plain RTSP instead (for a camera whose RTSPS misbehaves). It
// saves what changed and reports whether anything did.
func SecureCamera(ctx context.Context, db *store.Store, cam store.Camera, video bool) (store.Camera, bool, error) {
	deviceURL, fp := cam.DeviceURL, cam.TLSFingerprint
	c := onvif.NewClient(deviceURL, cam.Username, cam.Password).Pin(fp)
	if secure := onvif.HTTPSDeviceURL(deviceURL); secure != "" {
		sc := onvif.NewClient(secure, cam.Username, cam.Password)
		tctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		err := sc.Connect(tctx)
		if err == nil {
			_, err = sc.DeviceInformation(tctx)
		}
		cancel()
		if err == nil {
			c, deviceURL, fp = sc, secure, sc.SeenFingerprint()
		}
	}
	if err := c.Connect(ctx); err != nil {
		return cam, false, err
	}
	if c.Secure() && fp == "" {
		fp = c.SeenFingerprint() // an HTTPS address typed in before pinning
	}
	profiles, err := c.Profiles(ctx)
	if err != nil {
		return cam, false, err
	}
	if video {
		secureProfiles(ctx, c, profiles)
	}
	byToken := map[string]onvif.Profile{}
	for _, p := range profiles {
		byToken[p.Token] = p
	}
	changed := deviceURL != cam.DeviceURL || fp != cam.TLSFingerprint || cam.PlainVideo == video
	streams := make([]store.Stream, 0, len(cam.Streams))
	for _, st := range cam.Streams {
		p, ok := byToken[st.ProfileToken]
		if !ok {
			continue
		}
		if p.StreamURI != st.RTSPURL || p.Fingerprint != st.TLSFingerprint {
			st.RTSPURL, st.TLSFingerprint = p.StreamURI, p.Fingerprint
			changed = true
		}
		streams = append(streams, st)
	}
	if !changed {
		return cam, false, nil
	}
	if err := db.SetCameraSecurity(ctx, cam.ID, deviceURL, fp, !video, streams); err != nil {
		return cam, false, err
	}
	fresh, err := db.Camera(ctx, cam.ID)
	return fresh, true, err
}

// SecureCameras tries every camera still on a plain link once, so
// cameras added before this release move to HTTPS and RTSPS where they
// can. Cameras that can't stay as they are.
func (s *Server) SecureCameras(ctx context.Context) {
	cams, err := s.Store.Cameras(ctx)
	if err != nil {
		s.Log.Warn("cannot check camera encryption", "err", err)
		return
	}
	changedAny := false
	for _, cam := range cams {
		e := cam.Encryption()
		if e.Control == "https" && cam.TLSFingerprint != "" && (e.Video == "rtsps" || cam.PlainVideo) {
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, 40*time.Second)
		fresh, changed, err := SecureCamera(cctx, s.Store, cam, !cam.PlainVideo)
		cancel()
		if err != nil {
			s.Log.Info("camera encryption unchanged", "camera", cam.ID, "reason", err)
			continue
		}
		if changed {
			changedAny = true
			s.Log.Info("camera link encrypted", "camera", cam.ID, "control", fresh.Secure.Control, "video", fresh.Secure.Video)
		}
	}
	if changedAny {
		s.syncMedia(ctx)
	}
}

// setCameraEncryption answers POST /api/v1/cameras/{id}/encryption:
// {"video": true} checks the camera again and uses HTTPS and RTSPS where
// it can; {"video": false} moves its video back to plain RTSP, for a
// camera whose RTSPS doesn't work well. ONVIF stays on HTTPS when the
// camera has it either way.
func (s *Server) setCameraEncryption(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	req := struct {
		Video *bool `json:"video"`
	}{}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	video := req.Video == nil || *req.Video
	cam, ok := s.cameraOr404(w, r, id)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	fresh, changed, err := SecureCamera(ctx, s.Store, cam, video)
	if errors.Is(err, onvif.ErrUnauthorized) {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "the camera rejected the username or password"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "cannot reach the camera: " + err.Error()})
		return
	}
	if changed {
		s.audit(r, "", "camera.encryption", "camera "+strconv.FormatInt(id, 10)+": control "+fresh.Secure.Control+", video "+fresh.Secure.Video)
		s.publish(events.CameraChanged, id, map[string]any{"name": fresh.Name, "what": "encryption"})
		s.syncMedia(r.Context())
	}
	writeJSON(w, http.StatusOK, fresh)
}

// otherScheme gives the same device URL over the other of HTTP and
// HTTPS, to spot a camera added twice.
func otherScheme(deviceURL string) string {
	if rest, ok := strings.CutPrefix(deviceURL, "http://"); ok {
		return "https://" + rest
	}
	if rest, ok := strings.CutPrefix(deviceURL, "https://"); ok {
		return "http://" + rest
	}
	return ""
}
