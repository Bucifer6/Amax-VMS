package events

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/outbound"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

func TestBus(t *testing.T) {
	b := Bus{Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	ch, stop := b.Subscribe(1)
	b.Publish(New(CameraAdded, 1, nil))
	b.Publish(New(CameraAdded, 2, nil)) // dropped: buffer full, Publish must not block
	if e := <-ch; e.CameraID != 1 || e.Type != CameraAdded || len(e.ID) != 16 {
		t.Fatalf("got %+v", e)
	}
	// Once there is room, the subscriber hears what it missed, then gets
	// new events again.
	b.Publish(New(CameraAdded, 3, nil))
	if e := <-ch; e.Type != Resync || e.Data["missed"] != int64(1) {
		t.Fatalf("got %+v, want a resync", e)
	}
	if e := <-ch; e.CameraID != 3 {
		t.Fatalf("got %+v", e)
	}
	if n := b.Dropped(); n != 1 {
		t.Errorf("dropped %d, want 1", n)
	}
	stop()
	stop() // safe to call twice
	if _, ok := <-ch; ok {
		t.Fatal("channel open after stop")
	}
	b.Publish(New(CameraAdded, 3, nil)) // no subscribers left: no panic
}

// TestBusResyncWithoutLaterEvent checks that a live subscriber that
// missed events in a burst is told so once it has room, even when nothing
// happens after the burst (finding QUAL-2). It used to hear only with
// the next event, whenever that came.
func TestBusResyncWithoutLaterEvent(t *testing.T) {
	b := Bus{Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	ch, stop := b.Subscribe(64)
	defer stop()
	for i := range 100 {
		b.Publish(New("alarm.started", int64(i+1), nil))
	}
	got := 0
	deadline := time.After(5 * time.Second)
	for {
		select {
		case e := <-ch:
			if e.Type != Resync {
				got++
				continue
			}
			if got != 64 || e.Data["missed"] != int64(36) {
				t.Fatalf("resync after %d events, %v", got, e.Data)
			}
			// Nothing more is sent, and it is told only once.
			select {
			case e := <-ch:
				t.Fatalf("then got %+v", e)
			case <-time.After(3 * resyncRetry):
			}
			return
		case <-deadline:
			t.Fatalf("got %d of 100 events and no resync", got)
		}
	}
}

// TestBusResyncAfterStop checks that a subscriber that missed events and
// then stopped isn't sent anything after its channel is closed.
func TestBusResyncAfterStop(t *testing.T) {
	b := Bus{Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	ch, stop := b.Subscribe(1)
	for i := range 5 {
		b.Publish(New(CameraAdded, int64(i+1), nil))
	}
	stop()
	time.Sleep(3 * resyncRetry) // a retry sending on the closed channel would panic
	for range ch {
	}
}

// TestBusQueue checks that a queue subscriber gets every event of a burst,
// in order, however slowly it reads, and that the publisher never waits.
func TestBusQueue(t *testing.T) {
	b := Bus{Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	ch, stop := b.SubscribeQueue("test", 1000)
	live, stopLive := b.Subscribe(4)
	defer stopLive()
	for i := range 500 {
		b.Publish(New(CameraOffline, int64(i+1), nil))
	}
	for i := range 500 {
		e := <-ch
		if e.CameraID != int64(i+1) {
			t.Fatalf("event %d is camera %d", i, e.CameraID)
		}
	}
	if n := b.Dropped(); n != 496 {
		t.Errorf("dropped %d, want 496, all for the live subscriber", n)
	}
	if len(live) != 4 {
		t.Errorf("live subscriber holds %d", len(live))
	}
	// Past its limit, a queue misses events too.
	small, stopSmall := b.SubscribeQueue("small", 2)
	defer stopSmall()
	for i := range 5 {
		b.Publish(New(CameraOnline, int64(i+1), nil))
	}
	time.Sleep(20 * time.Millisecond)
	got := 0
	for done := false; !done; {
		select {
		case <-small:
			got++
		case <-time.After(50 * time.Millisecond):
			done = true
		}
	}
	if got < 2 || got > 3 {
		t.Errorf("small queue got %d events", got)
	}
	stop()
	if _, ok := <-ch; ok {
		t.Fatal("queue open after stop")
	}
}

func TestSignVerify(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	body := []byte(`{"type":"camera.offline"}`)
	sig := Sign("s3cret", now.Unix(), body)
	if !Verify("s3cret", sig, now.Unix(), body, 5*time.Minute, now) {
		t.Fatal("valid signature rejected")
	}
	if Verify("other", sig, now.Unix(), body, 5*time.Minute, now) {
		t.Fatal("wrong secret accepted")
	}
	if Verify("s3cret", sig, now.Unix(), []byte(`{}`), 5*time.Minute, now) {
		t.Fatal("tampered body accepted")
	}
	if Verify("s3cret", sig, now.Unix(), body, 5*time.Minute, now.Add(10*time.Minute)) {
		t.Fatal("old delivery accepted")
	}
}

func openStore(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestDispatcherDeliversSignedAndRetries(t *testing.T) {
	db := openStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var calls atomic.Int32
	got := make(chan string, 4)
	var secret string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		body, _ := io.ReadAll(r.Body)
		ts, _ := strconv.ParseInt(r.Header.Get("X-AmaxVMS-Timestamp"), 10, 64)
		if !Verify(secret, r.Header.Get("X-AmaxVMS-Signature"), ts, body, time.Minute, time.Now()) {
			t.Errorf("bad signature on attempt %d", n)
		}
		if n == 1 {
			w.WriteHeader(http.StatusInternalServerError) // first attempt fails, retry should follow
			return
		}
		got <- r.Header.Get("X-AmaxVMS-Event")
	}))
	defer srv.Close()
	hook, err := db.AddWebhook(ctx, srv.URL, []string{"camera.*"})
	if err != nil {
		t.Fatal(err)
	}
	secret = hook.Secret
	off, _ := db.AddWebhook(ctx, srv.URL, []string{"*"})
	db.SetWebhookEnabled(ctx, off.ID, false)
	db.AddWebhook(ctx, srv.URL, []string{"security.*"})

	d := &Dispatcher{Source: db, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Backoff: []time.Duration{10 * time.Millisecond}}
	var bus Bus
	go d.Run(ctx, &bus)
	time.Sleep(20 * time.Millisecond) // let Run subscribe
	bus.Publish(New(CameraOffline, 7, nil))

	select {
	case typ := <-got:
		if typ != CameraOffline {
			t.Fatalf("event header = %q", typ)
		}
	case <-time.After(dbWait):
		t.Fatal("no delivery")
	}
	time.Sleep(50 * time.Millisecond)
	// One failed attempt plus one success, and nothing for the disabled or non-matching hooks.
	if n := calls.Load(); n != 2 {
		t.Fatalf("receiver called %d times, want 2", n)
	}
	h, _ := db.Webhook(ctx, hook.ID, false)
	if h.LastSuccess == nil || h.LastFailure == nil || h.LastError != "receiver answered HTTP 500" || h.Pending != 0 || h.GaveUp != 0 {
		t.Errorf("delivery state %+v", h)
	}
}

// TestDispatcherKeepsDeliveriesThroughOutages checks that events wait,
// in order, while the receiver is down and while the server is stopped,
// and that a delivery is given up only after MaxAge.
func TestDispatcherKeepsDeliveriesThroughOutages(t *testing.T) {
	db := openStore(t)
	var mu sync.Mutex
	down := true
	var got []string
	// The receiver drops repeats by X-AmaxVMS-Delivery, as the README
	// asks: a try that was on its way when the first dispatcher stopped
	// can arrive after the receiver is back, and is sent again by the
	// next one, which never heard it got there.
	seen := map[string]bool{}
	var repeats []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if down {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		var e Event
		json.NewDecoder(r.Body).Decode(&e)
		id := r.Header.Get("X-AmaxVMS-Delivery")
		if seen[id] {
			repeats = append(repeats, fmt.Sprint(e.CameraID))
			return
		}
		seen[id] = true
		got = append(got, fmt.Sprint(e.CameraID))
	}))
	defer srv.Close()
	hook, err := db.AddWebhook(context.Background(), srv.URL, []string{"*"})
	if err != nil {
		t.Fatal(err)
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))

	// While the receiver is down, a burst of events waits for it.
	var bus Bus
	ctx, stop := context.WithCancel(context.Background())
	d := &Dispatcher{Source: db, Log: quiet, Backoff: []time.Duration{20 * time.Millisecond}}
	done := make(chan struct{})
	go func() { d.Run(ctx, &bus); close(done) }()
	time.Sleep(20 * time.Millisecond)
	for i := range 50 {
		bus.Publish(New(CameraOffline, int64(i+1), nil))
	}
	var h store.Webhook
	for deadline := time.Now().Add(dbWait); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if h, _ = db.Webhook(context.Background(), hook.ID, false); h.Pending == 50 && h.LastFailure != nil {
			break
		}
	}
	stop() // the server stops
	<-done
	if h.Pending != 50 || h.LastFailure == nil {
		t.Fatalf("waiting %d, last failure %v", h.Pending, h.LastFailure)
	}

	// After a restart, with the receiver back, they arrive in order.
	mu.Lock()
	down = false
	mu.Unlock()
	ctx, stop = context.WithCancel(context.Background())
	defer stop()
	d = &Dispatcher{Source: db, Log: quiet, Backoff: []time.Duration{20 * time.Millisecond}}
	go d.Run(ctx, &Bus{})
	deadline := time.Now().Add(dbWait)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(got)
		mu.Unlock()
		if n == 50 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	for i, c := range got {
		if c != fmt.Sprint(i+1) {
			t.Fatalf("delivery %d was camera %s: %v", i, c, got)
		}
	}
	if len(got) != 50 {
		t.Fatalf("got %d deliveries", len(got))
	}
	// Only the try on its way at the stop can come again.
	if len(repeats) > 1 || (len(repeats) == 1 && repeats[0] != "1") {
		t.Fatalf("sent again: %v", repeats)
	}
	down = true
	mu.Unlock()

	// A receiver that stays down past MaxAge loses the event, which is
	// counted and explained.
	var bus2 Bus
	ctx2, stop2 := context.WithCancel(context.Background())
	defer stop2()
	d2 := &Dispatcher{Source: db, Log: quiet, Backoff: []time.Duration{10 * time.Millisecond}, MaxAge: 50 * time.Millisecond}
	go d2.Run(ctx2, &bus2)
	time.Sleep(20 * time.Millisecond)
	bus2.Publish(New(CameraOnline, 99, nil))
	deadline = time.Now().Add(dbWait)
	for time.Now().Before(deadline) {
		h, _ = db.Webhook(context.Background(), hook.ID, false)
		if h.GaveUp == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if h.GaveUp != 1 || h.Pending != 0 || h.LastError != "receiver answered HTTP 503" {
		t.Errorf("after giving up: %+v", h)
	}
}

// A receiver that refuses one event for good (HTTP 400) gets it once, and
// the events after it still arrive, in order; one that is busy (429) gets
// it again (review R2).
func TestDispatcherSkipsRefusedDeliveries(t *testing.T) {
	db := openStore(t)
	var mu sync.Mutex
	var got []string
	tries := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		typ := r.Header.Get("X-AmaxVMS-Event")
		tries[typ]++
		switch {
		case typ == CameraOffline:
			w.WriteHeader(http.StatusBadRequest)
			return
		case typ == RecordingStart && tries[typ] == 1:
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		got = append(got, typ)
	}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	hook, err := db.AddWebhook(ctx, srv.URL, []string{"*"})
	if err != nil {
		t.Fatal(err)
	}
	// Retries wait long enough that a refused event retried would show.
	d := &Dispatcher{Source: db, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Backoff: []time.Duration{20 * time.Millisecond}}
	var bus Bus
	go d.Run(ctx, &bus)
	time.Sleep(20 * time.Millisecond)
	for _, typ := range []string{CameraOffline, RecordingStart, CameraOnline} {
		bus.Publish(New(typ, 1, nil))
	}
	for deadline := time.Now().Add(dbWait); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		mu.Lock()
		n := len(got)
		mu.Unlock()
		if n == 2 {
			break
		}
	}
	time.Sleep(100 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(got, []string{RecordingStart, CameraOnline}) || tries[CameraOffline] != 1 || tries[RecordingStart] != 2 {
		t.Fatalf("delivered %v, tries %v", got, tries)
	}
	if h, _ := db.Webhook(ctx, hook.ID, false); h.GaveUp != 1 || h.Pending != 0 || h.LastError != "receiver answered HTTP 429" {
		t.Errorf("webhook: %+v", h)
	}
}

func TestFinalDeliveryErrors(t *testing.T) {
	for err, want := range map[error]bool{
		statusError{code: 400}:                        true,
		statusError{code: 404}:                        true,
		statusError{code: 422}:                        true,
		statusError{code: 301, location: "https://x"}: true,
		statusError{code: 408}:                        false,
		statusError{code: 425}:                        false,
		statusError{code: 429}:                        false,
		statusError{code: 500}:                        false,
		statusError{code: 503}:                        false,
		fmt.Errorf("dial: %w", outbound.ErrRefused):   true,
		errors.New("connection refused"):              false,
	} {
		if final(err) != want {
			t.Errorf("%v: final %v", err, !want)
		}
	}
	if got := (statusError{code: 301, location: "https://hooks.example/x"}).Error(); got != "receiver answered HTTP 301, sending it to https://hooks.example/x; set the webhook to that address" {
		t.Errorf("redirect: %s", got)
	}
}

func TestDeliverNowReportsFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	d := &Dispatcher{Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	err := d.DeliverNow(context.Background(), store.Webhook{URL: srv.URL, Secret: "x"}, New(WebhookTest, 0, nil))
	if err == nil {
		t.Fatal("expected an error for HTTP 404")
	}
}

func TestWebhookCannotReachThisComputer(t *testing.T) {
	defer func(v bool) { outbound.AllowLoopback = v }(outbound.AllowLoopback)
	outbound.AllowLoopback = false
	hit := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit = true }))
	defer srv.Close()
	d := &Dispatcher{}
	err := d.DeliverNow(context.Background(), store.Webhook{URL: srv.URL + "/hook", Secret: "s"}, Event{Type: "test", ID: "1"})
	if !errors.Is(err, outbound.ErrRefused) || hit {
		t.Fatalf("got %v, reached %v: a webhook must not call the server's own computer", err, hit)
	}
}

// receiver is a webhook receiver that fails while down, and records the
// camera of each event it takes.
type receiver struct {
	mu   sync.Mutex
	down bool
	got  []int64
	srv  *httptest.Server
}

func newReceiver(t *testing.T, down bool) *receiver {
	r := &receiver{down: down}
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.down {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		var e Event
		json.NewDecoder(req.Body).Decode(&e)
		r.got = append(r.got, e.CameraID)
	}))
	t.Cleanup(r.srv.Close)
	return r
}

func (r *receiver) setDown(down bool) {
	r.mu.Lock()
	r.down = down
	r.mu.Unlock()
}

// dbWait is how long a test waits for the dispatcher to save or send
// something. It returns as soon as that happens; the long limit is for
// test machines whose disks commit slowly, such as GitHub's Windows
// runners, where 50 saves can take more than 5 seconds.
const dbWait = 30 * time.Second

// waitFor polls cond for up to dbWait.
func waitFor(cond func() bool) bool {
	for deadline := time.Now().Add(dbWait); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if cond() {
			return true
		}
	}
	return cond()
}

// runDispatcher runs d until the test ends, or stop is called.
func runDispatcher(t *testing.T, d *Dispatcher, bus *Bus) (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { d.Run(ctx, bus); close(done) }()
	time.Sleep(20 * time.Millisecond) // let Run subscribe
	stop = func() { cancel(); <-done }
	t.Cleanup(stop)
	return stop
}

// TestWebhookAfterClockSetBack checks that a delivery that failed while
// the clock was a day ahead doesn't hold up the webhook for a day once
// the clock is set right, even across a restart (finding QUAL-3).
func TestWebhookAfterClockSetBack(t *testing.T) {
	db := openStore(t)
	rcv := newReceiver(t, true)
	hook, err := db.AddWebhook(context.Background(), rcv.srv.URL, []string{"*"})
	if err != nil {
		t.Fatal(err)
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	backoff := []time.Duration{200 * time.Millisecond, time.Hour}
	ahead := &Dispatcher{Source: db, Log: quiet, Backoff: backoff, now: func() time.Time { return time.Now().Add(24 * time.Hour) }}
	var bus Bus
	stop := runDispatcher(t, ahead, &bus)
	bus.Publish(New(CameraOffline, 1, nil))
	if !waitFor(func() bool { h, _ := db.Webhook(context.Background(), hook.ID, false); return h.LastFailure != nil }) {
		t.Fatal("no failed attempt")
	}
	stop() // the clock is set right, and the server restarted

	rcv.setDown(false)
	var bus2 Bus
	runDispatcher(t, &Dispatcher{Source: db, Log: quiet, Backoff: backoff}, &bus2)
	bus2.Publish(New(CameraOffline, 2, nil))
	if !waitFor(func() bool { rcv.mu.Lock(); defer rcv.mu.Unlock(); return len(rcv.got) == 2 }) {
		next, _, _ := db.NextWebhookDelivery(context.Background(), hook.ID)
		t.Fatalf("delivered %v; the first waits until %v", rcv.got, time.Until(next.Next).Round(time.Minute))
	}
}

// TestWebhookGivesUpAfterTryingEvenIfMadeAhead checks that a delivery
// made while the clock was ahead is still given up once it has been
// tried for MaxAge, although by the clock it is not that old.
func TestWebhookGivesUpAfterTryingEvenIfMadeAhead(t *testing.T) {
	db := openStore(t)
	rcv := newReceiver(t, true)
	hook, err := db.AddWebhook(context.Background(), rcv.srv.URL, []string{"*"})
	if err != nil {
		t.Fatal(err)
	}
	ago := time.Now().Add(24 * time.Hour).UnixMilli()
	if err := db.QueueWebhookDeliveries(context.Background(), []int64{hook.ID}, "e1", CameraOffline, []byte(`{}`), time.UnixMilli(ago)); err != nil {
		t.Fatal(err)
	}
	d := &Dispatcher{Source: db, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Backoff: []time.Duration{20 * time.Millisecond}, MaxAge: 200 * time.Millisecond}
	runDispatcher(t, d, &Bus{})
	var h store.Webhook
	if !waitFor(func() bool { h, _ = db.Webhook(context.Background(), hook.ID, false); return h.GaveUp == 1 }) {
		t.Fatalf("not given up: %+v", h)
	}
}

// TestWebhookKeepsTryingWhileClockJumped checks that while the clock has
// jumped ahead (ClockHeld), deliveries aren't given up for looking old,
// only after being tried for MaxAge.
func TestWebhookKeepsTryingWhileClockJumped(t *testing.T) {
	db := openStore(t)
	rcv := newReceiver(t, true)
	hook, err := db.AddWebhook(context.Background(), rcv.srv.URL, []string{"*"})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.QueueWebhookDeliveries(context.Background(), []int64{hook.ID}, "e1", CameraOffline, []byte(`{"camera_id":5}`), time.Now()); err != nil {
		t.Fatal(err)
	}
	var held atomic.Bool
	held.Store(true)
	d := &Dispatcher{Source: db, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Backoff: []time.Duration{20 * time.Millisecond}, MaxAge: time.Hour,
		now: func() time.Time { return time.Now().Add(48 * time.Hour) }}
	d.SetClockHeld(held.Load)
	runDispatcher(t, d, &Bus{})
	if !waitFor(func() bool { h, _ := db.Webhook(context.Background(), hook.ID, false); return h.LastFailure != nil }) {
		t.Fatal("no failed attempt")
	}
	time.Sleep(100 * time.Millisecond)
	rcv.setDown(false)
	if !waitFor(func() bool { rcv.mu.Lock(); defer rcv.mu.Unlock(); return len(rcv.got) == 1 }) {
		h, _ := db.Webhook(context.Background(), hook.ID, false)
		t.Fatalf("not delivered: %+v", h)
	}
}

// TestWebhookKeepsTryingAfterSmallClockJump checks that a jump ahead by
// less than a day, which doesn't pause anything, doesn't make a delivery
// look old enough to give up (finding QUAL-3).
func TestWebhookKeepsTryingAfterSmallClockJump(t *testing.T) {
	db := openStore(t)
	rcv := newReceiver(t, true)
	hook, err := db.AddWebhook(context.Background(), rcv.srv.URL, []string{"*"})
	if err != nil {
		t.Fatal(err)
	}
	var ahead atomic.Int64
	d := &Dispatcher{Source: db, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Backoff: []time.Duration{20 * time.Millisecond}, MaxAge: time.Hour,
		now: func() time.Time { return time.Now().Add(time.Duration(ahead.Load())) }}
	var bus Bus
	runDispatcher(t, d, &bus)
	bus.Publish(New(CameraOffline, 7, nil))
	if !waitFor(func() bool { h, _ := db.Webhook(context.Background(), hook.ID, false); return h.LastFailure != nil }) {
		t.Fatal("no failed attempt")
	}
	ahead.Store(int64(time.Hour)) // MaxAge here stands for a day
	time.Sleep(300 * time.Millisecond)
	if h, _ := db.Webhook(context.Background(), hook.ID, false); h.GaveUp != 0 || h.Pending != 1 {
		t.Fatalf("after the clock jumped: %+v", h)
	}
	rcv.setDown(false)
	if !waitFor(func() bool { rcv.mu.Lock(); defer rcv.mu.Unlock(); return len(rcv.got) == 1 }) {
		h, _ := db.Webhook(context.Background(), hook.ID, false)
		t.Fatalf("not delivered: %+v", h)
	}
}

// TestWebhookAgeLeavesOutClockJumps checks that once a receiver has been
// failing for MaxAge, a delivery that only looks MaxAge old because the
// clock jumped ahead since it was made is still tried (finding QUAL-3).
func TestWebhookAgeLeavesOutClockJumps(t *testing.T) {
	db := openStore(t)
	rcv := newReceiver(t, true)
	hook, err := db.AddWebhook(context.Background(), rcv.srv.URL, []string{"*"})
	if err != nil {
		t.Fatal(err)
	}
	var ahead atomic.Int64
	d := &Dispatcher{Source: db, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Backoff: []time.Duration{50 * time.Millisecond}, MaxAge: time.Second,
		now: func() time.Time { return time.Now().Add(time.Duration(ahead.Load())) }}
	var bus Bus
	runDispatcher(t, d, &bus)
	bus.Publish(New(CameraOffline, 1, nil)) // tried for MaxAge, then given up
	time.Sleep(500 * time.Millisecond)
	bus.Publish(New(CameraOffline, 2, nil)) // waits behind it
	time.Sleep(100 * time.Millisecond)
	ahead.Store(int64(time.Hour))
	var h store.Webhook
	if !waitFor(func() bool { h, _ = db.Webhook(context.Background(), hook.ID, false); return h.GaveUp > 0 }) {
		t.Fatalf("the first not given up: %+v", h)
	}
	rcv.setDown(false)
	if !waitFor(func() bool { rcv.mu.Lock(); defer rcv.mu.Unlock(); return len(rcv.got) == 1 }) {
		h, _ = db.Webhook(context.Background(), hook.ID, false)
		t.Fatalf("the second not delivered: %+v", h)
	}
	if h, _ = db.Webhook(context.Background(), hook.ID, false); h.GaveUp != 1 || rcv.got[0] != 2 {
		t.Fatalf("got %v: %+v", rcv.got, h)
	}
}

// TestWebhookKeepsTryingOldDeliveriesAfterRestart checks that deliveries
// that look old when the server starts (the clock may have jumped while
// it was stopped) aren't given up at the first failure, only once the
// receiver has been failing for MaxAge while the server ran; then the
// rest of the old ones go quickly, one try each (finding QUAL-3).
func TestWebhookKeepsTryingOldDeliveriesAfterRestart(t *testing.T) {
	db := openStore(t)
	var mu sync.Mutex
	down, tries := true, 0
	var got []int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		tries++
		if down {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		var e Event
		json.NewDecoder(r.Body).Decode(&e)
		got = append(got, e.CameraID)
	}))
	defer srv.Close()
	hook, err := db.AddWebhook(context.Background(), srv.URL, []string{"*"})
	if err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-25 * time.Hour)
	for i := range 10 {
		body := fmt.Appendf(nil, `{"camera_id":%d}`, i+1)
		if err := db.QueueWebhookDeliveries(context.Background(), []int64{hook.ID}, fmt.Sprint("e", i), CameraOffline, body, old); err != nil {
			t.Fatal(err)
		}
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))

	// Old by the clock, but the receiver has failed only for a moment.
	d := &Dispatcher{Source: db, Log: quiet, Backoff: []time.Duration{20 * time.Millisecond}}
	stop := runDispatcher(t, d, &Bus{})
	if !waitFor(func() bool { mu.Lock(); defer mu.Unlock(); return tries >= 5 }) {
		t.Fatal("not tried again")
	}
	if h, _ := db.Webhook(context.Background(), hook.ID, false); h.GaveUp != 0 || h.Pending != 10 {
		t.Fatalf("after a few failures: %+v", h)
	}
	mu.Lock()
	down = false
	mu.Unlock()
	if !waitFor(func() bool { mu.Lock(); defer mu.Unlock(); return len(got) == 10 }) {
		t.Fatalf("delivered %v", got)
	}
	// The receiver has them all; wait until the server has also noted the
	// last as delivered, or stopping now leaves it to be sent again.
	if !waitFor(func() bool { h, _ := db.Webhook(context.Background(), hook.ID, false); return h.Pending == 0 }) {
		t.Fatal("deliveries not noted as sent")
	}
	stop()

	// Once the receiver has failed for MaxAge, old deliveries go one try
	// each, rather than each being tried for MaxAge.
	for i := range 10 {
		if err := db.QueueWebhookDeliveries(context.Background(), []int64{hook.ID}, fmt.Sprint("f", i), CameraOffline, []byte(`{}`), old); err != nil {
			t.Fatal(err)
		}
	}
	mu.Lock()
	down, tries = true, 0
	mu.Unlock()
	d = &Dispatcher{Source: db, Log: quiet, Backoff: []time.Duration{50 * time.Millisecond}, MaxAge: 200 * time.Millisecond}
	runDispatcher(t, d, &Bus{})
	var h store.Webhook
	if !waitFor(func() bool { h, _ = db.Webhook(context.Background(), hook.ID, false); return h.GaveUp == 10 }) {
		t.Fatalf("not given up: %+v", h)
	}
	mu.Lock()
	defer mu.Unlock()
	if tries > 20 {
		t.Errorf("%d tries for 10 old deliveries", tries)
	}
}

// flakyStore fails to load a webhook a few times, as a busy database
// might, then works.
type flakyStore struct {
	*store.Store
	fails atomic.Int32
}

func (f *flakyStore) Webhook(ctx context.Context, id int64, withSecret bool) (store.Webhook, error) {
	if f.fails.Add(-1) >= 0 {
		return store.Webhook{}, errors.New("database is locked")
	}
	return f.Store.Webhook(ctx, id, withSecret)
}

// TestWebhookWorkerOutlastsLoadErrors checks that a worker that can't load
// its webhook for a moment tries again, rather than stopping until the
// next event (finding QUAL-6).
func TestWebhookWorkerOutlastsLoadErrors(t *testing.T) {
	db := openStore(t)
	rcv := newReceiver(t, false)
	hook, err := db.AddWebhook(context.Background(), rcv.srv.URL, []string{"*"})
	if err != nil {
		t.Fatal(err)
	}
	defer func(d time.Duration) { storeRetry = d }(storeRetry)
	storeRetry = 20 * time.Millisecond
	src := &flakyStore{Store: db}
	src.fails.Store(3)
	d := &Dispatcher{Source: src, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	var bus Bus
	runDispatcher(t, d, &bus)
	bus.Publish(New(CameraOffline, 3, nil))
	if !waitFor(func() bool { rcv.mu.Lock(); defer rcv.mu.Unlock(); return len(rcv.got) == 1 }) {
		h, _ := db.Webhook(context.Background(), hook.ID, false)
		t.Fatalf("not delivered: %+v", h)
	}
}
