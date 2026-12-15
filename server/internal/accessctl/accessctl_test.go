package accessctl

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// fake2N is a 2N device's HTTP API with Digest sign-in.
type fake2N struct {
	mu       sync.Mutex
	events   [][]map[string]any // batches handed out by successive pulls
	ctrl     []string
	filter   string
	include  string
	unsubbed bool
}

func (f *fake2N) handler(t *testing.T) http.Handler {
	md := func(s string) string { h := md5.Sum([]byte(s)); return hex.EncodeToString(h[:]) }
	const realm, nonce = "HTTP API", "abc123"
	ok := func(w http.ResponseWriter, result any) {
		json.NewEncoder(w).Encode(map[string]any{"success": true, "result": result})
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if !strings.HasPrefix(auth, "Digest ") {
			w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Digest realm="%s", qop="auth", nonce="%s", algorithm=MD5`, realm, nonce))
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		p := map[string]string{}
		for _, part := range splitParams(auth[len("Digest "):]) {
			k, v, _ := strings.Cut(part, "=")
			p[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"`)
		}
		want := md(md("api:"+realm+":secret") + ":" + nonce + ":" + p["nc"] + ":" + p["cnonce"] + ":auth:" + md(r.Method+":"+p["uri"]))
		if p["username"] != "api" || p["response"] != want || p["uri"] != r.URL.RequestURI() {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		switch r.URL.Path {
		case "/api/system/info":
			ok(w, map[string]any{"variant": "2N IP Verso", "deviceName": "Front gate", "swVersion": "2.50.0.76.2"})
		case "/api/switch/caps":
			ok(w, map[string]any{"switches": []map[string]any{{"switch": 1, "enabled": true}, {"switch": 2, "enabled": false}, {"switch": 3, "enabled": true}}})
		case "/api/switch/ctrl":
			if r.URL.Query().Get("switch") == "9" {
				json.NewEncoder(w).Encode(map[string]any{"success": false, "error": map[string]any{"code": 12, "description": "invalid parameter value", "param": "switch"}})
				return
			}
			f.ctrl = append(f.ctrl, r.URL.Query().Get("switch")+":"+r.URL.Query().Get("action"))
			ok(w, nil)
		case "/api/log/caps":
			ok(w, map[string]any{"events": []string{"CardEntered", "CodeEntered", "UserAuthenticated", "UserRejected", "DoorStateChanged", "KeyPressed"}})
		case "/api/log/subscribe":
			f.filter = r.URL.Query().Get("filter")
			f.include = r.URL.Query().Get("include")
			ok(w, map[string]any{"id": 2121013117})
		case "/api/log/pull":
			if r.URL.Query().Get("id") != "2121013117" {
				json.NewEncoder(w).Encode(map[string]any{"success": false, "error": map[string]any{"code": 12, "description": "invalid parameter value"}})
				return
			}
			var batch []map[string]any
			if len(f.events) > 0 {
				batch, f.events = f.events[0], f.events[1:]
			}
			ok(w, map[string]any{"events": batch})
		case "/api/log/unsubscribe":
			f.unsubbed = true
			ok(w, nil)
		default:
			http.NotFound(w, r)
		}
	})
}

func TestTwoN(t *testing.T) {
	f := &fake2N{events: [][]map[string]any{
		{
			{"id": 1, "utcTime": 1700000000, "event": "CardEntered", "params": map[string]any{"session": 4, "valid": true, "uid": "1234ABCD"}},
			{"id": 2, "utcTime": 1700000001, "event": "UserAuthenticated", "params": map[string]any{"session": 4, "name": "Alice Smith", "uuid": "AA-1"}},
		},
		{
			{"id": 3, "utcTime": 1700000010, "event": "CodeEntered", "params": map[string]any{"session": 5, "valid": false, "code": "9999"}},
			{"id": 4, "utcTime": 1700000020, "event": "DoorStateChanged", "params": map[string]any{"state": "opened"}},
			{"id": 5, "utcTime": 1700000030, "event": "DoorStateChanged", "params": map[string]any{"state": "closed"}},
			{"id": 6, "utcTime": 1700000040, "event": "UserRejected", "params": map[string]any{"name": "Bob"}},
		},
	}}
	srv := httptest.NewTLSServer(f.handler(t))
	defer srv.Close()
	c, pin, err := New(store.AccessSystem{Kind: store.Access2N, Name: "Front gate", Address: srv.URL, Username: "api", Password: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	info, err := c.Info(ctx)
	if err != nil || info != "2N IP Verso, Front gate, firmware 2.50.0.76.2" {
		t.Fatalf("info %q %v", info, err)
	}
	if pin.Seen() == "" {
		t.Error("no certificate seen")
	}
	doors, err := c.Doors(ctx)
	if err != nil || len(doors) != 2 || doors[0].ExternalID != "switch1" || doors[1].Name != "Front gate switch 3" || !doors[0].Controlled {
		t.Fatalf("doors %+v %v", doors, err)
	}
	if err := c.Open(ctx, "switch3"); err != nil {
		t.Fatal(err)
	}
	if err := c.Open(ctx, "switch9"); err == nil || !strings.Contains(err.Error(), "invalid parameter") {
		t.Errorf("bad switch: %v", err)
	}
	var got []Event
	evCtx, stop := context.WithCancel(ctx)
	done := make(chan error)
	go func() {
		done <- c.Events(evCtx, time.Time{}, func(e Event) {
			got = append(got, e)
			if len(got) == 5 {
				stop()
			}
		})
	}()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.filter != "CardEntered,CodeEntered,UserAuthenticated,UserRejected,DoorStateChanged" {
		t.Errorf("filter %q: only events the device lists", f.filter)
	}
	if !f.unsubbed {
		t.Error("did not unsubscribe")
	}
	if strings.Join(f.ctrl, ",") != "3:trigger" {
		t.Errorf("ctrl %v", f.ctrl)
	}
	want := []Event{
		{Door: "switch1", Kind: store.DoorGranted, Person: "Alice Smith", Credential: "card", At: time.Unix(1700000001, 0).UTC()},
		{Door: "switch1", Kind: store.DoorDenied, Credential: "unknown PIN code", At: time.Unix(1700000010, 0).UTC()},
		{Door: "switch1", Kind: store.DoorOpened, At: time.Unix(1700000020, 0).UTC()},
		{Door: "switch1", Kind: store.DoorClosed, At: time.Unix(1700000030, 0).UTC()},
		{Door: "switch1", Kind: store.DoorDenied, Person: "Bob", At: time.Unix(1700000040, 0).UTC()},
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("events\n got %+v\nwant %+v", got, want)
	}
	for _, e := range got {
		if strings.Contains(e.Credential, "9999") || strings.Contains(e.Credential, "1234") {
			t.Errorf("event keeps a code or card number: %+v", e)
		}
	}
}

func TestTwoNWrongPassword(t *testing.T) {
	srv := httptest.NewTLSServer((&fake2N{}).handler(t))
	defer srv.Close()
	c, _, _ := New(store.AccessSystem{Kind: store.Access2N, Address: srv.URL, Username: "api", Password: "nope"})
	if _, err := c.Info(context.Background()); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Errorf("wrong password: %v", err)
	}
}

func TestCertificatePin(t *testing.T) {
	srv := httptest.NewTLSServer((&fake2N{}).handler(t))
	defer srv.Close()
	c, _, _ := New(store.AccessSystem{Kind: store.Access2N, Address: srv.URL, Username: "api", Password: "secret", Fingerprint: strings.Repeat("ab", 32)})
	if _, err := c.Info(context.Background()); err != ErrCertificateChanged {
		t.Errorf("pinned other certificate: %v", err)
	}
}

func TestNet2(t *testing.T) {
	var mu sync.Mutex
	var opened []string
	var tokens int
	start := time.Now()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Path == "/api/v1/authorization/tokens" {
			r.ParseForm()
			if r.Form.Get("client_id") != "cid" || r.Form.Get("password") != "pw" || r.Form.Get("grant_type") != "password" {
				w.WriteHeader(http.StatusBadRequest)
				json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
				return
			}
			tokens++
			json.NewEncoder(w).Encode(map[string]any{"access_token": "tok", "expires_in": 1800})
			return
		}
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/v1/doors":
			json.NewEncoder(w).Encode([]map[string]any{{"id": 6612345, "name": "Front Door"}, {"id": 7012345, "name": "Store room"}})
		case "/api/v1/commands/door/open":
			var b map[string]int64
			json.NewDecoder(r.Body).Decode(&b)
			opened = append(opened, fmt.Sprint(b["DoorId"]))
		case "/api/v1/events":
			from, _ := time.Parse(time.RFC3339, r.URL.Query().Get("startDate"))
			to, _ := time.Parse(time.RFC3339, r.URL.Query().Get("endDate"))
			if from.Before(start.Add(-2*time.Minute)) || to.Before(start) {
				t.Errorf("window %s", r.URL.RawQuery)
			}
			local := func(d time.Duration) string { return start.Add(d).Local().Format("2006-01-02T15:04:05") }
			list := []map[string]any{
				{"id": 1, "eventTime": local(-50 * time.Second), "eventType": 20, "deviceName": "Front Door", "firstName": "Old", "surname": "Event"},
			}
			if time.Since(start) > 2*time.Second {
				list = append(list,
					map[string]any{"id": 2, "eventTime": local(time.Second), "eventType": 20, "eventDescription": "Access permitted - token only", "deviceName": "Front Door", "firstName": "John", "surname": "Doe"},
					map[string]any{"id": 3, "eventTime": local(2 * time.Second), "eventType": 23, "eventDescription": "Access denied - unknown token", "deviceName": "store room"},
					map[string]any{"id": 4, "eventTime": local(2 * time.Second), "eventType": 93, "doorId": 7012345},
					map[string]any{"id": 5, "eventTime": local(2 * time.Second), "eventType": 1, "deviceName": "Front Door"},
				)
			}
			json.NewEncoder(w).Encode(list)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	if _, _, err := mustNew(t, store.AccessSystem{Kind: store.AccessNet2, Address: srv.URL, Username: "op", Password: "bad", ClientID: "cid"}).Info(context.Background()); err == nil {
		t.Error("bad password signed in")
	}
	c := mustNew(t, store.AccessSystem{Kind: store.AccessNet2, Address: srv.URL, Username: "op", Password: "pw", ClientID: "cid"})
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	info, _, err := c.Info(ctx)
	if err != nil || info != "Paxton Net2, 2 doors" {
		t.Fatalf("info %q %v", info, err)
	}
	doors, _ := c.c.Doors(ctx)
	if len(doors) != 2 || doors[0].ExternalID != "6612345" || doors[0].Name != "Front Door" {
		t.Fatalf("doors %+v", doors)
	}
	if err := c.c.Open(ctx, "6612345"); err != nil {
		t.Fatal(err)
	}
	var got []Event
	evCtx, stop := context.WithCancel(ctx)
	go func() { <-time.After(12 * time.Second); stop() }()
	c.c.Events(evCtx, time.Time{}, func(e Event) {
		got = append(got, e)
		if len(got) == 3 {
			stop()
		}
	})
	mu.Lock()
	defer mu.Unlock()
	if fmt.Sprint(opened) != "[6612345]" {
		t.Errorf("opened %v", opened)
	}
	if tokens != 1 {
		t.Errorf("signed in %d times, want once", tokens)
	}
	if len(got) != 3 || got[0].Kind != store.DoorGranted || got[0].Person != "John Doe" || got[0].Door != "6612345" ||
		got[1].Kind != store.DoorDenied || got[1].Door != "7012345" || got[2].Kind != store.DoorHeld || got[2].Door != "7012345" {
		t.Errorf("events %+v", got)
	}
}

// TestTwoNCatchUp checks that after an outage the server asks the 2N for
// the events still in its log, and reports only those it has not got.
func TestTwoNCatchUp(t *testing.T) {
	now := time.Now().Unix()
	f := &fake2N{events: [][]map[string]any{{
		{"id": 1, "utcTime": now - 20, "event": "UserRejected", "params": map[string]any{"name": "Old"}},
		{"id": 2, "utcTime": now - 10, "event": "UserRejected", "params": map[string]any{"name": "Recorded"}},
		{"id": 3, "utcTime": now - 5, "event": "UserRejected", "params": map[string]any{"name": "Missed"}},
	}}}
	srv := httptest.NewTLSServer(f.handler(t))
	defer srv.Close()
	c, _, err := New(store.AccessSystem{Kind: store.Access2N, Name: "Gate", Address: srv.URL, Username: "api", Password: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var got []Event
	c.Events(ctx, time.Unix(now-10, 0), func(e Event) {
		got = append(got, e)
		cancel()
	})
	if len(got) != 1 || got[0].Person != "Missed" {
		t.Errorf("events %+v", got)
	}
	include := func() string {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.include
	}
	if inc := include(); !strings.HasPrefix(inc, "-") {
		t.Errorf("include %q, want the last 10 seconds or so", inc)
	} else if n, _ := strconv.Atoi(inc[1:]); n < 10 || n > 15 {
		t.Errorf("include %q, want the last 10 seconds or so", inc)
	}
	// With nothing recorded yet, only new events are asked for.
	ctx, cancel = context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	c.Events(ctx, time.Time{}, func(Event) {})
	if inc := include(); inc != "" {
		t.Errorf("include %q with nothing to catch up on", inc)
	}
}

// A last event recorded while the device's clock was a day ahead, before
// it was put right, must not hold back the events that happen now.
func TestTwoNCursorAhead(t *testing.T) {
	now := time.Now().Unix()
	f := &fake2N{events: [][]map[string]any{{
		{"id": 1, "utcTime": now, "event": "UserRejected", "params": map[string]any{"name": "Live"}},
	}}}
	srv := httptest.NewTLSServer(f.handler(t))
	defer srv.Close()
	c, _, err := New(store.AccessSystem{Kind: store.Access2N, Name: "Gate", Address: srv.URL, Username: "api", Password: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var got []Event
	c.Events(ctx, time.Unix(now+86400, 0), func(e Event) {
		got = append(got, e)
		cancel()
	})
	if len(got) != 1 || got[0].Person != "Live" {
		t.Errorf("events %+v, want the live one", got)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.include != "" {
		t.Errorf("include %q, want no catch-up from a time ahead", f.include)
	}
}

// Past events the log hands over are left out up to the last one the
// server has; the live ones after are all reported, even when the
// device's clock is behind the time the catch-up started from.
func TestTwoNCatchUpEnds(t *testing.T) {
	now := time.Now().Unix()
	f := &fake2N{events: [][]map[string]any{
		{{"id": 1, "utcTime": now - 10, "event": "UserRejected", "params": map[string]any{"name": "Recorded"}}},
		{},
		{{"id": 2, "utcTime": now - 30, "event": "UserRejected", "params": map[string]any{"name": "Live"}}},
	}}
	srv := httptest.NewTLSServer(f.handler(t))
	defer srv.Close()
	c, _, err := New(store.AccessSystem{Kind: store.Access2N, Name: "Gate", Address: srv.URL, Username: "api", Password: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var got []Event
	c.Events(ctx, time.Unix(now-10, 0), func(e Event) {
		got = append(got, e)
		cancel()
	})
	if len(got) != 1 || got[0].Person != "Live" {
		t.Errorf("events %+v, want the live one", got)
	}
}

func TestCatchUpFrom(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		since, want time.Time
		catchUp     bool
	}{
		{time.Time{}, time.Time{}, false},
		{now.Add(-time.Minute), now.Add(-time.Minute), true},
		{now.Add(-3 * time.Hour), now.Add(-MaxCatchUp), true},
		{now.Add(24 * time.Hour), time.Time{}, false},
	} {
		if from, ok := catchUpFrom(c.since, now); !from.Equal(c.want) || ok != c.catchUp {
			t.Errorf("catchUpFrom(%v) = %v, %v; want %v, %v", c.since, from, ok, c.want, c.catchUp)
		}
	}
}

// fakeNet2 is a Net2 Local API that lists its events as Net2 does: those
// between startDate and endDate, oldest first, at most pageSize of them.
type fakeNet2 struct {
	mu     sync.Mutex
	events []map[string]any
	times  []time.Time
	starts []time.Time
}

func (f *fakeNet2) add(id int, at time.Time, typ int, door int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, map[string]any{"id": id, "eventTime": at.Local().Format("2006-01-02T15:04:05"), "eventType": typ, "doorId": door})
	f.times = append(f.times, at.Truncate(time.Second))
}

func (f *fakeNet2) handler(t *testing.T) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch r.URL.Path {
		case "/api/v1/authorization/tokens":
			json.NewEncoder(w).Encode(map[string]any{"access_token": "tok", "expires_in": 1800})
		case "/api/v1/doors":
			json.NewEncoder(w).Encode([]map[string]any{{"id": 1, "name": "Front Door"}, {"id": 2, "name": "Store room"}})
		case "/api/v1/events":
			q := r.URL.Query()
			from, err1 := time.Parse(time.RFC3339, q.Get("startDate"))
			to, err2 := time.Parse(time.RFC3339, q.Get("endDate"))
			size, err3 := strconv.Atoi(q.Get("pageSize"))
			if err1 != nil || err2 != nil || err3 != nil {
				t.Errorf("events query %s", r.URL.RawQuery)
			}
			f.starts = append(f.starts, from)
			list := []map[string]any{}
			for i, e := range f.events {
				if !f.times[i].Before(from) && !f.times[i].After(to) && len(list) < size {
					list = append(list, e)
				}
			}
			json.NewEncoder(w).Encode(list)
		default:
			http.NotFound(w, r)
		}
	})
}

// TestNet2IdlePolls checks that polling a quiet Net2 never reports an old
// event as new, and that the window it asks for never moves back.
func TestNet2IdlePolls(t *testing.T) {
	f := &fakeNet2{}
	now := time.Now()
	f.add(1, now.Add(-3*time.Minute), 93, 2)  // held, before the connection
	f.add(2, now.Add(-50*time.Second), 20, 1) // granted, before the connection
	srv := httptest.NewTLSServer(f.handler(t))
	defer srv.Close()
	c := mustNew(t, store.AccessSystem{Kind: store.AccessNet2, Address: srv.URL, Username: "op", Password: "pw", ClientID: "cid"})
	c.c.(*net2).every = 10 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var mu sync.Mutex
	var got []Event
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.c.Events(ctx, time.Time{}, func(e Event) {
			mu.Lock()
			got = append(got, e)
			mu.Unlock()
		})
	}()
	polls := func() int {
		f.mu.Lock()
		defer f.mu.Unlock()
		return len(f.starts)
	}
	for polls() < 30 {
		time.Sleep(5 * time.Millisecond)
	}
	f.add(3, time.Now(), 93, 1) // held, new
	for n := polls(); polls() < n+30; {
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 1 || got[0].Door != "1" || got[0].Kind != store.DoorHeld {
		t.Errorf("events %+v, want only the new one", got)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := 1; i < len(f.starts); i++ {
		if f.starts[i].Before(f.starts[i-1]) {
			t.Fatalf("poll %d asked from %s, before %s", i, f.starts[i], f.starts[i-1])
		}
	}
	if first := f.starts[0]; first.Before(now.Add(-2 * time.Minute)) {
		t.Errorf("first poll asked from %s", first)
	}
}

// TestNet2CatchUp checks that after an outage the server reports what it
// missed, every page of it, and nothing it already had.
func TestNet2CatchUp(t *testing.T) {
	f := &fakeNet2{}
	now := time.Now().Truncate(time.Second)
	recorded := now.Add(-20 * time.Minute)
	f.add(1, now.Add(-2*time.Hour), 93, 1) // too old to report
	f.add(2, recorded, 93, 1)              // the last event recorded
	for i := range 700 {                   // missed: more than a page
		f.add(10+i, recorded.Add(time.Duration(i+1)*time.Second), 20, 2)
	}
	srv := httptest.NewTLSServer(f.handler(t))
	defer srv.Close()
	c := mustNew(t, store.AccessSystem{Kind: store.AccessNet2, Address: srv.URL, Username: "op", Password: "pw", ClientID: "cid"})
	c.c.(*net2).every = 10 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var got []Event
	c.c.Events(ctx, recorded, func(e Event) {
		got = append(got, e)
		if len(got) == 700 {
			time.AfterFunc(200*time.Millisecond, cancel)
		}
	})
	if len(got) != 700 {
		t.Fatalf("got %d events, want 700", len(got))
	}
	for i, e := range got {
		if e.Door != "2" || !e.At.Equal(recorded.Add(time.Duration(i+1)*time.Second)) {
			t.Fatalf("event %d %+v", i, e)
		}
	}
	// A server that was off for longer catches up on the last hour only.
	ctx, cancel = context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	got = nil
	c.c.Events(ctx, now.Add(-3*time.Hour), func(e Event) {
		got = append(got, e)
		if len(got) == 701 {
			time.AfterFunc(200*time.Millisecond, cancel)
		}
	})
	if len(got) != 701 || !got[0].At.Equal(recorded) {
		t.Errorf("got %d events from %v, want 701 from the last hour", len(got), got[0].At)
	}
}

type testConn struct {
	c Connector
}

func (t testConn) Info(ctx context.Context) (string, Connector, error) {
	s, err := t.c.Info(ctx)
	return s, t.c, err
}

func mustNew(t *testing.T, sys store.AccessSystem) testConn {
	c, _, err := New(sys)
	if err != nil {
		t.Fatal(err)
	}
	return testConn{c}
}

func TestACM(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		if !ok || u != "vms" || p != "pw" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path != "/doors.xml" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `<?xml version="1.0"?><doors><door><dn>cn=16,ou=doors,cn=1,ou=gateways,dc=plasec</dn><plasecName>Main entrance</plasecName></door><door><dn>cn=17,ou=doors,cn=1,ou=gateways,dc=plasec</dn><plasecName>Loading bay</plasecName></door></doors>`)
	}))
	defer srv.Close()
	c := mustNew(t, store.AccessSystem{Kind: store.AccessACM, Address: srv.URL, Username: "vms", Password: "pw"})
	info, _, err := c.Info(context.Background())
	if err != nil || !strings.HasPrefix(info, "Avigilon ACM, 2 doors") {
		t.Fatalf("info %q %v", info, err)
	}
	doors, err := c.c.Doors(context.Background())
	if err != nil || len(doors) != 2 || doors[1].Name != "Loading bay" || doors[0].Controlled || !strings.HasPrefix(doors[0].ExternalID, "cn=16,") {
		t.Fatalf("doors %+v %v", doors, err)
	}
	if err := c.c.Open(context.Background(), doors[0].ExternalID); err != ErrCannotOpen {
		t.Errorf("open: %v", err)
	}
	bad := mustNew(t, store.AccessSystem{Kind: store.AccessACM, Address: srv.URL, Username: "vms", Password: "x"})
	if _, _, err := bad.Info(context.Background()); err == nil {
		t.Error("wrong password worked")
	}
}
