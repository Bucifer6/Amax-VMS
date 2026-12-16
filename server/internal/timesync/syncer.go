// Package timesync keeps cameras' clocks on the server's clock: it serves
// NTP to cameras that can use it and sets the others directly over ONVIF,
// on adding a camera and then on a schedule, and records how far each
// camera's clock was out.
package timesync

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"slices"
	"sync"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/events"
	"github.com/Bucifer6/amax-vms/server/internal/onvif"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// ClockSet is published when the server corrected a camera's clock.
const ClockSet = "camera.clock_set"

// NTPStatus says whether cameras can set their clocks from this computer.
type NTPStatus struct {
	// Serving is true when something answers NTP on this computer.
	Serving bool `json:"serving"`
	// By is "amaxvms" when the server's own NTP service answers, "system"
	// when another service on the computer does (such as Windows Time or
	// chrony), "" when none.
	By string `json:"by"`
	// Port is the UDP port NTP is answered on; cameras only use 123.
	Port int `json:"port"`
	// Error says why the server's own NTP service is not running.
	Error string `json:"error,omitempty"`
}

// Syncer checks and corrects camera clocks.
type Syncer struct {
	Store *store.Store
	Log   *slog.Logger
	// Bus, when set, starts a check of new and changed cameras and carries
	// ClockSet events.
	Bus *events.Bus
	// NTP is the server's own NTP service; nil when it is off or could not
	// open its port.
	NTP *NTPServer
	// NTPError is why NTP is nil, for the status page.
	NTPError string
	// SystemNTP is where to look for another NTP service on this computer
	// when NTP is nil; empty: 127.0.0.1:123.
	SystemNTP string
	// Location is the server's time zone; nil uses time.Local.
	Location *time.Location
	// Now is the server's clock; nil uses time.Now.
	Now func() time.Time

	mu       sync.Mutex
	ntpFails map[int64]time.Time // cameras that would not use our NTP
	busy     map[int64]bool
	system   NTPStatus
	systemAt time.Time
	kick     chan struct{}
}

func (s *Syncer) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Syncer) loc() *time.Location {
	if s.Location != nil {
		return s.Location
	}
	return time.Local
}

// ServerZone is the server's time zone as cameras are given it.
func (s *Syncer) ServerZone() (name, posix string) {
	posix, _ = PosixTZ(s.loc(), s.now())
	return ZoneName(s.loc()), posix
}

// NTPStatus says whether cameras can use this computer as their NTP
// server.
func (s *Syncer) NTPStatus(ctx context.Context) NTPStatus {
	if s.NTP != nil {
		if a, ok := s.NTP.LocalAddr().(*net.UDPAddr); ok {
			return NTPStatus{Serving: true, By: "amaxvms", Port: a.Port}
		}
	}
	s.mu.Lock()
	if !s.systemAt.IsZero() && s.now().Sub(s.systemAt) < 5*time.Minute {
		st := s.system
		s.mu.Unlock()
		return st
	}
	s.mu.Unlock()
	st := NTPStatus{Error: s.NTPError}
	addr := s.SystemNTP
	if addr == "" {
		addr = "127.0.0.1:123"
	}
	qctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if _, err := Query(qctx, addr); err == nil {
		st.Serving, st.By = true, "system"
		if _, p, err := net.SplitHostPort(addr); err == nil {
			fmt.Sscan(p, &st.Port)
		}
	}
	s.mu.Lock()
	s.system, s.systemAt = st, s.now()
	s.mu.Unlock()
	return st
}

// Run checks every camera at start and then on the configured interval,
// and checks a camera soon after it is added or moved to another device.
func (s *Syncer) Run(ctx context.Context) {
	s.mu.Lock()
	if s.kick == nil {
		s.kick = make(chan struct{}, 1)
	}
	kick := s.kick
	s.mu.Unlock()
	var changed <-chan events.Event
	if s.Bus != nil {
		ch, stop := s.Bus.Subscribe(64)
		defer stop()
		changed = ch
	}
	// Give the cameras a moment after the server starts.
	next := time.NewTimer(20 * time.Second)
	defer next.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-kick:
			next.Reset(0)
		case e, ok := <-changed:
			if !ok {
				changed = nil
				continue
			}
			if e.CameraID == 0 || !(e.Type == events.CameraAdded || (e.Type == events.CameraChanged && (e.Data["what"] == "device" || e.Data["what"] == "password"))) {
				continue
			}
			id := e.CameraID
			go func() {
				// Let the camera's other set-up finish first.
				select {
				case <-ctx.Done():
					return
				case <-time.After(5 * time.Second):
				}
				if cam, err := s.Store.Camera(ctx, id); err == nil {
					s.SyncCamera(ctx, cam)
				}
			}()
		case <-next.C:
			s.SyncAll(ctx)
			set, err := s.Store.TimeSync(ctx)
			if err != nil {
				set = store.DefaultTimeSync()
			}
			next.Reset(time.Duration(set.IntervalMinutes) * time.Minute)
		}
	}
}

// Kick has Run check every camera now, and then restart its interval.
func (s *Syncer) Kick() {
	s.mu.Lock()
	if s.kick == nil {
		s.kick = make(chan struct{}, 1)
	}
	k := s.kick
	s.mu.Unlock()
	select {
	case k <- struct{}{}:
	default:
	}
}

// SyncAll checks every camera, a few at a time.
func (s *Syncer) SyncAll(ctx context.Context) {
	cams, err := s.Store.Cameras(ctx)
	if err != nil {
		s.log().Warn("camera clocks: cannot list cameras", "err", err)
		return
	}
	sem := make(chan struct{}, 6)
	var wg sync.WaitGroup
	for _, c := range cams {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			s.SyncCamera(ctx, c)
		}()
	}
	wg.Wait()
}

func (s *Syncer) log() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}

// cameraHost is the address the server reaches the camera on.
func cameraHost(deviceURL string) string {
	u, err := url.Parse(deviceURL)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// localIPFor is this computer's IPv4 address on the way to host: the NTP
// server address to give that camera.
func localIPFor(host string) (string, error) {
	c, err := net.Dial("udp4", net.JoinHostPort(host, "123"))
	if err != nil {
		return "", err
	}
	defer c.Close()
	a, ok := c.LocalAddr().(*net.UDPAddr)
	if !ok || a.IP.To4() == nil {
		return "", errors.New("no IPv4 address towards the camera")
	}
	return a.IP.String(), nil
}

// failText turns an error into words for the camera clocks page.
func failText(err error, changing bool) string {
	switch {
	case errors.Is(err, onvif.ErrUnauthorized) && changing:
		return "the camera would not let the server change its clock: its ONVIF user may need administrator rights"
	case errors.Is(err, onvif.ErrUnauthorized):
		return "the camera rejected the saved username or password"
	case errors.Is(err, context.DeadlineExceeded):
		return "the camera did not answer"
	case changing:
		return "the camera would not change its clock"
	}
	return "cannot read the camera's clock over ONVIF"
}

// ntpRetry is how long the server waits before giving NTP another try on
// a camera that would not use it.
const ntpRetry = 24 * time.Hour

// SyncCamera checks one camera's clock and, unless that is off for it,
// keeps it on the server's time. It returns the state it saved.
func (s *Syncer) SyncCamera(ctx context.Context, cam store.Camera) store.CameraClock {
	s.mu.Lock()
	if s.busy == nil {
		s.busy = map[int64]bool{}
	}
	if s.busy[cam.ID] {
		s.mu.Unlock()
		k, _ := s.Store.CameraClock(ctx, cam.ID)
		return k
	}
	s.busy[cam.ID] = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.busy, cam.ID)
		s.mu.Unlock()
	}()

	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	k, err := s.Store.CameraClock(ctx, cam.ID)
	if err != nil {
		return store.CameraClock{CameraID: cam.ID, Sync: true}
	}
	set, err := s.Store.TimeSync(ctx)
	if err != nil {
		set = store.DefaultTimeSync()
	}
	s.check(ctx, cam, set, &k)
	if err := s.Store.SaveCameraClock(context.WithoutCancel(ctx), k); err != nil {
		s.log().Warn("camera clocks: cannot save", "camera", cam.ID, "err", err)
	}
	return k
}

func ms(d time.Duration) *int64 {
	v := d.Milliseconds()
	return &v
}

func (s *Syncer) check(ctx context.Context, cam store.Camera, set store.TimeSync, k *store.CameraClock) {
	c := onvif.NewClient(cam.DeviceURL, cam.Username, cam.Password).Pin(cam.TLSFingerprint)
	c.HTTP.Timeout = 8 * time.Second
	now := s.now()
	k.CheckedAt = now.UTC()
	clk, err := c.ReadClock(ctx)
	if err != nil {
		k.OffsetMs, k.Error = nil, failText(err, false)
		return
	}
	k.OffsetMs, k.Error = ms(clk.Offset), ""
	if set.Mode == store.TimeSyncOff || !k.Sync {
		k.Method = ""
		return
	}

	tz, dst := clk.TZ, clk.DST
	wantTZ := ""
	if set.SetTimeZone {
		var hasDST bool
		wantTZ, hasDST = PosixTZ(s.loc(), now)
		if wantTZ != k.TZApplied {
			tz, dst = wantTZ, hasDST
		} else {
			wantTZ = "" // given before: leave it as the camera has it
		}
	}
	maxDrift := time.Duration(set.MaxDriftSeconds) * time.Second
	drifted := clk.Offset >= maxDrift || clk.Offset <= -maxDrift
	before := clk.Offset

	if set.Mode == store.TimeSyncAuto && s.ntpUsable(ctx, cam.ID) {
		if ok := s.keepByNTP(ctx, c, cam, clk, tz, dst, wantTZ, drifted, k); ok {
			s.reread(ctx, c, cam, k, before, drifted)
			return
		}
	}
	if !drifted && wantTZ == "" {
		k.Method = store.ClockDirect
		return
	}
	if err := c.SetClock(ctx, tz, dst, clk.RoundTrip/2); err != nil {
		k.Error = failText(err, true)
		s.log().Warn("camera clocks: cannot set clock", "camera", cam.ID, "err", err)
		return
	}
	k.Method, k.SetAt = store.ClockDirect, s.now().UTC()
	if wantTZ != "" {
		k.TZApplied = wantTZ
	}
	s.reread(ctx, c, cam, k, before, drifted)
}

// keepByNTP points the camera at this server for NTP. It returns false
// when the camera can't or won't keep time that way, so the caller sets
// the clock directly instead.
func (s *Syncer) keepByNTP(ctx context.Context, c *onvif.Client, cam store.Camera, clk onvif.Clock, tz string, dst bool, wantTZ string, drifted bool, k *store.CameraClock) bool {
	addr, err := localIPFor(cameraHost(cam.DeviceURL))
	if err != nil {
		return false
	}
	servers, _, err := c.NTPServers(ctx)
	ours := err == nil && clk.NTP && slices.Contains(servers, addr)
	if ours && k.Method == store.ClockNTP && drifted && !k.SetAt.IsZero() && s.now().Sub(k.SetAt) > 15*time.Minute {
		// It has had our NTP server for a while and is still out: its
		// NTP requests don't reach us (a firewall, say).
		s.markNTPFailed(cam.ID)
		s.log().Info("camera clocks: camera is not keeping time from the server's NTP; setting it directly", "camera", cam.ID)
		return false
	}
	if ours && wantTZ == "" && !drifted {
		k.Method = store.ClockNTP
		return true
	}
	if drifted {
		// Set it now; NTP keeps it right from here.
		if err := c.SetClock(ctx, tz, dst, clk.RoundTrip/2); err != nil {
			s.log().Warn("camera clocks: cannot set clock before NTP", "camera", cam.ID, "err", err)
		}
	}
	if err := c.UseNTP(ctx, addr, tz, dst); err != nil {
		s.markNTPFailed(cam.ID)
		s.log().Info("camera clocks: camera would not use the server for NTP; setting its clock directly", "camera", cam.ID, "err", err)
		return false
	}
	k.Method, k.SetAt = store.ClockNTP, s.now().UTC()
	if wantTZ != "" {
		k.TZApplied = wantTZ
	}
	s.log().Info("camera clocks: camera now takes its time from the server", "camera", cam.ID, "ntp", addr)
	return true
}

// reread measures the clock again after a change.
func (s *Syncer) reread(ctx context.Context, c *onvif.Client, cam store.Camera, k *store.CameraClock, before time.Duration, drifted bool) {
	if !drifted && k.SetAt.Before(s.now().Add(-time.Minute)) {
		return
	}
	after, err := c.ReadClock(ctx)
	if err != nil {
		return
	}
	k.OffsetMs = ms(after.Offset)
	if drifted {
		s.log().Info("camera clocks: corrected", "camera", cam.ID, "was_ms", before.Milliseconds(), "now_ms", after.Offset.Milliseconds(), "method", k.Method)
		if s.Bus != nil {
			s.Bus.Publish(events.New(ClockSet, cam.ID, map[string]any{
				"name": cam.Name, "was_ms": before.Milliseconds(), "now_ms": after.Offset.Milliseconds(), "method": k.Method,
			}))
		}
	}
}

func (s *Syncer) ntpUsable(ctx context.Context, id int64) bool {
	if s.ntpFailed(id) {
		return false
	}
	return s.NTPStatus(ctx).Serving
}

func (s *Syncer) ntpFailed(id int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.ntpFails[id]
	return ok && s.now().Sub(t) < ntpRetry
}

func (s *Syncer) markNTPFailed(id int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ntpFails == nil {
		s.ntpFails = map[int64]time.Time{}
	}
	s.ntpFails[id] = s.now()
}
