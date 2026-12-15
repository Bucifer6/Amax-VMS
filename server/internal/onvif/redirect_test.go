package onvif

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/outbound"
)

// A camera, or whatever answers at its address, can't send the server
// somewhere else: the ONVIF client follows redirects on the camera only,
// and connects to no other address the outbound rules refuse, such as
// this computer or a cloud metadata service (INPUT-4). The camera's own
// address works whatever it is, as before.
func TestCameraCannotSendTheServerElsewhere(t *testing.T) {
	var hits atomic.Int32
	internal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Write([]byte("secret internal answer"))
	}))
	defer internal.Close()
	cam := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/onvif/device_service":
			http.Redirect(w, r, internal.URL+"/latest/meta-data/", http.StatusTemporaryRedirect)
		case "/moved":
			http.Redirect(w, r, "/onvif/device_service2", http.StatusTemporaryRedirect)
		default:
			w.Header().Set("Content-Type", "application/soap+xml")
			w.Write([]byte(`<Envelope><Body><GetDeviceInformationResponse><Manufacturer>Axis</Manufacturer></GetDeviceInformationResponse></Body></Envelope>`))
		}
	}))
	defer cam.Close()
	// The camera is set up as localhost; the service it points at is
	// 127.0.0.1, another host.
	camURL := strings.Replace(cam.URL, "127.0.0.1", "localhost", 1)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	c := NewClient(camURL+"/onvif/device_service", "admin", "pw")
	if err := c.Connect(ctx); err == nil {
		t.Error("connected through a redirect to another host")
	}
	if _, err := c.Snapshot(ctx, internal.URL+"/snapshot.jpg"); !errors.Is(err, outbound.ErrRefused) {
		t.Errorf("snapshot from another host: %v", err)
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("the other service was called %d times", n)
	}

	// A redirect on the camera itself is still followed.
	c = NewClient(camURL+"/moved", "admin", "pw")
	if info, err := c.DeviceInformation(ctx); err != nil || info.Manufacturer != "Axis" {
		t.Errorf("redirect on the camera: %+v %v", info, err)
	}
}
