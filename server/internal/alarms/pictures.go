package alarms

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"log/slog"
	"math"
	"slices"
	"sync"
	"time"

	"golang.org/x/image/draw"

	"github.com/Bucifer6/amax-vms/server/internal/analytics"
	"github.com/Bucifer6/amax-vms/server/internal/events"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// Picture is the event sent once an alarm's picture is kept, always after
// its alarm.started: data.alarm_id, data.kind, data.priority and
// data.taken_at. GET /api/v1/alarms/{id}/picture serves it.
const Picture = "alarm.picture"

// Picture defaults and limits.
const (
	// PictureEvery is how often at most a camera's picture is taken;
	// alarms on it in between share the last one.
	PictureEvery = 5 * time.Second
	// PictureInFlight is how many cameras are asked for a picture at once.
	PictureInFlight = 4
	// PictureWidth is how wide pictures are kept, in pixels; narrower
	// ones are kept as they are.
	PictureWidth = 320
	// PictureQuality is the JPEG quality pictures are kept at.
	PictureQuality = 70
	// PictureLate is how long after an alarm started it may come in and
	// still get a picture: one taken later would not show its start,
	// such as for an access system catching up after an outage.
	PictureLate = time.Minute
	// pictureTimeout bounds asking a camera for a picture, and the wait
	// for a turn to ask: a picture much later than the alarm is not one
	// of it.
	pictureTimeout = 10 * time.Second
	// maxSharing is the most alarms of one camera waiting for the same
	// picture.
	maxSharing = 64
	// pictureQueue is how many alarm starts wait for Pictures before new
	// ones are missed; nothing else waits on it.
	pictureQueue = 1000
	// pictureWarnEvery limits how often one camera's failures are logged.
	pictureWarnEvery = 10 * time.Minute
	// PictureSpace is how many bytes all event pictures may take
	// together; beyond it the oldest go (store.PrunePictures). About
	// 70,000 pictures.
	PictureSpace = 1 << 30
	// pictureCheckEvery is how often at most the pictures' space is
	// checked, as new ones are kept.
	pictureCheckEvery = time.Minute
)

// PictureStore is what Pictures needs from the store.
type PictureStore interface {
	Camera(ctx context.Context, id int64) (store.Camera, error)
	SaveAlarmPicture(ctx context.Context, cameraID int64, takenAt time.Time, jpeg []byte, alarmIDs []int64) (int64, []int64, error)
	ShareAlarmPicture(ctx context.Context, alarmID, pictureID int64) (bool, error)
	PrunePictures(ctx context.Context, maxBytes int64) (int64, error)
}

// Snapshot takes a still picture, a JPEG or PNG, from a camera.
type Snapshot func(ctx context.Context, cam store.Camera) ([]byte, error)

// errNoPicture means there was nowhere to take a picture from.
var errNoPicture = errors.New("no picture source")

// errBusy means every turn to ask a camera stayed taken too long.
var errBusy = errors.New("too many cameras asked for pictures at once")

// Pictures keeps a small picture of a camera's view for each alarm or
// event on it as it starts, so apps can show what happened beside it.
// It follows alarm.started on the event bus, on its own, so nothing that
// records or announces alarms ever waits for a camera.
//
// The picture is the analytics' newest picture of the camera when it is
// fresh (Frames), or else a snapshot the camera is asked for (Snapshot).
// Either way the camera's privacy zones, as saved now, are covered, as
// in live view, and it is scaled down to PictureWidth and kept as a
// JPEG. A camera is asked at most every PictureEvery, and at most
// PictureInFlight cameras at once; alarms on it in between share its
// picture, which is kept once. All pictures together take at most
// Space: beyond it the oldest go. A picture is announced with
// alarm.picture.
type Pictures struct {
	Store PictureStore
	Bus   *events.Bus
	Log   *slog.Logger
	// Frames holds the pictures the server's analytics look at, if any.
	Frames *analytics.Latest
	// Snapshot asks a camera for a picture (api.ONVIFSnapshot); nil
	// takes none, leaving only the analytics' pictures.
	Snapshot Snapshot
	// Every, InFlight, Width, Quality and Space default to
	// PictureEvery, PictureInFlight, PictureWidth, PictureQuality and
	// PictureSpace.
	Every    time.Duration
	InFlight int
	Width    int
	Quality  int
	Space    int64
	// Now is the clock; default time.Now.
	Now func() time.Time

	once  sync.Once
	slots chan struct{}
	mu    sync.Mutex
	cams  map[int64]*camPicture
	swept time.Time
	work  sync.WaitGroup
	// checked is when the pictures' space was last checked, and
	// checking is true while it is.
	checked  time.Time
	checking bool
}

// camPicture is a camera's latest picture and who waits for the next.
type camPicture struct {
	// busy while a picture is being taken; waiting are the alarms that
	// get it.
	busy    bool
	waiting []waiter
	// tried is when the last picture was asked for; picture is the id
	// it was kept as (0 if none came), taken when.
	tried   time.Time
	picture int64
	taken   time.Time
	warned  time.Time
}

// waiter is an alarm waiting for its picture.
type waiter struct {
	id       int64
	kind     any
	priority any
}

func (p *Pictures) init() {
	p.once.Do(func() {
		n := p.InFlight
		if n <= 0 {
			n = PictureInFlight
		}
		p.slots = make(chan struct{}, n)
		p.cams = map[int64]*camPicture{}
		if p.Log == nil {
			p.Log = slog.Default()
		}
	})
}

func (p *Pictures) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

func (p *Pictures) every() time.Duration {
	if p.Every > 0 {
		return p.Every
	}
	return PictureEvery
}

// Run takes alarms' pictures until ctx ends.
func (p *Pictures) Run(ctx context.Context) {
	if p.Bus == nil {
		return
	}
	ch, stop := p.Bus.SubscribeQueue("alarm pictures", pictureQueue)
	defer stop()
	for {
		select {
		case <-ctx.Done():
			return
		case e, ok := <-ch:
			if !ok {
				return
			}
			p.Handle(ctx, e)
		}
	}
}

// Wait waits for the pictures being taken now.
func (p *Pictures) Wait() { p.work.Wait() }

// Handle takes the picture for an alarm.started event, if it is one of a
// camera's alarms. It never waits for a camera: a picture to take is
// taken in the background.
func (p *Pictures) Handle(ctx context.Context, e events.Event) {
	if e.Type != Started || e.CameraID == 0 {
		return
	}
	id := int64Of(e.Data["alarm_id"])
	if id <= 0 {
		return
	}
	p.init()
	now := p.now()
	if !e.At.IsZero() && now.Sub(e.At) > PictureLate {
		return
	}
	w := waiter{id: id, kind: e.Data["kind"], priority: e.Data["priority"]}
	p.mu.Lock()
	p.sweep(now)
	c := p.cams[e.CameraID]
	if c == nil {
		c = &camPicture{}
		p.cams[e.CameraID] = c
	}
	if c.busy {
		// The picture on its way is this alarm's too.
		if len(c.waiting) < maxSharing {
			c.waiting = append(c.waiting, w)
		}
		p.mu.Unlock()
		return
	}
	if since := now.Sub(c.tried); !c.tried.IsZero() && since >= 0 && since < p.every() {
		// Asked for lately: the same picture, or none if that failed.
		pic, taken := c.picture, c.taken
		p.mu.Unlock()
		if pic != 0 {
			p.share(ctx, e.CameraID, w, pic, taken)
		}
		return
	}
	c.busy, c.tried, c.waiting = true, now, []waiter{w}
	p.mu.Unlock()
	p.work.Add(1)
	go p.take(ctx, e.CameraID, now)
}

// sweep forgets the pictures of cameras with no alarm lately, now and
// then, so memory stays small. The caller holds p.mu.
func (p *Pictures) sweep(now time.Time) {
	if now.Sub(p.swept) < time.Minute && now.After(p.swept) {
		return
	}
	p.swept = now
	for id, c := range p.cams {
		if !c.busy && (now.Sub(c.tried) > p.every() || now.Before(c.tried)) && now.Sub(c.warned) > pictureWarnEvery {
			delete(p.cams, id)
		}
	}
}

// take takes a camera's picture, asked for at asked, keeps it once for
// the alarms waiting, and shares it with those that came while it was
// being kept.
func (p *Pictures) take(ctx context.Context, camID int64, asked time.Time) {
	defer p.work.Done()
	pic, taken, err := p.picture(ctx, camID, asked)
	var id int64
	if pic != nil {
		// Still busy, so alarms coming now wait for it too.
		p.mu.Lock()
		c := p.cams[camID]
		waiting := c.waiting
		c.waiting = nil
		p.mu.Unlock()
		id = p.keep(ctx, camID, waiting, pic, taken)
	}
	now := p.now()
	p.mu.Lock()
	c := p.cams[camID]
	late := c.waiting
	c.busy, c.waiting = false, nil
	c.picture, c.taken = id, taken
	warn := err != nil && ctx.Err() == nil && now.Sub(c.warned) >= pictureWarnEvery
	if warn {
		c.warned = now
	}
	p.mu.Unlock()
	if warn {
		p.Log.Info("alarms: no picture for the camera's alarms; trying again at its next alarm", "camera", camID, "err", err)
	}
	if id == 0 {
		return
	}
	for _, w := range late {
		p.share(ctx, camID, w, id, taken)
	}
}

// picture takes a camera's picture, asked for at asked: the analytics'
// newest if fresh, else the camera's snapshot, which counts as taken
// when asked for. It is privacy-covered and scaled.
func (p *Pictures) picture(ctx context.Context, camID int64, asked time.Time) ([]byte, time.Time, error) {
	img, at, fresh := p.Frames.Get(camID)
	if !fresh && p.Snapshot == nil {
		return nil, time.Time{}, errNoPicture
	}
	// The camera as it is now: its privacy zones may have changed since
	// the analytics covered theirs.
	cam, err := p.Store.Camera(ctx, camID)
	if err != nil {
		return nil, time.Time{}, err
	}
	if fresh {
		// The analytics covered the zones they had when they started
		// watching the camera, which they keep using for some seconds
		// after an admin changes them. Cover the zones as they are now
		// as well: covering a part twice changes nothing.
		pic, err := p.encode(analytics.Mask(img, cam.Privacy))
		return pic, at, err
	}
	wait := time.NewTimer(pictureTimeout)
	defer wait.Stop()
	select {
	case p.slots <- struct{}{}:
	case <-ctx.Done():
		return nil, time.Time{}, ctx.Err()
	case <-wait.C:
		return nil, time.Time{}, errBusy
	}
	// The turn lasts until the picture is ready, which keeps decoding and
	// scaling to as many at once too.
	defer func() { <-p.slots }()
	sctx, cancel := context.WithTimeout(ctx, pictureTimeout)
	b, err := p.Snapshot(sctx, cam)
	cancel()
	if err != nil {
		return nil, time.Time{}, err
	}
	shot, err := analytics.Decode(b)
	if err != nil {
		return nil, time.Time{}, err
	}
	pic, err := p.encode(analytics.Mask(shot, cam.Privacy))
	return pic, asked, err
}

// encode scales a picture down to the kept width and makes it a JPEG.
func (p *Pictures) encode(img image.Image) ([]byte, error) {
	width, quality := p.Width, p.Quality
	if width <= 0 {
		width = PictureWidth
	}
	if quality <= 0 || quality > 100 {
		quality = PictureQuality
	}
	b := img.Bounds()
	if b.Empty() {
		return nil, errors.New("the picture is empty")
	}
	if b.Dx() > width {
		h := max(1, int(math.Round(float64(b.Dy())*float64(width)/float64(b.Dx()))))
		small := image.NewRGBA(image.Rect(0, 0, width, h))
		draw.BiLinear.Scale(small, small.Bounds(), img, b, draw.Src, nil)
		img = small
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// keep keeps a picture once for the alarms waiting, announces it for
// each, and returns its id (0 when it was not kept).
func (p *Pictures) keep(ctx context.Context, camID int64, waiting []waiter, pic []byte, taken time.Time) int64 {
	ids := make([]int64, len(waiting))
	for i, w := range waiting {
		ids[i] = w.id
	}
	id, got, err := p.Store.SaveAlarmPicture(ctx, camID, taken, pic, ids)
	if err != nil {
		if ctx.Err() == nil {
			p.Log.Warn("alarms: cannot keep the picture of the camera's alarms", "camera", camID, "alarms", ids, "err", err)
		}
		return 0
	}
	for _, w := range waiting {
		if slices.Contains(got, w.id) { // not if gone, or it has one
			p.announce(camID, w, taken)
		}
	}
	if id != 0 {
		p.checkSpace(ctx)
	}
	return id
}

// share gives an alarm a picture kept already, and announces it.
func (p *Pictures) share(ctx context.Context, camID int64, w waiter, picture int64, taken time.Time) {
	ok, err := p.Store.ShareAlarmPicture(ctx, w.id, picture)
	if err != nil {
		if ctx.Err() == nil {
			p.Log.Warn("alarms: cannot keep an alarm's picture", "alarm", w.id, "camera", camID, "err", err)
		}
		return
	}
	if ok { // not if the alarm or picture is gone, or the alarm has one
		p.announce(camID, w, taken)
	}
}

// checkSpace removes the oldest pictures when they all take more than
// Space, at most every pictureCheckEvery and in the background. The
// caller is one of p.work.
func (p *Pictures) checkSpace(ctx context.Context) {
	now := p.now()
	p.mu.Lock()
	if p.checking || (!p.checked.IsZero() && now.Sub(p.checked) < pictureCheckEvery && !now.Before(p.checked)) {
		p.mu.Unlock()
		return
	}
	p.checking, p.checked = true, now
	p.mu.Unlock()
	space := p.Space
	if space <= 0 {
		space = PictureSpace
	}
	p.work.Add(1)
	go func() {
		defer p.work.Done()
		n, err := p.Store.PrunePictures(ctx, space)
		p.mu.Lock()
		p.checking = false
		p.mu.Unlock()
		if err != nil {
			if ctx.Err() == nil {
				p.Log.Warn("alarms: cannot remove old event pictures", "err", err)
			}
		} else if n > 0 {
			p.Log.Info("alarms: removed the oldest event pictures to keep within their space", "pictures", n, "bytes", space)
		}
	}()
}

// announce says an alarm has its picture.
func (p *Pictures) announce(camID int64, w waiter, taken time.Time) {
	if p.Bus == nil {
		return
	}
	data := map[string]any{"alarm_id": w.id, "taken_at": taken.UTC()}
	if w.kind != nil {
		data["kind"] = w.kind
	}
	if w.priority != nil {
		data["priority"] = w.priority
	}
	p.Bus.Publish(events.New(Picture, camID, data))
}

// int64Of reads an id from an event's data, as Go or JSON numbers.
func int64Of(v any) int64 {
	switch n := v.(type) {
	case int64:
		return n
	case int:
		return int64(n)
	case float64:
		return int64(n)
	}
	return 0
}
