package api

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/websocket"

	"github.com/Bucifer6/amax-vms/server/internal/store"
	"github.com/Bucifer6/amax-vms/server/internal/talk"
)

type fakeSpeaker struct {
	mu      sync.Mutex
	got     []int16
	done    chan struct{}
	err     error
	release int
}

func (f *fakeSpeaker) Info() talk.Info { return talk.Info{Codec: "PCMA"} }
func (f *fakeSpeaker) Write(s []int16) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.got = append(f.got, s...)
	return nil
}
func (f *fakeSpeaker) Done() <-chan struct{} { return f.done }
func (f *fakeSpeaker) Err() error {
	select {
	case <-f.done:
		return f.err
	default:
		return nil
	}
}

type fakeTalker struct {
	mu      sync.Mutex
	speaker *fakeSpeaker
	busy    string
	noSpkr  bool
}

func (f *fakeTalker) Probe(context.Context, store.Camera) (talk.Info, error) {
	if f.noSpkr {
		return talk.Info{}, talk.ErrNoSpeaker
	}
	return talk.Info{Codec: "PCMA"}, nil
}

func (f *fakeTalker) Open(_ context.Context, _ store.Camera, who string) (TalkSession, func(), error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.busy != "" {
		return nil, nil, talk.ErrBusy{Who: f.busy}
	}
	f.busy = who
	f.speaker = &fakeSpeaker{done: make(chan struct{})}
	sp := f.speaker
	return sp, func() {
		f.mu.Lock()
		f.busy = ""
		sp.release++
		f.mu.Unlock()
	}, nil
}

func (f *fakeTalker) Talking(int64) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.busy
}

func dialTalk(t *testing.T, ts *httptest.Server, tok string, path string) (*websocket.Conn, error) {
	cfg, err := websocket.NewConfig(strings.Replace(ts.URL, "https://", "wss://", 1)+path, ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	cfg.TlsConfig = &tls.Config{InsecureSkipVerify: true}
	cfg.Header = http.Header{"Authorization": {"Bearer " + tok}}
	return websocket.DialConfig(cfg)
}

func TestTalk(t *testing.T) {
	s := newCameraAPI(t)
	ft := &fakeTalker{}
	s.Talk = ft
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	c := store.Camera{Name: "Yard", DeviceURL: "http://10.0.0.9/onvif/device_service"}
	if err := s.Store.AddCamera(context.Background(), &c); err != nil {
		t.Fatal(err)
	}
	info := fmt.Sprintf("/api/v1/cameras/%d/talk", c.ID)
	if res, body := doAs(t, ts, token, "GET", info, nil); res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"supported":true`) || !strings.Contains(string(body), `"codec":"PCMA"`) {
		t.Errorf("info: %d %s", res.StatusCode, body)
	}

	ws, err := dialTalk(t, ts, token, info+"/live?rate=16000")
	if err != nil {
		t.Fatal(err)
	}
	var msg map[string]string
	if err := websocket.JSON.Receive(ws, &msg); err != nil || msg["state"] != "open" || msg["codec"] != "PCMA" {
		t.Fatalf("open: %v %v", msg, err)
	}
	if res, body := doAs(t, ts, token, "GET", info, nil); !strings.Contains(string(body), `"talking":"`) {
		t.Errorf("info while talking: %d %s", res.StatusCode, body)
	}
	pcm := make([]byte, 8)
	for i, v := range []int16{100, 300, -200, -400} {
		binary.LittleEndian.PutUint16(pcm[2*i:], uint16(v))
	}
	if err := websocket.Message.Send(ws, pcm); err != nil {
		t.Fatal(err)
	}
	if err := websocket.Message.Send(ws, "stop"); err != nil {
		t.Fatal(err)
	}
	if err := websocket.JSON.Receive(ws, &msg); err != nil || msg["state"] != "ended" || msg["error"] != "" {
		t.Fatalf("ended: %v %v", msg, err)
	}
	ws.Close()
	waitFor(t, "speaker released", func() bool { return ft.Talking(0) == "" })
	ft.speaker.mu.Lock()
	if fmt.Sprint(ft.speaker.got) != "[200 -300]" {
		t.Errorf("camera got %v", ft.speaker.got)
	}
	ft.speaker.mu.Unlock()
	waitFor(t, "audit entry", func() bool {
		_, body := doAs(t, ts, token, "GET", "/api/v1/audit", nil)
		return strings.Contains(string(body), "camera.talk") && strings.Contains(string(body), "ended after")
	})

	// The camera ending the session ends the socket with its reason.
	ws, err = dialTalk(t, ts, token, info+"/live")
	if err != nil {
		t.Fatal(err)
	}
	websocket.JSON.Receive(ws, &msg)
	ft.mu.Lock()
	sp := ft.speaker
	ft.mu.Unlock()
	sp.err = errors.New("the camera closed the sound connection")
	close(sp.done)
	msg = nil
	if err := websocket.JSON.Receive(ws, &msg); err != nil || !strings.Contains(msg["error"], "camera closed") {
		t.Fatalf("camera ended: %v %v", msg, err)
	}
	ws.Close()
	waitFor(t, "speaker released", func() bool { return ft.Talking(0) == "" })

	// Someone else talking: the socket says who.
	ft.mu.Lock()
	ft.busy = "ann"
	ft.mu.Unlock()
	ws, err = dialTalk(t, ts, token, info+"/live")
	if err != nil {
		t.Fatal(err)
	}
	msg = nil
	if err := websocket.JSON.Receive(ws, &msg); err != nil || msg["state"] != "ended" || !strings.Contains(msg["error"], "ann is already talking") {
		t.Fatalf("busy: %v %v", msg, err)
	}
	ws.Close()
	ft.mu.Lock()
	ft.busy = ""
	ft.mu.Unlock()

	// A bad rate is refused before the upgrade.
	if res, _ := doAs(t, ts, token, "GET", info+"/live?rate=44100", nil); res.StatusCode != http.StatusBadRequest {
		t.Errorf("bad rate: %d", res.StatusCode)
	}

	// Viewers can't talk.
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]any{"username": "guard", "password": "viewer password 1", "role": "viewer"})
	guard := loginAs(t, ts, "guard", "viewer password 1")
	if res, _ := doAs(t, ts, guard, "GET", info, nil); res.StatusCode != http.StatusForbidden {
		t.Errorf("viewer info: %d", res.StatusCode)
	}
	if _, err := dialTalk(t, ts, guard, info+"/live"); err == nil {
		t.Error("viewer opened the speaker")
	}

	// A camera without a speaker.
	ft.noSpkr = true
	if _, body := doAs(t, ts, token, "GET", info, nil); !strings.Contains(string(body), `"supported":false`) {
		t.Errorf("no speaker: %s", body)
	}
}

func TestTalkIdle(t *testing.T) {
	old := talkIdle
	talkIdle = 200 * time.Millisecond
	defer func() { talkIdle = old }()
	s := newCameraAPI(t)
	ft := &fakeTalker{}
	s.Talk = ft
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	c := store.Camera{Name: "Yard", DeviceURL: "http://10.0.0.9/onvif/device_service"}
	if err := s.Store.AddCamera(context.Background(), &c); err != nil {
		t.Fatal(err)
	}
	ws, err := dialTalk(t, ts, token, fmt.Sprintf("/api/v1/cameras/%d/talk/live", c.ID))
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	var msg map[string]string
	websocket.JSON.Receive(ws, &msg)
	msg = nil
	if err := websocket.JSON.Receive(ws, &msg); err != nil || !strings.Contains(msg["error"], "no sound") {
		t.Fatalf("idle: %v %v", msg, err)
	}
}

// Signing out (or any change that takes the camera from the operator)
// ends talking, as it ends video, instead of letting it run on for up
// to talkMax.
func TestTalkEndsWhenAccessEnds(t *testing.T) {
	old := talkCheck
	talkCheck = 50 * time.Millisecond
	defer func() { talkCheck = old }()
	s := newCameraAPI(t)
	ft := &fakeTalker{}
	s.Talk = ft
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	c := store.Camera{Name: "Yard", DeviceURL: "http://10.0.0.9/onvif/device_service"}
	if err := s.Store.AddCamera(context.Background(), &c); err != nil {
		t.Fatal(err)
	}
	if res, body := doAs(t, ts, token, "POST", "/api/v1/users", map[string]any{"username": "ops", "password": "operator password 1", "role": "operator"}); res.StatusCode != http.StatusCreated {
		t.Fatalf("add operator: %d %s", res.StatusCode, body)
	}
	op := loginAs(t, ts, "ops", "operator password 1")
	ws, err := dialTalk(t, ts, op, fmt.Sprintf("/api/v1/cameras/%d/talk/live", c.ID))
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	var msg map[string]string
	if err := websocket.JSON.Receive(ws, &msg); err != nil || msg["state"] != "open" {
		t.Fatalf("open: %v %v", msg, err)
	}
	if res, body := doAs(t, ts, op, "POST", "/api/v1/auth/logout", nil); res.StatusCode >= 300 {
		t.Fatalf("logout: %d %s", res.StatusCode, body)
	}
	// The app goes on sending sound, as it would.
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(20 * time.Millisecond):
				if websocket.Message.Send(ws, make([]byte, 320)) != nil {
					return
				}
			}
		}
	}()
	_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	msg = nil
	if err := websocket.JSON.Receive(ws, &msg); err != nil || msg["state"] != "ended" || !strings.Contains(msg["error"], "sign-in has ended") {
		t.Fatalf("after sign-out: %v %v", msg, err)
	}
	waitFor(t, "speaker released", func() bool { return ft.Talking(0) == "" })
}
