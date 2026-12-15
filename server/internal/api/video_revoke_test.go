package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/media"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// fakeMediaMTX answers MediaMTX's session lists and kicks.
type fakeMediaMTX struct {
	mu       sync.Mutex
	sessions map[string][]map[string]string // kind -> sessions
	kicked   []string                       // "kind/id"
	kick     chan string
}

func (f *fakeMediaMTX) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if u, p, ok := r.BasicAuth(); !ok || u != "amaxvms-server" || p != "api-secret" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/v3/"), "/")
	switch {
	case r.Method == "GET" && len(parts) == 2 && parts[1] == "list":
		list, ok := f.sessions[parts[0]]
		if !ok {
			http.NotFound(w, r) // a server that is off, such as plain RTSP
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"pageCount": 1, "itemCount": len(list), "items": list})
	case r.Method == "POST" && len(parts) == 3 && parts[1] == "kick":
		list := f.sessions[parts[0]]
		for i, s := range list {
			if s["id"] == parts[2] {
				f.sessions[parts[0]] = append(list[:i:i], list[i+1:]...)
				f.kicked = append(f.kicked, parts[0]+"/"+parts[2])
				if f.kick != nil {
					f.kick <- parts[0] + "/" + parts[2]
				}
				w.WriteHeader(http.StatusOK)
				return
			}
		}
		http.NotFound(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeMediaMTX) kicks() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.kicked...)
}

// videoServer is an API with two cameras, a fake MediaMTX behind it,
// and a way to open streams through media-auth.
func videoServer(t *testing.T) (*Server, *httptest.Server, *fakeMediaMTX, func(tok, id, kind, path string)) {
	t.Helper()
	s := newCameraAPI(t)
	s.MediaAPIUser, s.MediaAPIPass = "amaxvms-server", "api-secret"
	for i := 1; i <= 2; i++ {
		c := store.Camera{Name: fmt.Sprintf("cam %d", i), DeviceURL: fmt.Sprintf("http://10.0.0.%d/onvif/device_service", i)}
		if err := s.Store.AddCamera(context.Background(), &c); err != nil {
			t.Fatal(err)
		}
	}
	fake := &fakeMediaMTX{sessions: map[string][]map[string]string{"rtspssessions": {}, "webrtcsessions": {}, "hlssessions": {}}}
	mtx := httptest.NewServer(fake)
	t.Cleanup(mtx.Close)
	s.Monitor = &media.Monitor{APIURL: mtx.URL, APIUser: "amaxvms-server", APIPass: "api-secret"}
	ts := httptest.NewTLSServer(s.Handler())
	t.Cleanup(ts.Close)
	auth := s.MediaAuthHandler()
	open := func(tok, id, kind, path string) {
		t.Helper()
		proto := map[string]string{"rtspssessions": "rtsp", "webrtcsessions": "webrtc", "hlssessions": "hls"}[kind]
		b, _ := json.Marshal(map[string]string{"ip": "10.0.0.9", "token": tok, "action": "read", "path": path, "protocol": proto, "id": id})
		rec := httptest.NewRecorder()
		auth.ServeHTTP(rec, httptest.NewRequest("POST", "/media-auth", bytes.NewReader(b)))
		if rec.Code != http.StatusOK {
			t.Fatalf("open %s: %d", path, rec.Code)
		}
		fake.mu.Lock()
		fake.sessions[kind] = append(fake.sessions[kind], map[string]string{"id": id, "path": path, "state": "read"})
		fake.mu.Unlock()
	}
	return s, ts, fake, open
}

// What media-auth tells MediaMTX: the stream may play until the session
// would end by itself, at most 12 hours from its last use, not for the
// session's whole 30 days (MEDIA-1).
func TestMediaAuthExpiryFollowsTheSession(t *testing.T) {
	s, ts, _, _ := videoServer(t)
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": "guard", "password": "viewer password 1", "role": "viewer"})
	tok := loginAs(t, ts, "guard", "viewer password 1")
	b, _ := json.Marshal(map[string]string{"ip": "10.0.0.9", "token": tok, "action": "read", "path": "cam1_hi", "protocol": "webrtc", "id": "11111111-1111-1111-1111-111111111111"})
	rec := httptest.NewRecorder()
	s.MediaAuthHandler().ServeHTTP(rec, httptest.NewRequest("POST", "/media-auth", bytes.NewReader(b)))
	var out struct{ ExpireAt time.Time }
	json.Unmarshal(rec.Body.Bytes(), &out)
	if rec.Code != http.StatusOK || out.ExpireAt.IsZero() || time.Until(out.ExpireAt) > store.SessionIdle+time.Minute {
		t.Errorf("media-auth: %d %s, want an expiry at most %v away", rec.Code, rec.Body, store.SessionIdle)
	}
}

// Ending a user's sessions, disabling or removing them, or taking
// cameras from them closes the video they already have open: MediaMTX
// only asks when a stream opens, so before, an open stream played on for
// up to 30 days (MEDIA-1). Streams that still may play are left alone.
func TestEndedAccessClosesOpenVideo(t *testing.T) {
	s, ts, fake, open := videoServer(t)
	for _, u := range []string{"guard", "amy", "op"} {
		doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": u, "password": "viewer password 1", "role": "viewer"})
	}
	guard := loginAs(t, ts, "guard", "viewer password 1")
	amy := loginAs(t, ts, "amy", "viewer password 1")
	op := loginAs(t, ts, "op", "viewer password 1")
	open(guard, "00000000-0000-0000-0000-0000000000g1", "webrtcsessions", "cam1_hi")
	open(amy, "00000000-0000-0000-0000-0000000000a1", "rtspssessions", "cam1_hi")
	open(amy, "00000000-0000-0000-0000-0000000000a2", "rtspssessions", "cam2_lo")
	open(op, "00000000-0000-0000-0000-0000000000o1", "hlssessions", "cam2_hi")

	ctx := context.Background()
	if n, err := s.CloseRevokedVideo(ctx); err != nil || n != 0 {
		t.Fatalf("nothing changed, yet %d closed (%v)", n, err)
	}
	doAs(t, ts, token, "DELETE", "/api/v1/users/"+itoa(userID(t, ts, "guard"))+"/sessions", nil)
	doAs(t, ts, token, "PATCH", "/api/v1/users/"+itoa(userID(t, ts, "amy")), map[string]any{"camera_access": map[string]any{"cameras": []int64{1}}})
	if n, err := s.CloseRevokedVideo(ctx); err != nil || n != 2 {
		t.Errorf("closed %d (%v), want 2", n, err)
	}
	want := []string{"rtspssessions/00000000-0000-0000-0000-0000000000a2", "webrtcsessions/00000000-0000-0000-0000-0000000000g1"}
	got := fake.kicks()
	sort.Strings(got)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("kicked %v, want %v", got, want)
	}

	doAs(t, ts, token, "PATCH", "/api/v1/users/"+itoa(userID(t, ts, "op")), map[string]any{"disabled": true})
	doAs(t, ts, token, "DELETE", "/api/v1/users/"+itoa(userID(t, ts, "amy")), nil)
	if n, err := s.CloseRevokedVideo(ctx); err != nil || n != 2 {
		t.Errorf("closed %d (%v), want 2", n, err)
	}
	if got := fake.kicks(); len(got) != 4 {
		t.Errorf("kicked %v, want the disabled and the removed user's streams too", got)
	}
}

// The change itself closes the video, without waiting for the next
// sweep.
func TestRevokingAccessClosesVideoAtOnce(t *testing.T) {
	s, ts, fake, open := videoServer(t)
	fake.kick = make(chan string, 4)
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": "guard", "password": "viewer password 1", "role": "viewer"})
	guard := loginAs(t, ts, "guard", "viewer password 1")
	open(guard, "00000000-0000-0000-0000-0000000000g1", "webrtcsessions", "cam1_hi")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go s.RunVideoRevocation(ctx, time.Hour)
	time.Sleep(50 * time.Millisecond) // the first sweep finds nothing to do

	doAs(t, ts, token, "PATCH", "/api/v1/users/"+itoa(userID(t, ts, "guard")), map[string]any{"disabled": true})
	select {
	case k := <-fake.kick:
		if !strings.HasSuffix(k, "g1") {
			t.Errorf("kicked %s", k)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the open stream was not closed when the user was disabled")
	}
}
