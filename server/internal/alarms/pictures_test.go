package alarms

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/analytics"
	"github.com/Bucifer6/amax-vms/server/internal/events"
	"github.com/Bucifer6/amax-vms/server/internal/onvif"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// still is a JPEG of one colour.
func still(t *testing.T, w, h int, c color.Color) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// clock is a test clock.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// pictureTest is a store with cameras, a bus and a Pictures to test.
type pictureTest struct {
	st    *store.Store
	bus   *events.Bus
	seen  <-chan events.Event
	cams  []int64
	clock *clock
	p     *Pictures
}

func newPictureTest(t *testing.T, cameras int, snap Snapshot) *pictureTest {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	pt := &pictureTest{st: st, bus: &events.Bus{}, clock: &clock{t: time.Date(2026, 12, 15, 14, 2, 10, 0, time.UTC)}}
	seen, stop := pt.bus.Subscribe(256)
	t.Cleanup(stop)
	pt.seen = seen
	for i := range cameras {
		c := store.Camera{Name: fmt.Sprintf("Camera %d", i+1), DeviceURL: fmt.Sprintf("http://192.0.2.%d/onvif/device_service", i+1)}
		if err := st.AddCamera(context.Background(), &c); err != nil {
			t.Fatal(err)
		}
		pt.cams = append(pt.cams, c.ID)
	}
	pt.p = &Pictures{Store: st, Bus: pt.bus, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Snapshot: snap, Now: pt.clock.now}
	return pt
}

// start records an alarm now and hands its alarm.started to Pictures.
func (pt *pictureTest) start(t *testing.T, cam int64, kind string) store.Alarm {
	t.Helper()
	now := pt.clock.now()
	a, _, err := pt.st.StartAlarm(context.Background(), cam, kind, "", now)
	if err != nil {
		t.Fatal(err)
	}
	e := events.New(Started, cam, map[string]any{"alarm_id": a.ID, "kind": kind, "priority": a.Priority})
	e.At = now
	pt.p.Handle(context.Background(), e)
	return a
}

// picture reads an alarm's picture, decoded.
func (pt *pictureTest) picture(t *testing.T, id int64) (image.Image, time.Time, bool) {
	t.Helper()
	b, at, err := pt.st.AlarmPicture(context.Background(), id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, time.Time{}, false
	}
	if err != nil {
		t.Fatal(err)
	}
	img, err := jpeg.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatalf("alarm %d's picture is not a JPEG: %v", id, err)
	}
	return img, at, true
}

// pictureEvents drains the alarm.picture events published so far.
func (pt *pictureTest) pictureEvents() []events.Event {
	var out []events.Event
	for {
		select {
		case e := <-pt.seen:
			if e.Type == Picture {
				out = append(out, e)
			}
		default:
			return out
		}
	}
}

// A camera is asked for a picture at most every 5 s: alarms in between,
// and alarms while one is on its way, share it. Each picture is scaled
// to 320 pixels wide and announced after its alarm started.
func TestPicturesSharedWithinFiveSeconds(t *testing.T) {
	var calls atomic.Int32
	release := make(chan struct{})
	snap := func(ctx context.Context, cam store.Camera) ([]byte, error) {
		if calls.Add(1) == 1 {
			<-release
		}
		return still(t, 640, 480, color.White), nil
	}
	pt := newPictureTest(t, 1, snap)
	counted := &countingStore{PictureStore: pt.st}
	pt.p.Store = counted
	cam := pt.cams[0]
	taken := pt.clock.now()
	first := pt.start(t, cam, "tamper")
	pt.clock.add(time.Second)
	// While the first picture is on its way, the next alarm waits for it.
	second := pt.start(t, cam, "motion")
	close(release)
	pt.p.Wait()
	pt.clock.add(2 * time.Second)
	// Within 5 s of asking, the last picture serves.
	third := pt.start(t, cam, "person")
	if n := calls.Load(); n != 1 {
		t.Fatalf("camera asked %d times", n)
	}
	for _, a := range []store.Alarm{first, second, third} {
		img, at, ok := pt.picture(t, a.ID)
		if !ok || img.Bounds().Dx() != 320 || img.Bounds().Dy() != 240 || !at.Equal(taken) {
			t.Fatalf("alarm %d: %v %v %v", a.ID, ok, img.Bounds(), at)
		}
	}
	evs := pt.pictureEvents()
	if len(evs) != 3 {
		t.Fatalf("%d alarm.picture events", len(evs))
	}
	for i, a := range []store.Alarm{first, second, third} {
		e := evs[i]
		at, _ := e.Data["taken_at"].(time.Time)
		if e.CameraID != cam || e.Data["alarm_id"] != a.ID || e.Data["kind"] != a.Kind || e.Data["priority"] != a.Priority ||
			!at.Equal(taken) {
			t.Fatalf("event %d: %+v", i, e)
		}
	}
	if a, _ := pt.st.Alarm(context.Background(), first.ID); !a.HasPicture {
		t.Fatalf("has_picture: %+v", a)
	}
	// The three share one picture, kept once.
	if n, _, err := pt.st.PictureSpace(context.Background()); n != 1 || err != nil || counted.saves.Load() != 1 {
		t.Fatalf("%d pictures kept, %d saved: %v", n, counted.saves.Load(), err)
	}

	// After 5 s the camera is asked again.
	pt.clock.add(5 * time.Second)
	fourth := pt.start(t, cam, "intruder")
	pt.p.Wait()
	if n := calls.Load(); n != 2 {
		t.Fatalf("camera asked %d times", n)
	}
	if _, at, ok := pt.picture(t, fourth.ID); !ok || !at.Equal(pt.clock.now()) {
		t.Fatalf("fourth: %v %v", ok, at)
	}
	if n, _, _ := pt.st.PictureSpace(context.Background()); n != 2 {
		t.Fatalf("%d pictures kept", n)
	}
}

// countingStore counts the pictures kept and the space checks.
type countingStore struct {
	PictureStore
	saves, prunes atomic.Int32
	space         atomic.Int64
}

func (c *countingStore) SaveAlarmPicture(ctx context.Context, cameraID int64, takenAt time.Time, jpeg []byte, alarmIDs []int64) (int64, []int64, error) {
	c.saves.Add(1)
	return c.PictureStore.SaveAlarmPicture(ctx, cameraID, takenAt, jpeg, alarmIDs)
}

func (c *countingStore) PrunePictures(ctx context.Context, maxBytes int64) (int64, error) {
	c.prunes.Add(1)
	c.space.Store(maxBytes)
	return c.PictureStore.PrunePictures(ctx, maxBytes)
}

// All pictures together keep within their space: as new ones are kept,
// at most once a minute, the oldest go, motion and detections first.
func TestPicturesKeepWithinTheirSpace(t *testing.T) {
	snap := func(ctx context.Context, cam store.Camera) ([]byte, error) {
		return still(t, 64, 48, color.White), nil
	}
	pt := newPictureTest(t, 1, snap)
	counted := &countingStore{PictureStore: pt.st}
	pt.p.Store = counted
	cam := pt.cams[0]
	ctx := context.Background()
	kept := func() int64 {
		t.Helper()
		n, _, err := pt.st.PictureSpace(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	// By default, a gigabyte.
	pt.start(t, cam, "tamper")
	pt.p.Wait()
	if counted.prunes.Load() != 1 || counted.space.Load() != PictureSpace || kept() != 1 {
		t.Fatalf("default: %d checks of %d bytes, %d kept", counted.prunes.Load(), counted.space.Load(), kept())
	}

	// With room for one picture, the next one checked for makes the
	// motion picture go first, though it is newer.
	_, size, _ := pt.st.PictureSpace(ctx)
	pt.p.Space = size
	pt.clock.add(PictureEvery)
	motion := pt.start(t, cam, "motion")
	pt.p.Wait()
	if counted.prunes.Load() != 1 || kept() != 2 {
		t.Fatalf("checked again within a minute: %d checks, %d kept", counted.prunes.Load(), kept())
	}
	pt.clock.add(time.Minute)
	pt.start(t, cam, "person")
	pt.p.Wait()
	if counted.prunes.Load() != 2 || counted.space.Load() != size || kept() != 1 {
		t.Fatalf("after a minute: %d checks, %d kept", counted.prunes.Load(), kept())
	}
	if _, _, ok := pt.picture(t, motion.ID); ok {
		t.Fatal("the motion picture is kept")
	}
	if a, err := pt.st.Alarm(ctx, motion.ID); err != nil || a.HasPicture {
		t.Fatalf("motion alarm: %+v %v", a, err)
	}
}

// No more than 4 cameras are asked for pictures at once; the others take
// their turn.
func TestPicturesAtMostFourAtOnce(t *testing.T) {
	var now, most atomic.Int32
	release := make(chan struct{})
	snap := func(ctx context.Context, cam store.Camera) ([]byte, error) {
		n := now.Add(1)
		defer now.Add(-1)
		for {
			m := most.Load()
			if n <= m || most.CompareAndSwap(m, n) {
				break
			}
		}
		<-release
		return still(t, 320, 240, color.White), nil
	}
	pt := newPictureTest(t, 10, snap)
	var started []store.Alarm
	for _, cam := range pt.cams {
		started = append(started, pt.start(t, cam, "motion"))
	}
	deadline := time.Now().Add(2 * time.Second)
	for now.Load() < PictureInFlight && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	if n := now.Load(); n != PictureInFlight {
		t.Fatalf("%d asked at once", n)
	}
	close(release)
	pt.p.Wait()
	if m := most.Load(); m != PictureInFlight {
		t.Fatalf("at most %d at once", m)
	}
	for _, a := range started {
		if _, _, ok := pt.picture(t, a.ID); !ok {
			t.Fatalf("alarm %d has no picture", a.ID)
		}
	}
}

// A picture never shows what the camera's privacy zones hide.
func TestPicturesCoverPrivacyZones(t *testing.T) {
	snap := func(ctx context.Context, cam store.Camera) ([]byte, error) {
		return still(t, 640, 360, color.White), nil
	}
	pt := newPictureTest(t, 1, snap)
	// The left half is private.
	pt.p.Store = privateCameras{pt.st, &store.Privacy{Zones: []store.Zone{{Name: "Neighbour", Points: [][2]float64{{0, 0}, {0.5, 0}, {0.5, 1}, {0, 1}}}}}}
	a := pt.start(t, pt.cams[0], "tamper")
	pt.p.Wait()
	img, _, ok := pt.picture(t, a.ID)
	if !ok || img.Bounds().Dx() != 320 || img.Bounds().Dy() != 180 {
		t.Fatalf("picture: %v", ok)
	}
	if l := gray(img.At(40, 90)); l > 30 {
		t.Fatalf("private half shows: %d", l)
	}
	if r := gray(img.At(280, 90)); r < 220 {
		t.Fatalf("public half covered: %d", r)
	}
}

// privateCameras gives every camera privacy zones.
type privateCameras struct {
	*store.Store
	privacy *store.Privacy
}

func (p privateCameras) Camera(ctx context.Context, id int64) (store.Camera, error) {
	c, err := p.Store.Camera(ctx, id)
	c.Privacy = p.privacy
	return c, err
}

func gray(c color.Color) int {
	r, g, b, _ := c.RGBA()
	return int((r + g + b) / 3 >> 8)
}

// When the server's analytics have a fresh picture of the camera, which
// they covered already, it is used and the camera is not asked.
func TestPicturesUseTheAnalyticsPicture(t *testing.T) {
	var calls atomic.Int32
	snap := func(ctx context.Context, cam store.Camera) ([]byte, error) {
		calls.Add(1)
		return still(t, 640, 480, color.White), nil
	}
	pt := newPictureTest(t, 1, snap)
	frames := &analytics.Latest{Now: pt.clock.now}
	pt.p.Frames = frames
	cam := pt.cams[0]
	red := image.NewRGBA(image.Rect(0, 0, 1280, 720))
	for i := 0; i < len(red.Pix); i += 4 {
		red.Pix[i], red.Pix[i+3] = 0xff, 0xff
	}
	seenAt := pt.clock.now().Add(-time.Second)
	frames.Put(cam, red, seenAt)
	a := pt.start(t, cam, "person")
	pt.p.Wait()
	img, at, ok := pt.picture(t, a.ID)
	if !ok || calls.Load() != 0 || !at.Equal(seenAt) || img.Bounds().Dx() != 320 || img.Bounds().Dy() != 180 {
		t.Fatalf("analytics picture: %v %d %v", ok, calls.Load(), at)
	}
	if r, _, b, _ := img.At(160, 90).RGBA(); r>>8 < 200 || b>>8 > 60 {
		t.Fatalf("not the analytics picture: %v", img.At(160, 90))
	}

	// A picture the analytics looked at too long ago is not used.
	pt.clock.add(10 * time.Second)
	b := pt.start(t, cam, "person")
	pt.p.Wait()
	if _, _, ok := pt.picture(t, b.ID); !ok || calls.Load() != 1 {
		t.Fatalf("stale analytics picture: %v %d", ok, calls.Load())
	}
}

// Zones an admin draws after the analytics looked at the camera are
// covered too: the analytics keep covering their old zones for a few
// seconds, until they notice the change.
func TestPicturesCoverZonesDrawnSinceTheAnalyticsPicture(t *testing.T) {
	var calls atomic.Int32
	snap := func(ctx context.Context, cam store.Camera) ([]byte, error) {
		calls.Add(1)
		return still(t, 640, 360, color.White), nil
	}
	pt := newPictureTest(t, 1, snap)
	frames := &analytics.Latest{Now: pt.clock.now}
	pt.p.Frames = frames
	cam := pt.cams[0]
	// The analytics' picture, covered with the zones they had: none.
	white := image.NewRGBA(image.Rect(0, 0, 1280, 720))
	for i := range white.Pix {
		white.Pix[i] = 0xff
	}
	frames.Put(cam, white, pt.clock.now())
	// Then the left half is made private.
	if _, err := pt.st.SetPrivacy(context.Background(), cam, &store.Privacy{Zones: []store.Zone{
		{Name: "Neighbour", Points: [][2]float64{{0, 0}, {0.5, 0}, {0.5, 1}, {0, 1}}}}}); err != nil {
		t.Fatal(err)
	}
	a := pt.start(t, cam, "person")
	pt.p.Wait()
	img, _, ok := pt.picture(t, a.ID)
	if !ok || calls.Load() != 0 || img.Bounds().Dx() != 320 {
		t.Fatalf("picture: %v %d", ok, calls.Load())
	}
	if l := gray(img.At(40, 90)); l > 30 {
		t.Fatalf("the new private half shows: %d", l)
	}
	if r := gray(img.At(280, 90)); r < 220 {
		t.Fatalf("public half covered: %d", r)
	}
}

// A camera that sends no picture is not asked again for 5 s, and its
// alarms go on without one.
func TestPicturesFailingCamera(t *testing.T) {
	var calls atomic.Int32
	snap := func(ctx context.Context, cam store.Camera) ([]byte, error) {
		calls.Add(1)
		return nil, errors.New("connection refused")
	}
	pt := newPictureTest(t, 1, snap)
	cam := pt.cams[0]
	a := pt.start(t, cam, "tamper")
	pt.p.Wait()
	pt.clock.add(time.Second)
	b := pt.start(t, cam, "tamper2")
	pt.p.Wait()
	if n := calls.Load(); n != 1 {
		t.Fatalf("asked %d times", n)
	}
	for _, id := range []int64{a.ID, b.ID} {
		if _, _, ok := pt.picture(t, id); ok {
			t.Fatalf("alarm %d has a picture", id)
		}
	}
	if evs := pt.pictureEvents(); len(evs) != 0 {
		t.Fatalf("events: %+v", evs)
	}
	pt.clock.add(5 * time.Second)
	pt.start(t, cam, "tamper3")
	pt.p.Wait()
	if n := calls.Load(); n != 2 {
		t.Fatalf("asked %d times after 5 s", n)
	}

	// Something that is not a picture is none either.
	pt.p.Snapshot = func(ctx context.Context, cam store.Camera) ([]byte, error) { return []byte("<html>"), nil }
	pt.clock.add(5 * time.Second)
	c := pt.start(t, cam, "tamper4")
	pt.p.Wait()
	if _, _, ok := pt.picture(t, c.ID); ok {
		t.Fatal("kept something that is not a picture")
	}
}

// Only a camera's alarms as they start get pictures: not alarms with no
// camera, not other events, and not alarms that come in long after they
// started (an access system catching up), as a picture now would not
// show them.
func TestPicturesOnlyForStartingCameraAlarms(t *testing.T) {
	var calls atomic.Int32
	snap := func(ctx context.Context, cam store.Camera) ([]byte, error) {
		calls.Add(1)
		return still(t, 64, 48, color.White), nil
	}
	pt := newPictureTest(t, 1, snap)
	ctx := context.Background()
	now := pt.clock.now()
	cam := pt.cams[0]
	noCam, _, _ := pt.st.StartAlarm(ctx, 0, "door_forced", "Fire exit", now)
	late, _, _ := pt.st.StartAlarm(ctx, cam, "door_forced", "Gate", now.Add(-2*time.Minute))
	for _, e := range []events.Event{
		{Type: Started, CameraID: 0, At: now, Data: map[string]any{"alarm_id": noCam.ID}},
		{Type: Started, CameraID: cam, At: now.Add(-2 * time.Minute), Data: map[string]any{"alarm_id": late.ID}},
		{Type: Ended, CameraID: cam, At: now, Data: map[string]any{"alarm_id": late.ID}},
		{Type: Started, CameraID: cam, At: now, Data: map[string]any{}},
	} {
		pt.p.Handle(ctx, e)
	}
	pt.p.Wait()
	if n := calls.Load(); n != 0 {
		t.Fatalf("asked %d times", n)
	}
	// A narrow picture is kept as it is, not made bigger.
	a := pt.start(t, cam, "tamper")
	pt.p.Wait()
	if img, _, ok := pt.picture(t, a.ID); !ok || img.Bounds().Dx() != 64 {
		t.Fatalf("small picture: %v", ok)
	}
}

// Alarms are recorded and announced at once, whatever the cameras do
// about pictures: Pictures follows them on its own.
func TestPicturesNeverHoldUpAlarms(t *testing.T) {
	hold := make(chan struct{})
	t.Cleanup(func() { close(hold) })
	snap := func(ctx context.Context, cam store.Camera) ([]byte, error) {
		select {
		case <-hold:
		case <-ctx.Done():
		}
		return nil, ctx.Err()
	}
	pt := newPictureTest(t, 8, snap)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(pt.p.Wait)
	t.Cleanup(cancel)
	pt.p.Now = nil // real time: these alarms are now
	go pt.p.Run(ctx)
	time.Sleep(20 * time.Millisecond) // let it subscribe
	w := &Watcher{Store: pt.st, Bus: pt.bus, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	begin := time.Now()
	for i := range 40 {
		cam := pt.cams[i%len(pt.cams)]
		w.Record(ctx, cam, onvif.Alarm{Kind: onvif.AlarmPerson, Source: fmt.Sprint(i), Active: true, Pulse: true, Time: time.Now()})
	}
	if d := time.Since(begin); d > 5*time.Second {
		t.Fatalf("recording 40 alarms took %v", d)
	}
	started := 0
	timeout := time.After(2 * time.Second)
	for started < 40 {
		select {
		case e := <-pt.seen:
			if e.Type == Started {
				started++
			}
		case <-timeout:
			t.Fatalf("%d of 40 alarm.started events", started)
		}
	}
}

// An alarm recorded by the watcher gets its picture after alarm.started
// went out.
func TestPictureAnnouncedAfterStart(t *testing.T) {
	snap := func(ctx context.Context, cam store.Camera) ([]byte, error) {
		return still(t, 640, 480, color.White), nil
	}
	pt := newPictureTest(t, 1, snap)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	pt.p.Now = nil
	go pt.p.Run(ctx)
	time.Sleep(20 * time.Millisecond)
	w := &Watcher{Store: pt.st, Bus: pt.bus, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	w.Record(ctx, pt.cams[0], onvif.Alarm{Kind: onvif.AlarmMotion, Active: true, Time: time.Now()})
	var types []string
	var id any
	timeout := time.After(2 * time.Second)
	for len(types) < 2 {
		select {
		case e := <-pt.seen:
			types = append(types, e.Type)
			if e.Type == Started {
				id = e.Data["alarm_id"]
			} else if e.Data["alarm_id"] != id {
				t.Fatalf("picture for %v, started %v", e.Data["alarm_id"], id)
			}
		case <-timeout:
			t.Fatalf("events so far: %v", types)
		}
	}
	if types[0] != Started || types[1] != Picture {
		t.Fatalf("events: %v", types)
	}
}
