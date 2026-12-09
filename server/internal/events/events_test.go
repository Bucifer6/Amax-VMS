package events

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

func TestBus(t *testing.T) {
	var b Bus
	ch, stop := b.Subscribe(1)
	b.Publish(New(CameraAdded, 1, nil))
	b.Publish(New(CameraAdded, 2, nil)) // dropped: buffer full, Publish must not block
	if e := <-ch; e.CameraID != 1 || e.Type != CameraAdded || len(e.ID) != 16 {
		t.Fatalf("got %+v", e)
	}
	stop()
	stop() // safe to call twice
	if _, ok := <-ch; ok {
		t.Fatal("channel open after stop")
	}
	b.Publish(New(CameraAdded, 3, nil)) // no subscribers left: no panic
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

type hooks []store.Webhook

func (h hooks) Webhooks(context.Context, bool) ([]store.Webhook, error) { return h, nil }

func TestDispatcherDeliversSignedAndRetries(t *testing.T) {
	const secret = "abc123"
	var calls atomic.Int32
	got := make(chan string, 4)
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

	d := &Dispatcher{
		Source: hooks{
			{ID: 1, URL: srv.URL, Events: []string{"camera.*"}, Secret: secret, Enabled: true},
			{ID: 2, URL: srv.URL, Events: []string{"*"}, Secret: secret, Enabled: false},
			{ID: 3, URL: srv.URL, Events: []string{"security.*"}, Secret: secret, Enabled: true},
		},
		Log:     slog.New(slog.NewTextHandler(io.Discard, nil)),
		Backoff: []time.Duration{10 * time.Millisecond, 10 * time.Millisecond},
	}
	var bus Bus
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go d.Run(ctx, &bus)
	time.Sleep(20 * time.Millisecond) // let Run subscribe
	bus.Publish(New(CameraOffline, 7, nil))

	select {
	case typ := <-got:
		if typ != CameraOffline {
			t.Fatalf("event header = %q", typ)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no delivery")
	}
	time.Sleep(50 * time.Millisecond)
	// One failed attempt plus one success, and nothing for the disabled or non-matching hooks.
	if n := calls.Load(); n != 2 {
		t.Fatalf("receiver called %d times, want 2", n)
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
