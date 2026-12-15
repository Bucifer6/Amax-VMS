package api

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/events"
)

func TestWebhooksAPI(t *testing.T) {
	received := make(chan *http.Request, 1)
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(strings.NewReader(string(body)))
		received <- r
	}))
	defer receiver.Close()

	ts := newCameraServer(t)
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": "guard", "password": "viewer password 1", "role": "viewer"})
	guard := loginAs(t, ts, "guard", "viewer password 1")
	if res, _ := doAs(t, ts, guard, "GET", "/api/v1/webhooks", nil); res.StatusCode != http.StatusForbidden {
		t.Fatalf("viewer list webhooks: %d", res.StatusCode)
	}

	if res, _ := doAs(t, ts, token, "POST", "/api/v1/webhooks", map[string]any{"url": "ftp://x", "events": []string{"*"}}); res.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad webhook: %d", res.StatusCode)
	}
	res, body := doAs(t, ts, token, "POST", "/api/v1/webhooks", map[string]any{"url": receiver.URL, "events": []string{"camera.*"}})
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("add webhook: %d %s", res.StatusCode, body)
	}
	var hook struct {
		ID     int64  `json:"id"`
		Secret string `json:"secret"`
	}
	json.Unmarshal(body, &hook)
	if len(hook.Secret) != 64 {
		t.Fatalf("secret not returned on create: %s", body)
	}
	id := strconv.FormatInt(hook.ID, 10)

	// The secret is never listed again.
	_, body = doAs(t, ts, token, "GET", "/api/v1/webhooks", nil)
	if strings.Contains(string(body), hook.Secret) || !strings.Contains(string(body), receiver.URL) {
		t.Fatalf("list: %s", body)
	}

	// The test button delivers a signed event.
	if res, body := doAs(t, ts, token, "POST", "/api/v1/webhooks/"+id+"/test", nil); res.StatusCode != http.StatusOK {
		t.Fatalf("test webhook: %d %s", res.StatusCode, body)
	}
	r := <-received
	b, _ := io.ReadAll(r.Body)
	stamp, _ := strconv.ParseInt(r.Header.Get("X-AmaxVMS-Timestamp"), 10, 64)
	if r.Header.Get("X-AmaxVMS-Event") != events.WebhookTest ||
		!events.Verify(hook.Secret, r.Header.Get("X-AmaxVMS-Signature"), stamp, b, time.Minute, time.Now()) {
		t.Fatalf("bad test delivery: %v %s", r.Header, b)
	}

	if res, body := doAs(t, ts, token, "PATCH", "/api/v1/webhooks/"+id, map[string]any{"enabled": false}); res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"enabled":false`) {
		t.Fatalf("disable: %d %s", res.StatusCode, body)
	}
	if res, _ := doAs(t, ts, token, "PATCH", "/api/v1/webhooks/"+id, map[string]any{}); res.StatusCode != http.StatusBadRequest {
		t.Fatalf("empty patch: %d", res.StatusCode)
	}
	if res, _ := doAs(t, ts, token, "DELETE", "/api/v1/webhooks/"+id, nil); res.StatusCode != http.StatusNoContent {
		t.Fatalf("delete: %d", res.StatusCode)
	}
	if res, _ := doAs(t, ts, token, "POST", "/api/v1/webhooks/"+id+"/test", nil); res.StatusCode != http.StatusNotFound {
		t.Fatalf("test deleted: %d", res.StatusCode)
	}
}

// readEvents returns the event types on an SSE stream, until n are read or the stream times out.
func readEvents(t *testing.T, res *http.Response, n int) []string {
	t.Helper()
	got := make(chan string)
	go func() {
		sc := bufio.NewScanner(res.Body)
		for sc.Scan() {
			if typ, ok := strings.CutPrefix(sc.Text(), "event: "); ok {
				got <- typ
			}
		}
		close(got)
	}()
	var out []string
	timeout := time.After(2 * time.Second)
	for len(out) < n {
		select {
		case typ, ok := <-got:
			if !ok {
				return out
			}
			out = append(out, typ)
		case <-timeout:
			return out
		}
	}
	return out
}

func openStream(t *testing.T, ts *httptest.Server, tok string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest("GET", ts.URL+"/api/v1/events", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	res, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { res.Body.Close() })
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("stream: %d %s", res.StatusCode, res.Header.Get("Content-Type"))
	}
	// Wait for the ": connected" line so the subscription exists before events are sent.
	line, _ := bufio.NewReader(io.LimitReader(res.Body, 13)).ReadString('\n')
	if !strings.HasPrefix(line, ": connected") {
		t.Fatalf("first line %q", line)
	}
	return res
}

func TestEventStream(t *testing.T) {
	api := newCameraAPI(t)
	api.Bus = &events.Bus{}
	api.Log = slog.New(slog.NewTextHandler(io.Discard, nil))
	ts := httptest.NewTLSServer(api.Handler())
	t.Cleanup(ts.Close) // registered first so it runs after the streams are closed

	doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": "guard", "password": "viewer password 1", "role": "viewer"})
	guard := loginAs(t, ts, "guard", "viewer password 1")

	adminStream := openStream(t, ts, token)
	viewerStream := openStream(t, ts, guard)

	// A failed login is a security event, for admins only; adding a camera is for everyone.
	doAs(t, ts, "", "POST", "/api/v1/auth/login", map[string]string{"username": "guard", "password": "wrong"})
	if res, body := do(t, ts, "POST", "/api/v1/cameras", map[string]string{"address": "10.0.0.5", "username": "admin", "password": "right"}); res.StatusCode != http.StatusCreated {
		t.Fatalf("add camera: %d %s", res.StatusCode, body)
	}

	if got := readEvents(t, adminStream, 2); strings.Join(got, ",") != "security.login_failed,camera.added" {
		t.Errorf("admin stream = %v", got)
	}
	if got := readEvents(t, viewerStream, 2); strings.Join(got, ",") != "camera.added" {
		t.Errorf("viewer stream = %v", got)
	}
}

func TestStatusWithoutMediaMTX(t *testing.T) {
	ts := newCameraServer(t)
	res, body := do(t, ts, "GET", "/api/v1/status", nil)
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"available":false`) {
		t.Fatalf("status: %d %s", res.StatusCode, body)
	}
	// Without a bus the stream says so instead of hanging.
	if res, _ := do(t, ts, "GET", "/api/v1/events", nil); res.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("events without bus: %d", res.StatusCode)
	}
}

func TestAlarmsAPI(t *testing.T) {
	api := newCameraAPI(t)
	ts := httptest.NewTLSServer(api.Handler())
	t.Cleanup(ts.Close)
	ctx := context.Background()
	t0 := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Second)
	api.Store.StartAlarm(ctx, 1, "motion", "", t0)
	api.Store.StartAlarm(ctx, 2, "input", "DI_1", t0.Add(time.Minute))

	doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": "guard", "password": "viewer password 1", "role": "viewer"})
	guard := loginAs(t, ts, "guard", "viewer password 1")
	res, body := doAs(t, ts, guard, "GET", "/api/v1/alarms", nil)
	i1, i2 := strings.Index(string(body), `"camera_id":1`), strings.Index(string(body), `"camera_id":2`)
	if res.StatusCode != http.StatusOK || i1 < 0 || i2 < 0 || i2 > i1 {
		t.Fatalf("all alarms, newest first: %d %s", res.StatusCode, body)
	}
	_, body = doAs(t, ts, guard, "GET", "/api/v1/alarms?camera=1", nil)
	if strings.Contains(string(body), `"camera_id":2`) || !strings.Contains(string(body), `"kind":"motion"`) {
		t.Fatalf("camera 1: %s", body)
	}
	_, body = doAs(t, ts, guard, "GET", "/api/v1/alarms?before="+t0.Add(30*time.Second).Format(time.RFC3339), nil)
	if strings.Contains(string(body), `"camera_id":2`) || !strings.Contains(string(body), `"camera_id":1`) {
		t.Fatalf("before: %s", body)
	}
	_, body = doAs(t, ts, guard, "GET", "/api/v1/alarms?after="+t0.Add(30*time.Second).Format(time.RFC3339), nil)
	if strings.Contains(string(body), `"camera_id":1`) || !strings.Contains(string(body), `"camera_id":2`) {
		t.Fatalf("after: %s", body)
	}

	// Viewers can't acknowledge; operators can, once.
	if res, _ := doAs(t, ts, guard, "POST", "/api/v1/alarms/2/ack", nil); res.StatusCode != http.StatusForbidden {
		t.Fatalf("viewer ack: %d", res.StatusCode)
	}
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": "op", "password": "operator password 1", "role": "operator"})
	op := loginAs(t, ts, "op", "operator password 1")
	if res, body := doAs(t, ts, op, "POST", "/api/v1/alarms/2/ack", nil); res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"acked_by":"op"`) {
		t.Fatalf("ack: %d %s", res.StatusCode, body)
	}
	if res, _ := doAs(t, ts, op, "POST", "/api/v1/alarms/2/ack", nil); res.StatusCode != http.StatusConflict {
		t.Fatalf("second ack: %d", res.StatusCode)
	}
	_, body = doAs(t, ts, guard, "GET", "/api/v1/alarms?unacked=true", nil)
	if strings.Contains(string(body), `"camera_id":2`) || !strings.Contains(string(body), `"camera_id":1`) {
		t.Fatalf("unacked: %s", body)
	}
	for _, bad := range []string{"?camera=x", "?before=yesterday", "?after=soon"} {
		if res, _ := doAs(t, ts, guard, "GET", "/api/v1/alarms"+bad, nil); res.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: %d", bad, res.StatusCode)
		}
	}
}

// Alarms that start in the same millisecond are paged by before and
// before_id without losing or repeating one at the page boundary: the
// app sends the oldest alarm's start, as the server sent it, and its id.
func TestAlarmsPageThroughOneMillisecond(t *testing.T) {
	api := newCameraAPI(t)
	ts := httptest.NewTLSServer(api.Handler())
	t.Cleanup(ts.Close)
	ctx := context.Background()
	t0 := time.Now().UTC().Add(-time.Hour).Truncate(time.Millisecond).Add(123 * time.Millisecond)
	want := map[int64]bool{}
	for i := range 13 {
		at := t0
		switch {
		case i < 2:
			at = t0.Add(time.Second)
		case i > 10:
			at = t0.Add(-time.Second)
		}
		a, _, err := api.Store.StartAlarm(ctx, int64(i+1), "motion", "", at)
		if err != nil {
			t.Fatal(err)
		}
		want[a.ID] = true
	}
	type page struct {
		Alarms []struct {
			ID      int64  `json:"id"`
			Started string `json:"started_at"`
		} `json:"alarms"`
	}
	seen := map[int64]bool{}
	path := "/api/v1/alarms?limit=4"
	for range 10 {
		res, body := doAs(t, ts, token, "GET", path, nil)
		var p page
		if res.StatusCode != http.StatusOK || json.Unmarshal(body, &p) != nil {
			t.Fatalf("%s: %d %s", path, res.StatusCode, body)
		}
		if len(p.Alarms) == 0 {
			break
		}
		for _, a := range p.Alarms {
			if seen[a.ID] {
				t.Errorf("alarm %d listed twice", a.ID)
			}
			seen[a.ID] = true
		}
		last := p.Alarms[len(p.Alarms)-1]
		path = "/api/v1/alarms?limit=4&before=" + url.QueryEscape(last.Started) + "&before_id=" + strconv.FormatInt(last.ID, 10)
	}
	if len(seen) != len(want) {
		t.Errorf("listed %d of %d alarms: %v", len(seen), len(want), seen)
	}
	for _, bad := range []string{"0", "-1", "x", "1.5"} {
		res, body := doAs(t, ts, token, "GET", "/api/v1/alarms?before="+url.QueryEscape(t0.Format(time.RFC3339Nano))+"&before_id="+bad, nil)
		if res.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), "before_id must be a positive whole number") {
			t.Errorf("before_id=%s: %d %s", bad, res.StatusCode, body)
		}
	}
}
