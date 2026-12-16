package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/events"
)

// signIn signs in as user with the app's client header (empty: none)
// and a computer name, and returns the token.
func signIn(t *testing.T, ts *httptest.Server, user, pass, client, device string) string {
	t.Helper()
	b, _ := json.Marshal(map[string]string{"username": user, "password": pass, "device": device})
	req, _ := http.NewRequest("POST", ts.URL+"/api/v1/auth/login", bytes.NewReader(b))
	if client != "" {
		req.Header.Set(ClientHeader, client)
	}
	res, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("login %s: %d %s", user, res.StatusCode, body)
	}
	var out struct{ Token string }
	json.Unmarshal(body, &out)
	return out.Token
}

type sessionRow struct {
	ID          string
	UserID      int64  `json:"user_id"`
	Username    string `json:"username"`
	Role        string
	Client      string
	Device      string
	IP          string
	SignedInAt  time.Time `json:"signed_in_at"`
	LastUsedAt  time.Time `json:"last_used_at"`
	LiveStreams int       `json:"live_streams"`
	Cameras     []int64
	This        bool
	TokenHash   string `json:"token_hash"`
}

func listSignedIn(t *testing.T, ts *httptest.Server, tok string) []sessionRow {
	t.Helper()
	res, body := doAs(t, ts, tok, "GET", "/api/v1/sessions", nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET /sessions: %d %s", res.StatusCode, body)
	}
	if strings.Contains(string(body), "token_hash") {
		t.Fatalf("the list gives the token hash away: %s", body)
	}
	var out struct{ Sessions []sessionRow }
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	return out.Sessions
}

func rowFor(rows []sessionRow, user string) []sessionRow {
	var out []sessionRow
	for _, r := range rows {
		if r.Username == user {
			out = append(out, r)
		}
	}
	return out
}

// GET /api/v1/sessions lists everyone signed in now: what signed in
// (the app's X-Amax-Client, or "API" without it), the computer's name,
// the address, when, the live video each has open, and which one is the
// caller's own. Only admins may see it.
func TestSignedInNowListsSessions(t *testing.T) {
	s, ts, _, open := videoServer(t)
	s.Bus = &events.Bus{}
	sub, unsub := s.Bus.Subscribe(16)
	defer unsub()
	for _, u := range [][2]string{{"john", "admin"}, {"amy", "viewer"}, {"op", "operator"}} {
		doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": u[0], "password": u[0] + " password 1", "role": u[1]})
	}
	john := signIn(t, ts, "john", "john password 1", "Amax app 0.22; Windows", "FRONT-DESK")
	e := nextEvent(t, sub)
	if e.Type != SessionStarted || e.Data["user"] != "john" || e.Data["client"] != "Amax app 0.22; Windows" || e.Data["device"] != "FRONT-DESK" || e.Data["id"] == "" {
		t.Errorf("sign-in event: %s %v", e.Type, e.Data)
	}
	amy := signIn(t, ts, "amy", "amy password 1", "Amax app 0.22; Android", "")
	nextEvent(t, sub)
	// A script with no client header, and a computer name with control
	// characters in it.
	op := signIn(t, ts, "op", "op password 1", "", "evil\x1b[2Jname\n")
	nextEvent(t, sub)
	open(amy, "00000000-0000-0000-0000-0000000000a1", "webrtcsessions", "cam1_hi")
	open(amy, "00000000-0000-0000-0000-0000000000a2", "webrtcsessions", "cam1_lo")
	open(amy, "00000000-0000-0000-0000-0000000000a3", "rtspssessions", "cam2_hi")

	rows := listSignedIn(t, ts, john)
	if len(rows) != 3 {
		t.Fatalf("rows: %+v", rows)
	}
	j, a, o := rowFor(rows, "john"), rowFor(rows, "amy"), rowFor(rows, "op")
	if len(j) != 1 || !j[0].This || j[0].Client != "Amax app 0.22; Windows" || j[0].Device != "FRONT-DESK" || j[0].IP != "127.0.0.1" || j[0].Role != "admin" || len(j[0].ID) != 24 {
		t.Errorf("john: %+v", j)
	}
	if len(a) != 1 || a[0].This || a[0].LiveStreams != 3 || len(a[0].Cameras) != 2 || a[0].Cameras[0] != 1 || a[0].Cameras[1] != 2 {
		t.Errorf("amy watching: %+v", a)
	}
	if len(o) != 1 || o[0].Client != "API" || o[0].Device != "evil[2Jname" || o[0].LiveStreams != 0 || o[0].Cameras == nil {
		t.Errorf("op: %+v", o)
	}
	if j[0].SignedInAt.IsZero() || j[0].LastUsedAt.Before(j[0].SignedInAt) {
		t.Errorf("times: %+v", j[0])
	}
	// A stream that closed no longer counts.
	fakeClose(t, s, "00000000-0000-0000-0000-0000000000a3")
	if a := rowFor(listSignedIn(t, ts, john), "amy"); a[0].LiveStreams != 2 || len(a[0].Cameras) != 1 {
		t.Errorf("after one closed: %+v", a)
	}
	// Not for operators or viewers.
	for _, tok := range []string{op, amy} {
		if res, _ := doAs(t, ts, tok, "GET", "/api/v1/sessions", nil); res.StatusCode != http.StatusForbidden {
			t.Errorf("non-admin listed sessions: %d", res.StatusCode)
		}
		if res, _ := doAs(t, ts, tok, "POST", "/api/v1/sessions/end", map[string]any{"all_but_me": true}); res.StatusCode != http.StatusForbidden {
			t.Errorf("non-admin ended sessions: %d", res.StatusCode)
		}
	}
	// The bootstrap token has no session of its own.
	for _, r := range listSignedIn(t, ts, token) {
		if r.This {
			t.Errorf("the bootstrap token owns %+v", r)
		}
	}
}

// fakeClose takes a stream off the fake media server's lists, as if
// the viewer closed it, and moves its note back so it is not new.
func fakeClose(t *testing.T, s *Server, id string) {
	t.Helper()
	s.video.mu.Lock()
	o := s.video.open[id]
	o.at = time.Now().Add(-time.Minute)
	s.video.open[id] = o
	s.video.mu.Unlock()
	req, _ := http.NewRequest("POST", s.Monitor.APIURL+"/v3/rtspssessions/kick/"+id, nil)
	req.SetBasicAuth("amaxvms-server", "api-secret")
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("close %s: %v", id, err)
	}
}

// Ending sessions from Signed in now asks for the password again,
// signs them out, is audited as sessions.end, is announced as
// session.ended, and closes their live video at once. An admin can't
// end their own session this way, and "everyone else" keeps it.
func TestEndingSessionsFromSignedInNow(t *testing.T) {
	s, ts, fake, open := videoServer(t)
	s.Bus = &events.Bus{}
	fake.kick = make(chan string, 8)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go s.RunVideoRevocation(ctx, time.Hour)
	for _, u := range [][2]string{{"john", "admin"}, {"amy", "viewer"}, {"bob", "viewer"}} {
		doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": u[0], "password": u[0] + " password 1", "role": u[1]})
	}
	john := signIn(t, ts, "john", "john password 1", "Amax app 0.22; Windows", "FRONT-DESK")
	amy := signIn(t, ts, "amy", "amy password 1", "Amax app 0.22; macOS", "AMY-MAC")
	amy2 := signIn(t, ts, "amy", "amy password 1", "", "")
	bob := signIn(t, ts, "bob", "bob password 1", "", "")
	open(amy, "00000000-0000-0000-0000-0000000000a1", "webrtcsessions", "cam1_hi")
	time.Sleep(50 * time.Millisecond) // the first sweep finds nothing to do
	rows := listSignedIn(t, ts, john)
	var amyID, johnID string
	for _, r := range rows {
		switch {
		case r.Username == "amy" && r.Client == "Amax app 0.22; macOS":
			amyID = r.ID
		case r.This:
			johnID = r.ID
		}
	}
	if amyID == "" || johnID == "" {
		t.Fatalf("rows: %+v", rows)
	}
	sub, unsub := s.Bus.Subscribe(16)
	defer unsub()

	defer func(d time.Duration) { stepUpWindow = d }(stepUpWindow)
	stepUpWindow = 0 // as if john signed in long ago
	// No password, or a wrong one: nothing ends.
	for _, pw := range []string{"", "guess"} {
		if res, body := confirmAs(t, ts, john, "DELETE", "/api/v1/sessions/"+amyID, nil, pw, ""); res.StatusCode != http.StatusForbidden || !strings.Contains(string(body), `"password_required":true`) {
			t.Errorf("end with password %q: %d %s", pw, res.StatusCode, body)
		}
		if res, body := confirmAs(t, ts, john, "POST", "/api/v1/sessions/end", map[string]any{"all_but_me": true}, pw, ""); res.StatusCode != http.StatusForbidden {
			t.Errorf("end all with password %q: %d %s", pw, res.StatusCode, body)
		}
	}
	if res, _ := doAs(t, ts, amy, "GET", "/api/v1/me", nil); res.StatusCode != http.StatusOK {
		t.Fatalf("amy was signed out without the password: %d", res.StatusCode)
	}
	// A wrong password is checked even just after signing in.
	stepUpWindow = time.Hour
	if res, body := confirmAs(t, ts, john, "DELETE", "/api/v1/sessions/"+amyID, nil, "guess", ""); res.StatusCode != http.StatusForbidden {
		t.Errorf("a wrong password passed inside the window: %d %s", res.StatusCode, body)
	}
	stepUpWindow = 0

	// With it, amy's app is signed out, the other session stays.
	res, body := confirmAs(t, ts, john, "DELETE", "/api/v1/sessions/"+amyID, nil, "john password 1", "")
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"ended":1`) {
		t.Fatalf("end one: %d %s", res.StatusCode, body)
	}
	if res, _ := doAs(t, ts, amy, "GET", "/api/v1/me", nil); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("amy's app still signed in: %d", res.StatusCode)
	}
	if res, _ := doAs(t, ts, amy2, "GET", "/api/v1/me", nil); res.StatusCode != http.StatusOK {
		t.Errorf("amy's other session ended too: %d", res.StatusCode)
	}
	select {
	case k := <-fake.kick:
		if !strings.HasSuffix(k, "a1") {
			t.Errorf("kicked %s", k)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("amy's live video was not closed")
	}
	e := nextEvent(t, sub)
	if e.Type != SessionEnded || e.Data["id"] != amyID || e.Data["user"] != "amy" || e.Data["by"] != "john" || e.Data["reason"] != "ended" || e.Data["device"] != "AMY-MAC" {
		t.Errorf("event: %s %v", e.Type, e.Data)
	}
	_, body = doAs(t, ts, token, "GET", "/api/v1/audit?action=sessions.end", nil)
	if !strings.Contains(string(body), `"actor":"john"`) || !strings.Contains(string(body), "1 session: amy on AMY-MAC (Amax app 0.22; macOS, 127.0.0.1)") {
		t.Errorf("audit: %s", body)
	}
	// Again: it has ended.
	if res, body := confirmAs(t, ts, john, "DELETE", "/api/v1/sessions/"+amyID, nil, "john password 1", ""); res.StatusCode != http.StatusNotFound {
		t.Errorf("end an ended session: %d %s", res.StatusCode, body)
	}
	// Not one's own session.
	if res, body := confirmAs(t, ts, john, "POST", "/api/v1/sessions/end", map[string]any{"ids": []string{johnID}}, "john password 1", ""); res.StatusCode != http.StatusBadRequest {
		t.Errorf("end own: %d %s", res.StatusCode, body)
	}
	// Bad requests.
	for _, b := range []any{
		map[string]any{},
		map[string]any{"ids": []string{"x"}},
		map[string]any{"ids": []string{johnID}, "all_but_me": true},
		"not an object",
	} {
		if res, body := confirmAs(t, ts, john, "POST", "/api/v1/sessions/end", b, "john password 1", ""); res.StatusCode != http.StatusBadRequest {
			t.Errorf("end %v: %d %s", b, res.StatusCode, body)
		}
	}
	if res, _ := confirmAs(t, ts, john, "DELETE", "/api/v1/sessions/nope", nil, "john password 1", ""); res.StatusCode != http.StatusNotFound {
		t.Errorf("end a bad id: %d", res.StatusCode)
	}

	// Everyone else: amy's other session and bob's end; john's stays.
	res, body = confirmAs(t, ts, john, "POST", "/api/v1/sessions/end", map[string]any{"all_but_me": true}, "john password 1", "")
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"ended":2`) {
		t.Fatalf("end all but me: %d %s", res.StatusCode, body)
	}
	for _, tok := range []string{amy2, bob} {
		if res, _ := doAs(t, ts, tok, "GET", "/api/v1/me", nil); res.StatusCode != http.StatusUnauthorized {
			t.Errorf("still signed in: %d", res.StatusCode)
		}
	}
	if rows := listSignedIn(t, ts, john); len(rows) != 1 || !rows[0].This {
		t.Errorf("left: %+v", rows)
	}
	_, body = doAs(t, ts, token, "GET", "/api/v1/audit?action=sessions.end", nil)
	if !strings.Contains(string(body), "everyone else: 2 sessions") {
		t.Errorf("audit: %s", body)
	}
	n := 0
	for len(sub) > 0 {
		if e := <-sub; e.Type == SessionEnded {
			n++
		}
	}
	if n != 2 {
		t.Errorf("%d session.ended events, want 2", n)
	}
}

// Signing out is announced too, and a new password keeps what signed in.
func TestSignOutAndNewPasswordKeepTheClient(t *testing.T) {
	s := newCameraAPI(t)
	s.Bus = &events.Bus{}
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": "amy", "password": "amy password 1", "role": "viewer"})
	amy := signIn(t, ts, "amy", "amy password 1", "Amax app 0.22; Linux", "DESK-7")
	b, _ := json.Marshal(map[string]string{"current": "amy password 1", "new": "amy password 2"})
	req, _ := http.NewRequest("POST", ts.URL+"/api/v1/me/password", bytes.NewReader(b))
	req.Header.Set("Authorization", "Bearer "+amy)
	res, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var out struct{ Token string }
	json.NewDecoder(res.Body).Decode(&out)
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("change password: %d", res.StatusCode)
	}
	rows := listSignedIn(t, ts, token)
	if len(rows) != 1 || rows[0].Client != "Amax app 0.22; Linux" || rows[0].Device != "DESK-7" {
		t.Errorf("after a new password: %+v", rows)
	}
	sub, unsub := s.Bus.Subscribe(4)
	defer unsub()
	doAs(t, ts, out.Token, "POST", "/api/v1/auth/logout", nil)
	e := nextEvent(t, sub)
	if e.Type != SessionEnded || e.Data["reason"] != "signed_out" || e.Data["id"] != rows[0].ID || e.Data["by"] != "amy" {
		t.Errorf("sign-out event: %s %v", e.Type, e.Data)
	}
	if rows := listSignedIn(t, ts, token); len(rows) != 0 {
		t.Errorf("still listed: %+v", rows)
	}
}

// The admin's "End sessions" on a user announces each session it ends.
func TestEndUserSessionsAnnouncesEach(t *testing.T) {
	s := newCameraAPI(t)
	s.Bus = &events.Bus{}
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": "amy", "password": "amy password 1", "role": "viewer"})
	signIn(t, ts, "amy", "amy password 1", "", "")
	signIn(t, ts, "amy", "amy password 1", "", "")
	sub, unsub := s.Bus.Subscribe(8)
	defer unsub()
	req, _ := http.NewRequest("DELETE", ts.URL+"/api/v1/users/"+itoa(userID(t, ts, "amy"))+"/sessions", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-Confirm-Password", base64.URLEncoding.EncodeToString([]byte("x")))
	res, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	n := 0
	for len(sub) > 0 || n < 2 {
		e := nextEvent(t, sub)
		if e.Type == SessionEnded && e.Data["user"] == "amy" && e.Data["client"] == "API" {
			n++
		}
		if n == 2 {
			break
		}
	}
}

// A sign-in without X-Amax-Client is an app from before v0.22 when it
// comes from Dart's HTTP client, and is listed as one, not as a script.
// Anything else without the header is "API".
func TestSignInWithoutClientHeader(t *testing.T) {
	_, ts, _, _ := videoServer(t)
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": "john", "password": "john password 1", "role": "admin"})
	login := func(agent string) {
		t.Helper()
		b, _ := json.Marshal(map[string]string{"username": "john", "password": "john password 1", "device": "OLD-" + agent[:4]})
		req, _ := http.NewRequest("POST", ts.URL+"/api/v1/auth/login", bytes.NewReader(b))
		req.Header.Set("User-Agent", agent)
		res, err := ts.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Fatalf("login as %s: %d", agent, res.StatusCode)
		}
	}
	login("Dart/3.5 (dart:io)")
	login("curl/8.5.0")
	john := signIn(t, ts, "john", "john password 1", "Amax app 0.22; Windows", "FRONT-DESK")
	got := map[string]string{}
	for _, r := range listSignedIn(t, ts, john) {
		got[r.Device] = r.Client
	}
	if got["OLD-Dart"] != OlderApp || got["OLD-curl"] != "API" || got["FRONT-DESK"] != "Amax app 0.22; Windows" {
		t.Errorf("clients: %v", got)
	}
}
