package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/onvif"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// The devices table (GET /api/v1/devices) lists every camera from the
// store alone: its MAC address and ports are read from the camera when
// it is added or replaced and again every hour (DeviceChecks), so
// opening the table makes no camera calls.

// How often each camera is read again, and how long after the server
// starts the first round begins. Tests shorten them.
var (
	deviceCheckEvery = time.Hour
	deviceCheckFirst = time.Minute
)

// deviceCheckers is how many cameras are read at once.
const deviceCheckers = 4

// DeviceChecks reads each camera's MAC address and ports into the store:
// a camera just added or replaced at once, and every camera every hour.
//
// One loop hands out the checks, deviceCheckers at a time, and never
// waits on a camera itself: a camera just added or replaced goes ahead
// of those an hourly round queued, and one asked for again while its
// check is under way (such as a Replace during the hourly read) is read
// again when that check ends.
type DeviceChecks struct {
	s      *Server
	wake   chan int64
	cancel context.CancelFunc
	done   chan struct{}
}

// deviceCheckRef is the running DeviceChecks, if any.
type deviceCheckRef struct {
	mu sync.Mutex
	d  *DeviceChecks
}

// StartDeviceChecks starts reading cameras' device details in the
// background. Stop it before the store closes.
func (s *Server) StartDeviceChecks() *DeviceChecks {
	ctx, cancel := context.WithCancel(context.Background())
	d := &DeviceChecks{s: s, wake: make(chan int64, 64), cancel: cancel, done: make(chan struct{})}
	s.checks.mu.Lock()
	s.checks.d = d
	s.checks.mu.Unlock()
	go d.run(ctx)
	return d
}

// Stop ends the checks and waits for those under way to give up.
func (d *DeviceChecks) Stop() {
	d.s.checks.mu.Lock()
	if d.s.checks.d == d {
		d.s.checks.d = nil
	}
	d.s.checks.mu.Unlock()
	d.cancel()
	<-d.done
}

// checkDeviceSoon reads a camera's device details as soon as a checker
// is free, when the checks run.
func (s *Server) checkDeviceSoon(id int64) {
	s.checks.mu.Lock()
	d := s.checks.d
	s.checks.mu.Unlock()
	if d == nil {
		return
	}
	select {
	case d.wake <- id:
	default: // a burst of adds: the next round reads the rest
	}
}

// deviceQueue is the cameras waiting for a check: those asked for (added
// or replaced) first, then those a round found due.
type deviceQueue struct {
	soon, due []int64
	queued    map[int64]bool
}

func (q *deviceQueue) add(id int64, soon bool) {
	if q.queued[id] {
		if !soon || slices.Contains(q.soon, id) {
			return
		}
		// Due in a round, and now asked for: it goes ahead.
		q.due = slices.DeleteFunc(q.due, func(x int64) bool { return x == id })
	}
	q.queued[id] = true
	if soon {
		q.soon = append(q.soon, id)
	} else {
		q.due = append(q.due, id)
	}
}

func (q *deviceQueue) next() (int64, bool) {
	var id int64
	switch {
	case len(q.soon) > 0:
		id, q.soon = q.soon[0], q.soon[1:]
	case len(q.due) > 0:
		id, q.due = q.due[0], q.due[1:]
	default:
		return 0, false
	}
	delete(q.queued, id)
	return id, true
}

func (d *DeviceChecks) run(ctx context.Context) {
	defer close(d.done)
	var wg sync.WaitGroup
	defer wg.Wait()
	q := &deviceQueue{queued: map[int64]bool{}}
	active := map[int64]bool{} // being checked
	again := map[int64]bool{}  // asked for while being checked
	ended := make(chan int64, deviceCheckers)
	// start hands out queued checks while a checker is free. A camera
	// being checked waits in the queue for its check to end.
	start := func() {
		for len(active) < deviceCheckers {
			id, ok := q.next()
			if !ok {
				return
			}
			if active[id] {
				again[id] = true
				continue
			}
			active[id] = true
			wg.Add(1)
			go func() {
				defer wg.Done()
				d.s.checkDevice(ctx, id)
				select {
				case ended <- id:
				case <-ctx.Done():
				}
			}()
		}
	}
	round := func() {
		ids, err := d.s.Store.DevicesCheckedBefore(ctx, time.Now().Add(-deviceCheckEvery))
		if err != nil {
			if ctx.Err() == nil {
				d.s.Log.Warn("cannot list cameras to check", "err", err)
			}
			return
		}
		for _, id := range ids {
			if !active[id] {
				q.add(id, false)
			}
		}
	}
	first := time.NewTimer(deviceCheckFirst)
	defer first.Stop()
	// A round every tenth of the time between checks reads the cameras
	// due, so a server with many cameras spreads them out.
	tick := time.NewTicker(max(deviceCheckEvery/10, 10*time.Millisecond))
	defer tick.Stop()
	started := false
	for {
		select {
		case <-ctx.Done():
			return
		case id := <-d.wake:
			if active[id] {
				again[id] = true
			} else {
				q.add(id, true)
			}
		case id := <-ended:
			delete(active, id)
			if again[id] {
				delete(again, id)
				q.add(id, true)
			}
		case <-first.C:
			started = true
			round()
		case <-tick.C:
			if started {
				round()
			}
		}
		start()
	}
}

// checkDevice reads one camera's device details and saves them, or why
// it could not. When the camera is replaced while it reads, it saves
// nothing: what it read may be the old device's.
func (s *Server) checkDevice(ctx context.Context, id int64) {
	// When it was last replaced, before the camera itself, so a replace
	// between the two reads is seen.
	replacedAt, err := s.Store.DeviceReplacedAt(ctx, id)
	if err != nil {
		if ctx.Err() == nil {
			s.Log.Warn("cannot read camera to check", "camera", id, "err", err)
		}
		return
	}
	cam, err := s.Store.Camera(ctx, id)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) && ctx.Err() == nil {
			s.Log.Warn("cannot read camera to check", "camera", id, "err", err)
		}
		return
	}
	var facts store.DeviceFacts
	why := ""
	if cam.PasswordUnreadable {
		why = "the server can't read the camera's saved password: enter it again with Replace"
	} else {
		cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		facts, err = s.readDeviceFacts(cctx, cam)
		cancel()
		if err != nil {
			why = deviceError(err)
		}
	}
	if ctx.Err() != nil {
		return // the server is stopping: this check did not end
	}
	if err := s.Store.SaveDeviceCheck(ctx, id, time.Now(), facts, why, replacedAt); err != nil {
		s.Log.Warn("cannot save camera check", "camera", id, "err", err)
	}
}

// readDeviceFacts asks a camera for its MAC address and ports: from its
// network settings when the device admin reads them, else from its
// network ports alone (MAC only).
func (s *Server) readDeviceFacts(ctx context.Context, cam store.Camera) (store.DeviceFacts, error) {
	if n, ok := s.devices().(CameraNetwork); ok {
		ns, err := n.NetworkSettings(ctx, cam)
		if err != nil {
			return store.DeviceFacts{}, err
		}
		return store.DeviceFacts{MAC: strings.ToUpper(ns.MAC), HTTPPort: ns.HTTPPort, HTTPSPort: ns.HTTPSPort, RTSPPort: ns.RTSPPort}, nil
	}
	nics, err := s.devices().Network(ctx, cam)
	if err != nil {
		return store.DeviceFacts{}, err
	}
	host, _ := deviceAddress(cam.DeviceURL)
	var f store.DeviceFacts
	for _, n := range nics {
		if n.MAC != "" && (f.MAC == "" || n.IPv4 == host) {
			f.MAC = strings.ToUpper(n.MAC)
		}
	}
	return f, nil
}

// Device states in the devices table.
const (
	deviceConnected  = "connected"
	deviceNotPresent = "not_present"
	deviceNotChecked = "not_checked"
)

// deviceRow is one camera in the devices table.
type deviceRow struct {
	CameraID int64 `json:"camera_id"`
	// Kind is what the device is: "camera" (the only kind for now).
	Kind         string `json:"kind"`
	Name         string `json:"name"`
	Group        string `json:"group"`
	Address      string `json:"address"`
	Manufacturer string `json:"manufacturer"`
	Model        string `json:"model"`
	Firmware     string `json:"firmware"`
	Serial       string `json:"serial"`
	MAC          string `json:"mac"`
	// Secure is true when the server talks to the camera over HTTPS.
	Secure    bool `json:"secure"`
	HTTPPort  int  `json:"http_port"`
	HTTPSPort int  `json:"https_port"`
	RTSPPort  int  `json:"rtsp_port"`
	// Status is connected, not_present or not_checked.
	Status string `json:"status"`
	// CheckedAt is when the server last read the camera, CheckError why
	// that failed; ReadAt when a read last worked.
	CheckedAt  *time.Time `json:"checked_at"`
	ReadAt     *time.Time `json:"read_at"`
	CheckError string     `json:"check_error,omitempty"`
	ReplacedAt *time.Time `json:"replaced_at"`
	AddedAt    time.Time  `json:"added_at"`
}

func timeOrNil(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	t = t.UTC()
	return &t
}

// cameraLinks returns whether each camera's main stream comes in, by
// camera id, as the media server last said; ok is false when it can't
// say (no media server, or it is not answering).
func (s *Server) cameraLinks() (online map[int64]bool, ok bool) {
	if s.Monitor == nil || !s.Monitor.State().Running {
		return nil, false
	}
	online = map[int64]bool{}
	for _, st := range s.Monitor.Status() {
		if st.Role == "hi" {
			online[st.CameraID] = st.Online
		}
	}
	return online, true
}

// deviceStatus is a camera's state in the devices table: whether the
// media server gets its video, or, when it can't say, how the last check
// went if it was recent.
func deviceStatus(d store.Device, online map[int64]bool, known bool, now time.Time) string {
	if known {
		if on, seen := online[d.CameraID]; seen {
			if on {
				return deviceConnected
			}
			return deviceNotPresent
		}
	}
	if d.CheckedAt.IsZero() || now.Sub(d.CheckedAt) > 2*deviceCheckEvery {
		return deviceNotChecked
	}
	switch d.Error {
	case "":
		return deviceConnected
	case deviceNoAnswer, deviceUnreachable:
		return deviceNotPresent
	}
	return deviceNotChecked
}

// listDevices answers GET /api/v1/devices: every camera as a device,
// from one store query and the media server's last poll.
func (s *Server) listDevices(w http.ResponseWriter, r *http.Request) {
	devs, err := s.Store.Devices(r.Context())
	if err != nil {
		s.internalError(w, "list devices", err)
		return
	}
	online, known := s.cameraLinks()
	now := time.Now()
	out := make([]deviceRow, len(devs))
	for i, d := range devs {
		addr, _ := deviceAddress(d.DeviceURL)
		out[i] = deviceRow{
			CameraID: d.CameraID, Kind: "camera", Name: d.Name, Group: d.Group, Address: addr,
			Manufacturer: d.Manufacturer, Model: d.Model, Firmware: d.Firmware, Serial: d.Serial,
			MAC: d.MAC, Secure: d.Secure(), HTTPPort: d.HTTPPort, HTTPSPort: d.HTTPSPort, RTSPPort: d.RTSPPort,
			Status:    deviceStatus(d, online, known, now),
			CheckedAt: timeOrNil(d.CheckedAt), ReadAt: timeOrNil(d.ReadAt), CheckError: d.Error,
			ReplacedAt: timeOrNil(d.ReplacedAt), AddedAt: d.CreatedAt,
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": out, "check_minutes": int(deviceCheckEvery / time.Minute)})
}

// foundDevice is a device that answered a search for cameras, and
// whether it is added already (by its address), as which camera.
type foundDevice struct {
	onvif.Device
	Added    bool  `json:"added"`
	CameraID int64 `json:"camera_id,omitempty"`
}

// markAdded marks the found devices that are added already.
func (s *Server) markAdded(ctx context.Context, devs []onvif.Device) []foundDevice {
	out := make([]foundDevice, len(devs))
	var hosts map[string]int64
	if s.Store != nil {
		var err error
		if hosts, err = s.Store.CameraHosts(ctx); err != nil {
			s.Log.Warn("cannot mark added cameras", "err", err)
		}
	}
	for i, d := range devs {
		out[i].Device = d
		for _, x := range d.XAddrs {
			if h, _ := deviceAddress(x); h != "" {
				if id, ok := hosts[strings.ToLower(h)]; ok {
					out[i].Added, out[i].CameraID = true, id
					break
				}
			}
		}
	}
	return out
}

// DeviceInitialiser gives factory-new devices their first user.
type DeviceInitialiser interface {
	SetFirstUser(ctx context.Context, deviceURL, username, password string) error
}

// SetFirstUser gives a factory-new ONVIF device its first user.
func (ONVIFDevices) SetFirstUser(ctx context.Context, deviceURL, username, password string) error {
	c := onvif.NewClient(deviceURL, "", "")
	c.HTTP.Timeout = 8 * time.Second
	return c.SetFirstUser(ctx, username, password)
}

func (s *Server) initialiser() DeviceInitialiser {
	if i, ok := s.devices().(DeviceInitialiser); ok {
		return i
	}
	return ONVIFDevices{}
}

// cameraUsername is a user name a new camera takes: most cameras allow
// letters, digits, dots, dashes and underscores, up to 32.
var cameraUsername = regexp.MustCompile(`^[A-Za-z0-9._-]{1,32}$`)

// initialiseDevice answers POST /api/v1/devices/initialise: it gives a
// factory-new ONVIF device its first user, an administrator with the
// name and password given, then adds it as POST /api/v1/cameras does.
func (s *Server) initialiseDevice(w http.ResponseWriter, r *http.Request) {
	var req addCameraRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	req.Address, req.Username = strings.TrimSpace(req.Address), strings.TrimSpace(req.Username)
	switch {
	case req.Address == "":
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "address is required"})
		return
	case !cameraUsername.MatchString(req.Username):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "a camera user name is 1 to 32 letters, digits, dots, dashes or underscores"})
		return
	case len(req.Password) < MinCameraPassword || len(req.Password) > 64 || strings.ContainsAny(req.Password, "\x00\r\n"):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("a camera password is %d to 64 characters", MinCameraPassword)})
		return
	}
	deviceURL := onvif.DeviceURLForHost(req.Address)
	exists, err := s.Store.HasDeviceURL(r.Context(), deviceURL)
	if err == nil && !exists {
		exists, err = s.Store.HasDeviceURL(r.Context(), otherScheme(deviceURL))
	}
	if err != nil {
		s.internalError(w, "check camera", err)
		return
	}
	host, _ := deviceAddress(deviceURL)
	if !exists && host != "" {
		// The same rule found devices use: a camera already added at this
		// host on another port or path is this device too.
		var hosts map[string]int64
		if hosts, err = s.Store.CameraHosts(r.Context()); err != nil {
			s.internalError(w, "check camera", err)
			return
		}
		_, exists = hosts[strings.ToLower(host)]
	}
	if exists {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "this camera has already been added"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	err = s.initialiser().SetFirstUser(ctx, deviceURL, req.Username, req.Password)
	cancel()
	var refused *onvif.UserRefusedError
	var fault *onvif.FaultError
	switch {
	case errors.Is(err, onvif.ErrHasUsers):
		writeJSON(w, http.StatusConflict, map[string]any{"error": "the camera already has a user: add it with that user's name and password", "has_users": true})
		return
	case errors.As(err, &refused):
		s.Log.Info("a camera refused its first user", "device_url", deviceURL, "code", refused.Code, "reason", refused.Reason)
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": refusedUserText(refused), "refused": refused.Code})
		return
	case errors.As(err, &fault):
		s.Log.Warn("a camera would not list its users", "device_url", deviceURL, "err", err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "the camera answered with an error when asked for its users, so the server can't tell whether it is factory-new"})
		return
	case err != nil:
		s.Log.Warn("cannot set a camera's first user", "device_url", deviceURL, "err", err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": deviceError(err)})
		return
	}
	s.audit(r, "", "camera.initialise", fmt.Sprintf("device at %s: first user %s", host, req.Username))
	cam, status, msg := s.addCameraFrom(r, req)
	if msg != "" {
		writeJSON(w, status, map[string]any{"error": "the camera has its first user now, but adding it failed: " + msg, "initialised": true})
		return
	}
	writeJSON(w, http.StatusCreated, cam)
}

// refusedUserText says, in plain words, why a camera refused the first
// user it was asked to take, and what to change.
func refusedUserText(e *onvif.UserRefusedError) string {
	switch e.Code {
	case "PasswordTooWeak":
		return "the camera refused the password: it wants a stronger one. Mix capital and small letters, digits and symbols"
	case "PasswordTooLong":
		return "the camera refused the password: it is too long for this camera. Try a shorter one"
	case "UsernameTooShort":
		return "the camera refused the user name: it is too short for this camera. Try a longer one"
	case "UsernameTooLong":
		return "the camera refused the user name: it is too long for this camera. Try a shorter one"
	case "UsernameClash":
		return "the camera already has a user with this name. Choose another name"
	case "TooManyUsers":
		return "the camera can't take another user"
	}
	msg := "the camera refused the new user"
	if r := strings.TrimSpace(e.Reason); r != "" && r != "no reason given" && len(r) <= 120 && !strings.ContainsAny(r, "<>\x00\r\n") {
		msg += ": it says \"" + r + "\""
	}
	return msg + ". Try another user name or a stronger password"
}
