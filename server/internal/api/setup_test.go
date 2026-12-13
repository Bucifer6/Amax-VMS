package api

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Bucifer6/amax-vms/server/internal/media"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

func newSetupServer(t *testing.T) (*Server, http.Handler) {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	s := &Server{Store: st, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), SetupCode: "ABCD-EFGH-JKMN",
		Volumes: func() []media.Volume {
			return []media.Volume{{Path: "/", System: true}, {Path: "/mnt/video", Folder: "/mnt/video/amaxvms-recordings"}}
		}}
	return s, s.Handler()
}

func setupCall(h http.Handler, method, from, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "/api/v1/setup", strings.NewReader(body))
	r.RemoteAddr = from
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestSetupFromThisComputer(t *testing.T) {
	s, h := newSetupServer(t)
	var chosen string
	restarted := make(chan bool, 1)
	done := false
	s.ChooseRecordings = func(dir string) error { chosen = dir; return nil }
	s.Restart = func() { restarted <- true }
	s.SetupDone = func() { done = true }

	w := setupCall(h, "GET", "127.0.0.1:5000", "")
	var info SetupInfo
	json.Unmarshal(w.Body.Bytes(), &info)
	if w.Code != 200 || !info.Needed || !info.ThisComputer || len(info.Volumes) != 2 {
		t.Fatalf("info %d %s", w.Code, w.Body)
	}
	if w := setupCall(h, "POST", "127.0.0.1:5000", `{"username":"john","password":"short"}`); w.Code != 400 {
		t.Errorf("weak password: %d", w.Code)
	}
	w = setupCall(h, "POST", "127.0.0.1:5000", `{"username":"john","password":"a-long-password","recordings":"/mnt/video/amaxvms-recordings"}`)
	if w.Code != 201 {
		t.Fatalf("setup %d %s", w.Code, w.Body)
	}
	var res struct {
		Token      string     `json:"token"`
		User       store.User `json:"user"`
		Restarting bool       `json:"restarting"`
	}
	json.Unmarshal(w.Body.Bytes(), &res)
	if res.Token == "" || res.User.Role != store.RoleAdmin || !res.Restarting || chosen != "/mnt/video/amaxvms-recordings" || !done {
		t.Fatalf("result %+v chosen %q done %v", res, chosen, done)
	}
	if !<-restarted {
		t.Fatal("no restart")
	}
	// The session works, and setup can't run again.
	r := httptest.NewRequest("GET", "/api/v1/me", nil)
	r.Header.Set("Authorization", "Bearer "+res.Token)
	rw := httptest.NewRecorder()
	h.ServeHTTP(rw, r)
	if rw.Code != 200 {
		t.Errorf("me: %d", rw.Code)
	}
	if w := setupCall(h, "POST", "127.0.0.1:5000", `{"username":"eve","password":"a-long-password"}`); w.Code != http.StatusConflict {
		t.Errorf("second setup: %d", w.Code)
	}
	w = setupCall(h, "GET", "192.168.1.50:5000", "")
	info = SetupInfo{}
	json.Unmarshal(w.Body.Bytes(), &info)
	if info.Needed || info.Volumes != nil || info.Host != "" {
		t.Errorf("after setup, info tells too much: %s", w.Body)
	}
}

func TestSetupFromAnotherComputerNeedsTheCode(t *testing.T) {
	s, h := newSetupServer(t)
	s.ChooseRecordings = func(string) error { return errors.New("not here") }
	from := "192.168.1.50:5000"
	if w := setupCall(h, "POST", from, `{"username":"eve","password":"a-long-password"}`); w.Code != 403 || !strings.Contains(w.Body.String(), "code_needed") {
		t.Fatalf("no code: %d %s", w.Code, w.Body)
	}
	if w := setupCall(h, "POST", from, `{"username":"eve","password":"a-long-password","code":"WRONG-CODE"}`); w.Code != 403 {
		t.Fatalf("wrong code: %d", w.Code)
	}
	// A folder that can't be used stops setup before any account is made.
	if w := setupCall(h, "POST", from, `{"username":"amy","password":"a-long-password","code":"abcd efgh jkmn","recordings":"/nope"}`); w.Code != 400 {
		t.Fatalf("bad folder: %d %s", w.Code, w.Body)
	}
	// Typed without dashes and in small letters is fine.
	if w := setupCall(h, "POST", from, `{"username":"amy","password":"a-long-password","code":"abcd efgh jkmn"}`); w.Code != 201 {
		t.Fatalf("right code: %d %s", w.Code, w.Body)
	}
}

func TestSetupCodeGuessingIsLimited(t *testing.T) {
	_, h := newSetupServer(t)
	from := "192.168.1.60:5000"
	for i := 0; i < 5; i++ {
		setupCall(h, "POST", from, `{"username":"eve","password":"a-long-password","code":"AAAA-AAAA-AAAA"}`)
	}
	if w := setupCall(h, "POST", from, `{"username":"eve","password":"a-long-password","code":"ABCD-EFGH-JKMN"}`); w.Code != http.StatusTooManyRequests {
		t.Fatalf("after 5 wrong codes: %d", w.Code)
	}
}

func TestSetupWithoutCodeOnlyFromThisComputer(t *testing.T) {
	s, h := newSetupServer(t)
	s.SetupCode = ""
	if w := setupCall(h, "POST", "192.168.1.50:5000", `{"username":"eve","password":"a-long-password","code":""}`); w.Code != 403 {
		t.Fatalf("empty code accepted: %d", w.Code)
	}
}

func TestScanRange(t *testing.T) {
	ts := newTestServer()
	defer ts.Close()
	req, _ := http.NewRequest("POST", ts.URL+"/api/v1/cameras/scan", strings.NewReader(`{"range":"10.0.0.0/16"}`))
	req.Header.Set("Authorization", "Bearer secret-token-secret-token-secret-token")
	res, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 400 {
		t.Fatalf("too big a range: %d", res.StatusCode)
	}
}

// A reverse proxy on the server computer makes every request come from
// a loopback address. Requests it passes on say so in a forwarding
// header, and must still need the setup code.
func TestSetupThroughALocalProxyNeedsTheCode(t *testing.T) {
	_, h := newSetupServer(t)
	for _, header := range []string{"Forwarded", "X-Forwarded-For", "X-Real-IP", "Via"} {
		t.Run(header, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/api/v1/setup", nil)
			r.RemoteAddr = "127.0.0.1:5000"
			r.Header.Set(header, "203.0.113.9")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			var info SetupInfo
			json.Unmarshal(w.Body.Bytes(), &info)
			if info.ThisComputer {
				t.Errorf("a proxied request counts as this computer: %s", w.Body)
			}
			r = httptest.NewRequest("POST", "/api/v1/setup", strings.NewReader(`{"username":"eve","password":"a-long-password"}`))
			r.RemoteAddr = "127.0.0.1:5000"
			r.Header.Set(header, "203.0.113.9")
			w = httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "code_needed") {
				t.Errorf("a proxied setup without the code: %d %s", w.Code, w.Body)
			}
		})
	}
}

// A setup refused for its username must change nothing, not even the
// recordings folder: before, the folder was saved first, so the next
// start recorded there although setup never finished.
func TestRefusedSetupKeepsTheRecordingsFolder(t *testing.T) {
	s, h := newSetupServer(t)
	chosen := ""
	s.ChooseRecordings = func(dir string) error { chosen = dir; return nil }
	for _, body := range []string{
		`{"username":"john smith","password":"a-long-password","recordings":"/mnt/video/amaxvms-recordings"}`,
		`{"username":"john","password":"short","recordings":"/mnt/video/amaxvms-recordings"}`,
	} {
		if w := setupCall(h, "POST", "127.0.0.1:5000", body); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s, want 400", body, w.Code, w.Body)
		}
	}
	if chosen != "" {
		t.Errorf("a refused setup saved the recordings folder %q", chosen)
	}
}
