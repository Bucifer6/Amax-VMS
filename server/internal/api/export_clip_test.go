package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestExportClip(t *testing.T) {
	api := newCameraAPI(t)
	clip := []byte("fake fragmented mp4 bytes")
	var gotQuery, gotUser, gotPass string
	media := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		gotUser, gotPass, _ = r.BasicAuth()
		if r.URL.Path != "/get" {
			http.NotFound(w, r)
			return
		}
		if strings.Contains(r.URL.RawQuery, "2020") {
			http.NotFound(w, r) // nothing recorded then
			return
		}
		w.Write(clip)
	}))
	t.Cleanup(media.Close)
	api.PlaybackURL, api.PlaybackClient = media.URL, media.Client()
	ts := httptest.NewTLSServer(api.Handler())
	t.Cleanup(ts.Close)

	if res, body := do(t, ts, "POST", "/api/v1/cameras", map[string]string{"address": "10.0.0.5", "username": "admin", "password": "right"}); res.StatusCode != http.StatusCreated {
		t.Fatalf("add camera: %d %s", res.StatusCode, body)
	}
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": "guard", "password": "viewer password 1", "role": "viewer"})
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": "op", "password": "operator password 1", "role": "operator"})
	guard := loginAs(t, ts, "guard", "viewer password 1")
	op := loginAs(t, ts, "op", "operator password 1")

	start := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	q := func(from, to time.Time, extra string) string {
		return "/api/v1/cameras/1/export?start=" + from.Format(time.RFC3339) + "&end=" + to.Format(time.RFC3339) + extra
	}
	if res, _ := doAs(t, ts, guard, "GET", q(start, start.Add(time.Minute), ""), nil); res.StatusCode != http.StatusForbidden {
		t.Fatalf("viewer export: %d", res.StatusCode)
	}
	res, body := doAs(t, ts, op, "GET", q(start, start.Add(90*time.Second), ""), nil)
	if res.StatusCode != http.StatusOK || string(body) != string(clip) {
		t.Fatalf("export: %d %q", res.StatusCode, body)
	}
	if cd := res.Header.Get("Content-Disposition"); !strings.Contains(cd, ".mp4") {
		t.Errorf("Content-Disposition: %q", cd)
	}
	if !strings.Contains(gotQuery, "path=cam1_hi") || !strings.Contains(gotQuery, "duration=90.000") || !strings.Contains(gotQuery, "format=fmp4") {
		t.Errorf("media query: %s", gotQuery)
	}
	if gotUser != "op" || gotPass != op {
		t.Errorf("media auth: %q", gotUser)
	}
	sum := sha256.Sum256(clip)
	log, _ := api.Store.AuditLog(context.Background(), 5)
	if len(log) == 0 || log[0].Action != "export" || !strings.Contains(log[0].Target, hex.EncodeToString(sum[:])) {
		t.Errorf("audit: %+v", log)
	}

	// The export can be checked by its SHA-256, in any letter case.
	hash := hex.EncodeToString(sum[:])
	res, body = doAs(t, ts, op, "GET", "/api/v1/exports/verify?sha256="+strings.ToUpper(hash), nil)
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"by":"op"`) || !strings.Contains(string(body), `"start":"2026-12-10T09:00:00Z"`) ||
		!strings.Contains(string(body), `"bytes":25`) {
		t.Errorf("verify: %d %s", res.StatusCode, body)
	}
	other := sha256.Sum256([]byte("changed"))
	if res, body := doAs(t, ts, op, "GET", "/api/v1/exports/verify?sha256="+hex.EncodeToString(other[:]), nil); res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"matches":[]`) {
		t.Errorf("verify changed file: %d %s", res.StatusCode, body)
	}
	if res, _ := doAs(t, ts, op, "GET", "/api/v1/exports/verify?sha256=abc", nil); res.StatusCode != http.StatusBadRequest {
		t.Errorf("verify bad hash: %d", res.StatusCode)
	}
	if res, _ := doAs(t, ts, guard, "GET", "/api/v1/exports/verify?sha256="+hash, nil); res.StatusCode != http.StatusForbidden {
		t.Errorf("viewer verify: %d", res.StatusCode)
	}
	// An operator limited to other cameras doesn't see this camera's export.
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]any{"username": "op2", "password": "operator password 2", "role": "operator",
		"camera_access": map[string]any{"groups": []string{"Elsewhere"}}})
	op2 := loginAs(t, ts, "op2", "operator password 2")
	if _, body := doAs(t, ts, op2, "GET", "/api/v1/exports/verify?sha256="+hash, nil); !strings.Contains(string(body), `"matches":[]`) {
		t.Errorf("limited verify: %s", body)
	}

	for name, path := range map[string]string{
		"too long":   q(start, start.Add(3*time.Hour), ""),
		"backwards":  q(start, start.Add(-time.Minute), ""),
		"bad time":   "/api/v1/cameras/1/export?start=noon&end=later",
		"bad stream": q(start, start.Add(time.Minute), "&stream=mid"),
	} {
		if res, _ := doAs(t, ts, op, "GET", path, nil); res.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: %d", name, res.StatusCode)
		}
	}
	if res, _ := doAs(t, ts, op, "GET", strings.Replace(q(start, start.Add(time.Minute), ""), "/1/", "/9/", 1), nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("unknown camera: %d", res.StatusCode)
	}
	old := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	if res, _ := doAs(t, ts, op, "GET", q(old, old.Add(time.Minute), "&stream=lo"), nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("nothing recorded: %d", res.StatusCode)
	}
}

func TestFileSafe(t *testing.T) {
	if got := fileSafe("Front door / gate #2", 3); got != "Front-door--gate-2" {
		t.Errorf("got %q", got)
	}
	if got := fileSafe("../..", 3); got != "camera-3" {
		t.Errorf("got %q", got)
	}
}

// An export the client stops half-way is still in the audit log: the
// footage partly left the system. Before, the entry was written with the
// request's context, which net/http had cancelled when the client went,
// so it was dropped.
func TestExportCutOffIsAudited(t *testing.T) {
	api := newCameraAPI(t)
	media := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A long clip: chunks until the server stops asking.
		chunk := []byte(strings.Repeat("x", 32<<10))
		for r.Context().Err() == nil {
			if _, err := w.Write(chunk); err != nil {
				return
			}
			w.(http.Flusher).Flush()
			time.Sleep(5 * time.Millisecond)
		}
	}))
	t.Cleanup(media.Close)
	api.PlaybackURL, api.PlaybackClient = media.URL, media.Client()
	ts := httptest.NewTLSServer(api.Handler())
	t.Cleanup(ts.Close)
	if res, body := do(t, ts, "POST", "/api/v1/cameras", map[string]string{"address": "10.0.0.5", "username": "admin", "password": "right"}); res.StatusCode != http.StatusCreated {
		t.Fatalf("add camera: %d %s", res.StatusCode, body)
	}
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": "op", "password": "operator password 1", "role": "operator"})
	op := loginAs(t, ts, "op", "operator password 1")

	start := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	req, _ := http.NewRequest("GET", ts.URL+"/api/v1/cameras/1/export?start="+start.Format(time.RFC3339)+"&end="+start.Add(time.Hour).Format(time.RFC3339), nil)
	req.Header.Set("Authorization", "Bearer "+op)
	res, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := res.Body.Read(make([]byte, 1024)); err != nil {
		t.Fatal(err)
	}
	res.Body.Close() // the client goes away
	ts.Client().CloseIdleConnections()

	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		log, _ := api.Store.AuditLog(context.Background(), 5)
		for _, e := range log {
			if e.Action == "export.incomplete" && e.Actor == "op" {
				return
			}
		}
	}
	t.Fatal("an export cut off half-way left no audit entry")
}
