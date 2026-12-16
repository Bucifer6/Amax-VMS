package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/events"
	"github.com/Bucifer6/amax-vms/server/internal/onvif"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// How often and how long the server looks for a camera after changing its
// network settings. Tests shorten them.
var (
	followEvery = 5 * time.Second
	followFor   = 4 * time.Minute
)

// CameraNetwork reads and changes a camera's IP settings.
type CameraNetwork interface {
	NetworkSettings(ctx context.Context, cam store.Camera) (onvif.NetworkSettings, error)
	// SetNetwork changes the settings from old to want and reports whether
	// the camera must restart for them to take effect.
	SetNetwork(ctx context.Context, cam store.Camera, old, want onvif.NetworkSettings) (bool, error)
}

// NetworkSettings reads the camera's IP settings over ONVIF.
func (o ONVIFDevices) NetworkSettings(ctx context.Context, cam store.Camera) (onvif.NetworkSettings, error) {
	c, err := o.client(ctx, cam)
	if err != nil {
		return onvif.NetworkSettings{}, err
	}
	return c.Network(ctx)
}

// SetNetwork changes the camera's IP settings over ONVIF.
func (o ONVIFDevices) SetNetwork(ctx context.Context, cam store.Camera, old, want onvif.NetworkSettings) (bool, error) {
	c, err := o.client(ctx, cam)
	if err != nil {
		return false, err
	}
	return c.SetNetwork(ctx, old, want)
}

func (s *Server) network() CameraNetwork {
	if n, ok := s.devices().(CameraNetwork); ok {
		return n
	}
	return ONVIFDevices{}
}

// networkMove is how the server is getting on finding a camera again
// after its network settings changed.
type networkMove struct {
	// State is "waiting" while it looks, "done" once it found the camera
	// and "lost" if it gave up; "unconfirmed" if it gave up although a
	// device took the camera's login, because the device did not show it
	// is the same camera (sameCamera). Address is then that device's.
	State   string    `json:"state"`
	Address string    `json:"address"`
	Message string    `json:"message"`
	Since   time.Time `json:"since"`
}

type networkReply struct {
	Settings *onvif.NetworkSettings `json:"settings"`
	Error    string                 `json:"error,omitempty"`
	Move     *networkMove           `json:"move,omitempty"`
}

func (s *Server) moveOf(id int64) *networkMove {
	if v, ok := s.moves.Load(id); ok {
		m := v.(networkMove)
		return &m
	}
	return nil
}

// getCameraNetwork returns a camera's network settings as the camera reports
// them, and how a move to a new address is going.
func (s *Server) getCameraNetwork(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	cam, ok := s.cameraOr404(w, r, id)
	if !ok {
		return
	}
	out := networkReply{Move: s.moveOf(id)}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	n, err := s.network().NetworkSettings(ctx, cam)
	if err != nil {
		out.Error = deviceError(err)
	} else {
		out.Settings = &n
	}
	writeJSON(w, http.StatusOK, out)
}

// putCameraNetwork changes a camera's network settings. When that moves the
// camera, the server follows it to its new address (status moving), as GET
// .../network then shows.
func (s *Server) putCameraNetwork(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var want onvif.NetworkSettings
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&want); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	cam, ok := s.cameraOr404(w, r, id)
	if !ok {
		return
	}
	if m := s.moveOf(id); m != nil && m.State == "waiting" {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "the server is still looking for the camera after the last change"})
		return
	}
	want.Address = strings.TrimSpace(want.Address)
	want.Gateway = strings.TrimSpace(want.Gateway)
	dns := []string{}
	for _, d := range want.DNS {
		if d = strings.TrimSpace(d); d != "" {
			dns = append(dns, d)
		}
	}
	want.DNS = dns
	if !want.DHCP {
		// A fixed address has its DNS servers typed in too.
		want.DNSFromDHCP = false
	}
	if err := onvif.CheckNetwork(want); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	old, err := s.network().NetworkSettings(ctx, cam)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": deviceError(err)})
		return
	}
	want.Interface, want.Name, want.MAC = old.Interface, old.Name, old.MAC
	moved := want.DHCP != old.DHCP || (!want.DHCP && want.Address != old.Address)
	if !want.DHCP && want.Address != old.Address {
		taken, err := s.addressTaken(r.Context(), cam.ID, want.Address)
		if err != nil {
			s.internalError(w, "check address", err)
			return
		}
		if taken {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "another camera in the system already uses " + want.Address})
			return
		}
	}
	if want.DHCP && !old.DHCP && cam.Serial == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "the camera gave no serial number, so the server could not find it again on a new address: give it a fixed address instead"})
		return
	}
	reboot, err := s.network().SetNetwork(ctx, cam, old, want)
	if err != nil {
		s.Log.Warn("camera network change failed", "camera", cam.ID, "err", err)
		msg := deviceError(err)
		if !errors.Is(err, onvif.ErrUnauthorized) && !errors.Is(err, context.DeadlineExceeded) {
			msg = "the camera refused the change: " + err.Error()
		}
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": msg})
		return
	}
	if reboot {
		// The camera asked for a restart; it may already be going.
		_ = s.devices().Reboot(ctx, cam)
	}
	s.audit(r, "", "camera.network", fmt.Sprintf("camera %d (%s): %s", cam.ID, cam.Name, describeNetwork(old, want)))
	// The video and control addresses follow the camera: the server finds
	// it at its new address and reads its streams again.
	reach := moved || reboot || want.HTTPPort != old.HTTPPort || want.HTTPSPort != old.HTTPSPort || want.RTSPPort != old.RTSPPort
	status, address := "changed", want.Address
	if want.DHCP {
		address = ""
	}
	if reach {
		status = "moving"
		target := ""
		if !want.DHCP {
			target = onvif.MovedDeviceURL(cam.DeviceURL, old, want)
		}
		s.startFollow(cam, target, old.MAC)
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": status, "address": address, "reboot": reboot})
}

// describeNetwork says what changed, for the audit log.
func describeNetwork(old, want onvif.NetworkSettings) string {
	var parts []string
	switch {
	case want.DHCP && !old.DHCP:
		parts = append(parts, "address from DHCP")
	case !want.DHCP && (old.DHCP || want.Address != old.Address || want.Prefix != old.Prefix):
		parts = append(parts, fmt.Sprintf("address %s/%d (was %s/%d)", want.Address, want.Prefix, old.Address, old.Prefix))
	}
	if !want.DHCP && want.Gateway != old.Gateway {
		parts = append(parts, "gateway "+want.Gateway)
	}
	if want.DNSFromDHCP != old.DNSFromDHCP || !slices.Equal(want.DNS, old.DNS) {
		if want.DNSFromDHCP {
			parts = append(parts, "DNS from DHCP")
		} else {
			parts = append(parts, "DNS "+strings.Join(want.DNS, ", "))
		}
	}
	for _, p := range []struct {
		name     string
		from, to int
	}{{"HTTP", old.HTTPPort, want.HTTPPort}, {"HTTPS", old.HTTPSPort, want.HTTPSPort}, {"RTSP", old.RTSPPort, want.RTSPPort}} {
		if p.to != 0 && p.to != p.from {
			parts = append(parts, fmt.Sprintf("%s port %d", p.name, p.to))
		}
	}
	if len(parts) == 0 {
		return "no change"
	}
	return strings.Join(parts, ", ")
}

// addressTaken reports whether another camera is reached at this host.
func (s *Server) addressTaken(ctx context.Context, id int64, host string) (bool, error) {
	cams, err := s.Store.Cameras(ctx)
	if err != nil {
		return false, err
	}
	for _, c := range cams {
		if h, _ := deviceAddress(c.DeviceURL); c.ID != id && h == host {
			return true, nil
		}
	}
	return false, nil
}

// startFollow looks for the camera after a network change: at target, or,
// when target is empty (it now asks DHCP for an address), among the
// cameras on the network with its serial number. Once found, the server
// saves where it is and reads its streams again. mac is the camera's
// network card before the change.
func (s *Server) startFollow(cam store.Camera, target, mac string) {
	addr, _ := deviceAddress(target)
	s.moves.Store(cam.ID, networkMove{State: "waiting", Address: addr, Since: time.Now().UTC(),
		Message: "Waiting for the camera to answer at its new settings"})
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), followFor)
		defer cancel()
		tick := time.NewTicker(followEvery)
		defer tick.Stop()
		unsure := "" // a device that took the login but isn't shown to be the camera
		for {
			// Wait first: the camera takes a moment to apply the change.
			select {
			case <-ctx.Done():
				if unsure != "" {
					s.Log.Warn("camera not confirmed after network change", "camera", cam.ID, "answered", unsure)
					if s.Store != nil {
						_ = s.Store.Audit(context.Background(), "server", "camera.network_unconfirmed",
							fmt.Sprintf("camera %d (%s): %s took its login but did not show it is the same camera", cam.ID, cam.Name, unsure), "")
					}
					s.moves.Store(cam.ID, networkMove{State: "unconfirmed", Address: unsure, Since: time.Now().UTC(),
						Message: unconfirmedMessage(unsure)})
					// The site logs keep it as a warning of the camera.
					s.publish(events.CameraChanged, cam.ID, map[string]any{"name": cam.Name, "what": "network_unconfirmed",
						"message": unconfirmedMessage(unsure)})
					return
				}
				where := addr
				if where == "" {
					where = "a new address from DHCP"
				}
				s.Log.Warn("camera not found after network change", "camera", cam.ID, "at", where)
				if s.Store != nil {
					_ = s.Store.Audit(context.Background(), "server", "camera.network_lost",
						fmt.Sprintf("camera %d (%s) did not answer at %s", cam.ID, cam.Name, where), "")
				}
				lost := "The camera did not answer at " + where + ". Check it is on the network, then enter its address with Replace."
				s.moves.Store(cam.ID, networkMove{State: "lost", Address: addr, Since: time.Now().UTC(), Message: lost})
				s.publish(events.CameraChanged, cam.ID, map[string]any{"name": cam.Name, "what": "network_lost", "message": lost})
				return
			case <-tick.C:
			}
			fresh, ok, other := s.findMoved(ctx, cam, target, mac)
			if ok {
				addr, _ := deviceAddress(fresh.DeviceURL)
				s.moves.Store(cam.ID, networkMove{State: "done", Address: addr, Since: time.Now().UTC(),
					Message: "The camera answered at " + addr})
				return
			}
			if other != "" {
				unsure = other
			}
		}
	}()
}

// unconfirmedMessage tells an admin that a device took a camera's login
// after a network change, but the server didn't move the camera to it.
func unconfirmedMessage(addr string) string {
	return "A device at " + addr + " took the camera's login, but did not show it is the same camera: its serial number or network card did not match. " +
		"The server has not moved the camera there. Check that it is the camera, then enter its address with Replace."
}

// findMoved tries once to reach the camera after a network change. If a
// device took the camera's login but did not show it is the camera, it
// reports that device's address.
func (s *Server) findMoved(ctx context.Context, cam store.Camera, target, mac string) (_ store.Camera, found bool, unsure string) {
	try := func(deviceURL string) (store.Camera, bool) {
		pctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		info, profiles, err := s.Probe(pctx, deviceURL, cam.Username, cam.Password)
		if err != nil || len(profiles) == 0 {
			return store.Camera{}, false
		}
		if cam.Serial != "" && info.SerialNumber != "" && info.SerialNumber != cam.Serial {
			// Something else answers there.
			return store.Camera{}, false
		}
		if !s.sameCamera(pctx, cam, mac, deviceURL, info) {
			unsure, _ = deviceAddress(deviceURL)
			return store.Camera{}, false
		}
		fresh, err := s.repoint(ctx, cam, deviceURL, info, profiles)
		return fresh, err == nil
	}
	if target != "" {
		fresh, ok := try(target)
		return fresh, ok, unsure
	}
	if s.Discover == nil {
		return store.Camera{}, false, ""
	}
	devices, err := s.Discover(ctx, 3*time.Second)
	if err != nil {
		return store.Camera{}, false, ""
	}
	for _, d := range devices {
		for _, x := range d.XAddrs {
			if h, _ := deviceAddress(x); h == "" {
				continue
			} else if taken, _ := s.addressTaken(ctx, cam.ID, h); taken {
				continue
			}
			// Only the right serial number matches: see try.
			if cam.Serial == "" {
				continue
			}
			if fresh, ok := try(x); ok {
				return fresh, true, ""
			}
		}
	}
	return store.Camera{}, false, unsure
}

// sameCamera reports whether a device that took the camera's login at
// deviceURL showed it is the same camera: it gives the serial number the
// camera gave, or, for a camera that gave none, it has the same network
// card (mac, as read before the change). Both are read over ONVIF, which
// sends the password only as a digest; the video and snapshot links,
// which may send it plainly (RTSP and HTTP basic), go to the new address
// only once it matches.
func (s *Server) sameCamera(ctx context.Context, cam store.Camera, mac, deviceURL string, info onvif.DeviceInfo) bool {
	if cam.Serial != "" {
		return strings.TrimSpace(info.SerialNumber) == strings.TrimSpace(cam.Serial)
	}
	if hwAddr(mac) == "" {
		return false
	}
	there := cam
	there.DeviceURL, there.TLSFingerprint = reachedAt(deviceURL, info)
	n, err := s.network().NetworkSettings(ctx, there)
	return err == nil && hwAddr(n.MAC) == hwAddr(mac)
}

// hwAddr is a network card's hardware address in one spelling.
func hwAddr(mac string) string {
	return strings.NewReplacer(":", "", "-", "", ".", "").Replace(strings.ToLower(strings.TrimSpace(mac)))
}

// repoint saves a camera's new address and streams, keeping everything
// else about it.
func (s *Server) repoint(ctx context.Context, cam store.Camera, deviceURL string, info onvif.DeviceInfo, profiles []onvif.Profile) (store.Camera, error) {
	old := cam
	cam.DeviceURL, cam.TLSFingerprint = reachedAt(deviceURL, info)
	cam.Manufacturer, cam.Model, cam.Firmware, cam.Serial = info.Manufacturer, info.Model, info.FirmwareVersion, info.SerialNumber
	streams, err := streamsFrom(profiles)
	if err != nil {
		return cam, err
	}
	cam.Streams = streams
	if err := s.Store.ReplaceCameraDevice(ctx, &cam); err != nil {
		s.Log.Error("cannot save camera's new address", "camera", cam.ID, "err", err)
		return cam, err
	}
	if old.PlainVideo {
		// Replacing clears the admin's choice of plain video; keep it.
		_ = s.Store.SetCameraSecurity(ctx, cam.ID, cam.DeviceURL, cam.TLSFingerprint, true, cam.Streams)
	}
	oldAddr, _ := deviceAddress(old.DeviceURL)
	newAddr, _ := deviceAddress(cam.DeviceURL)
	s.Log.Info("camera found after network change", "camera", cam.ID, "was", oldAddr, "now", newAddr)
	s.publish(events.CameraChanged, cam.ID, map[string]any{"name": cam.Name, "what": "network"})
	s.syncMedia(ctx)
	fresh, err := s.Store.Camera(ctx, cam.ID)
	if err != nil {
		return cam, err
	}
	return fresh, nil
}
