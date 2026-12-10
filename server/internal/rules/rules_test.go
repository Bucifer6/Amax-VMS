package rules

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/events"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

type fakeStore struct {
	mu        sync.Mutex
	rules     []store.Rule
	cams      map[int64]store.Camera
	bookmarks []store.Bookmark
	mail      store.MailSettings
}

func (f *fakeStore) Rules(context.Context) ([]store.Rule, error) { return f.rules, nil }
func (f *fakeStore) Camera(_ context.Context, id int64) (store.Camera, error) {
	c, ok := f.cams[id]
	if !ok {
		return c, store.ErrNotFound
	}
	return c, nil
}
func (f *fakeStore) AddBookmark(_ context.Context, b *store.Bookmark) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	b.ID = int64(len(f.bookmarks) + 1)
	f.bookmarks = append(f.bookmarks, *b)
	return nil
}
func (f *fakeStore) Mail(context.Context) (store.MailSettings, error) { return f.mail, nil }

type fakePTZ struct {
	mu    sync.Mutex
	moves []string
}

func (p *fakePTZ) GotoPreset(_ context.Context, cam store.Camera, token string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.moves = append(p.moves, cam.Name+"→"+token)
	return nil
}

func (p *fakePTZ) Pulse(_ context.Context, cam store.Camera, token string, seconds int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.moves = append(p.moves, fmt.Sprintf("%s output %s %ds", cam.Name, token, seconds))
	return nil
}

func TestEngine(t *testing.T) {
	var calls []string
	var mu sync.Mutex
	siren := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls = append(calls, r.Method+" "+r.URL.Path)
		mu.Unlock()
		if r.URL.Path == "/broken" {
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer siren.Close()

	st := &fakeStore{
		cams: map[int64]store.Camera{
			1: {ID: 1, Name: "Car park", Group: "Site A"},
			2: {ID: 2, Name: "Gate PTZ", Group: "Site A"},
			3: {ID: 3, Name: "Yard", Group: "Site B"},
		},
		mail: store.MailSettings{Host: "smtp.example.com", Port: 587, Security: "starttls", From: "vms@example.com"},
		rules: []store.Rule{
			{ID: 1, Name: "Night person", Enabled: true, Cooldown: 60,
				When: store.RuleTrigger{Event: store.RuleAlarmStarts, Kinds: []string{"person"}, Groups: []string{"Site A"},
					Schedule: &store.RuleSchedule{From: "18:00", To: "06:00"}},
				Actions: []store.RuleAction{
					{Type: store.ActionPTZPreset, CameraID: 2, Preset: "gate"},
					{Type: store.ActionRelay, Relay: "siren", Seconds: 30},
					{Type: store.ActionBookmark},
					{Type: store.ActionEmail, To: []string{"guard@example.com"}},
					{Type: store.ActionHTTP, Method: "POST", URL: siren.URL + "/on"},
				}},
			{ID: 2, Name: "Off", Enabled: false,
				When:    store.RuleTrigger{Event: store.RuleCameraOffline},
				Actions: []store.RuleAction{{Type: store.ActionHTTP, Method: "GET", URL: siren.URL + "/off"}}},
			{ID: 3, Name: "Offline", Enabled: true,
				When:    store.RuleTrigger{Event: store.RuleCameraOffline, Cameras: []int64{3}},
				Actions: []store.RuleAction{{Type: store.ActionHTTP, Method: "GET", URL: siren.URL + "/broken"}}},
		},
	}
	var mails []string
	ptz := &fakePTZ{}
	bus := &events.Bus{}
	fired, stop := bus.Subscribe(16)
	defer stop()
	now := time.Date(2026, 12, 10, 22, 0, 0, 0, time.UTC)
	e := &Engine{
		Store: st, PTZ: ptz, Relays: ptz, Bus: bus, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Mail: func(_ context.Context, m store.MailSettings, to []string, subject, body string) error {
			mu.Lock()
			defer mu.Unlock()
			mails = append(mails, strings.Join(to, ",")+"|"+subject+"|"+body)
			return nil
		},
		Now: func() time.Time { return now }, Location: time.UTC,
	}
	ctx := context.Background()
	alarm := func(cam int64, kind string) events.Event {
		ev := events.New(store.RuleAlarmStarts, cam, map[string]any{"kind": kind})
		ev.At = now
		return ev
	}

	e.Handle(ctx, alarm(1, "person"))
	e.Handle(ctx, alarm(1, "person"))  // cooldown
	e.Handle(ctx, alarm(1, "vehicle")) // wrong kind
	e.Handle(ctx, alarm(3, "person"))  // wrong group
	e.Handle(ctx, events.New(store.RuleCameraOffline, 3, nil))
	e.Handle(ctx, events.New(store.RuleCameraOffline, 1, nil)) // rule 3 is for camera 3 only; rule 2 is off
	e.Wait()

	sort.Strings(ptz.moves)
	if strings.Join(ptz.moves, ",") != "Car park output siren 30s,Gate PTZ→gate" {
		t.Errorf("ptz = %v", ptz.moves)
	}
	if len(st.bookmarks) != 1 || st.bookmarks[0].Note != "Person on Car park" || st.bookmarks[0].By != "rule: Night person" || st.bookmarks[0].CameraID != 1 {
		t.Errorf("bookmarks = %+v", st.bookmarks)
	}
	if len(mails) != 1 || !strings.HasPrefix(mails[0], "guard@example.com|[Amax VMS] Person on Car park|Person on Car park at Thu 10 Dec 2026 22:00:00 UTC") {
		t.Errorf("mails = %q", mails)
	}
	if strings.Join(calls, ",") != "POST /on,GET /broken" && strings.Join(calls, ",") != "GET /broken,POST /on" {
		t.Errorf("calls = %v", calls)
	}

	results := map[string]string{}
	for len(results) < 2 {
		select {
		case ev := <-fired:
			if ev.Type == Fired {
				var errs []string
				for _, r := range ev.Data["results"].([]Result) {
					if !r.OK {
						errs = append(errs, r.Action+": "+r.Error)
					}
				}
				results[ev.Data["name"].(string)] = strings.Join(errs, ";")
			}
		case <-time.After(time.Second):
			t.Fatalf("fired events = %v", results)
		}
	}
	if results["Night person"] != "" || !strings.Contains(results["Offline"], "500") {
		t.Errorf("results = %v", results)
	}

	// Outside the schedule nothing happens.
	now = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	e.Handle(ctx, alarm(1, "person"))
	e.Wait()
	if len(ptz.moves) != 2 {
		t.Errorf("ran outside its hours: %v", ptz.moves)
	}
}

func TestMessage(t *testing.T) {
	m := string(Message("VMS <vms@example.com>", []string{"a@example.com", "b@example.com"}, "Person on Gate\r\nBcc: x@evil", "Line 1\n.dot\n", time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)))
	for _, want := range []string{
		"From: VMS <vms@example.com>\r\n",
		"To: a@example.com, b@example.com\r\n",
		"Subject: Person on Gate  Bcc: x@evil\r\n",
		"Content-Type: text/plain; charset=utf-8\r\n",
		"\r\n\r\nLine 1\r\n.dot\r\n",
	} {
		if !strings.Contains(m, want) {
			t.Errorf("message lacks %q:\n%s", want, m)
		}
	}
	if strings.Count(m, "Bcc:") != 1 || strings.Contains(m, "\r\nBcc:") {
		t.Error("header injection")
	}
}

// TestSMTP talks to a minimal SMTP server with no TLS, as used for a relay
// on a trusted network.
func TestSMTP(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	got := make(chan string, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		r := bufio.NewReader(c)
		say := func(s string) { fmt.Fprintf(c, "%s\r\n", s) }
		say("220 test")
		var log []string
		inData := false
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\r\n")
			if inData {
				if line == "." {
					inData = false
					say("250 queued")
					continue
				}
				log = append(log, "| "+line)
				continue
			}
			log = append(log, line)
			switch cmd := strings.ToUpper(strings.Fields(line + " x")[0]); cmd {
			case "EHLO", "HELO":
				say("250 test")
			case "DATA":
				inData = true
				say("354 go")
			case "QUIT":
				say("221 bye")
				got <- strings.Join(log, "\n")
				return
			default:
				say("250 ok")
			}
		}
	}()
	port := ln.Addr().(*net.TCPAddr).Port
	m := store.MailSettings{Host: "127.0.0.1", Port: port, Security: "none", From: "VMS <vms@example.com>"}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := SMTP(ctx, m, []string{"guard@example.com"}, "Test", "Hello\n.hidden\n"); err != nil {
		t.Fatal(err)
	}
	log := <-got
	for _, want := range []string{"MAIL FROM:<vms@example.com>", "RCPT TO:<guard@example.com>", "| Subject: Test", "| Hello", "| ..hidden"} {
		if !strings.Contains(log, want) {
			t.Errorf("missing %q in:\n%s", want, log)
		}
	}
	// STARTTLS is required when asked for.
	m.Security = "starttls"
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		r := bufio.NewReader(c)
		fmt.Fprint(c, "220 test\r\n")
		r.ReadString('\n')
		fmt.Fprint(c, "250 test\r\n")
		r.ReadString('\n')
	}()
	if err := SMTP(ctx, m, []string{"guard@example.com"}, "Test", "x"); err == nil || !strings.Contains(err.Error(), "STARTTLS") {
		t.Errorf("no STARTTLS: %v", err)
	}
}
