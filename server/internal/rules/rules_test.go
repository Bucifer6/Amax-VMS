package rules

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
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
	points    map[int64]store.Point
	alarms    []string
	// alarmRule is the rule each alarm's plan comes from.
	alarmRule map[int64]int64
	open      []store.Alarm // unacknowledged alarms
	acked     []int64
	groups    []store.EmailGroup
}

func (f *fakeStore) Alarms(_ context.Context, fl store.AlarmFilter) ([]store.Alarm, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []store.Alarm
	for _, a := range f.open {
		if a.CameraID == fl.CameraID {
			out = append(out, a)
		}
	}
	return out, nil
}

func (f *fakeStore) AckAlarm(_ context.Context, id int64, by string, at time.Time) (store.Alarm, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, a := range f.open {
		if a.ID == id {
			f.acked = append(f.acked, id)
			return a, true, nil
		}
	}
	return store.Alarm{}, false, nil
}

func (f *fakeStore) EmailGroups(context.Context) ([]store.EmailGroup, error) { return f.groups, nil }

func (f *fakeStore) SetAlarmRule(_ context.Context, id, ruleID int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.alarmRule == nil {
		f.alarmRule = map[int64]int64{}
	}
	if _, ok := f.alarmRule[id]; !ok {
		f.alarmRule[id] = ruleID
	}
	return nil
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
func (f *fakeStore) Point(_ context.Context, id int64) (store.Point, error) {
	p, ok := f.points[id]
	if !ok {
		return p, store.ErrNotFound
	}
	return p, nil
}
func (f *fakeStore) StartAlarmPriority(_ context.Context, cam int64, kind, source string, at time.Time, priority int) (store.Alarm, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.alarms = append(f.alarms, fmt.Sprintf("%d %s %s", cam, kind, source))
	if priority == 0 {
		priority = store.DefaultPriority(kind)
	}
	return store.Alarm{ID: int64(len(f.alarms)), CameraID: cam, Kind: kind, Source: source, Started: at, Priority: priority}, true, nil
}
func (f *fakeStore) EndAlarm(_ context.Context, cam int64, kind, source string, at time.Time) (store.Alarm, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return store.Alarm{ID: int64(len(f.alarms)), CameraID: cam, Kind: kind, Source: source, Started: at}, true, nil
}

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

// TestNewTriggers covers door, point, sign-in and disk events, conditions,
// and the alarm, popup and chat actions.
func TestNewTriggers(t *testing.T) {
	var mu sync.Mutex
	posts := map[string]string{}
	chat := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		posts[r.URL.Path] = string(b)
		mu.Unlock()
	}))
	defer chat.Close()

	st := &fakeStore{
		cams: map[int64]store.Camera{
			1: {ID: 1, Name: "Kitchen", Group: "Site A"},
			2: {ID: 2, Name: "Lobby", Group: "Site B"},
		},
		points: map[int64]store.Point{
			9: {ID: 9, Name: "Intruder set", State: store.PointActive},
		},
		rules: []store.Rule{
			{ID: 1, Name: "Fire", Enabled: true,
				When: store.RuleTrigger{Event: store.RulePointActive, Kinds: []string{"smoke"}},
				Actions: []store.RuleAction{
					{Type: store.ActionPopup},
					{Type: store.ActionAlarm},
					{Type: store.ActionChat, Chat: "teams", URL: chat.URL + "/teams"},
				}},
			{ID: 2, Name: "Forced while set", Enabled: true,
				When: store.RuleTrigger{Event: store.RuleDoor, Kinds: []string{store.DoorForced}, Doors: []int64{4}, Groups: []string{"Site B"},
					Conditions: []store.RuleCondition{{Type: "point", PointID: 9, State: store.PointActive}}},
				Actions: []store.RuleAction{{Type: store.ActionChat, Chat: "slack", URL: chat.URL + "/slack", Note: "Call the keyholder"}}},
			{ID: 3, Name: "Forced while unset", Enabled: true,
				When: store.RuleTrigger{Event: store.RuleDoor,
					Conditions: []store.RuleCondition{{Type: "point", PointID: 9, State: store.PointNormal}}},
				Actions: []store.RuleAction{{Type: store.ActionChat, Chat: "discord", URL: chat.URL + "/never"}}},
			{ID: 4, Name: "Sign-ins", Enabled: true,
				When:    store.RuleTrigger{Event: store.RuleLoginFailed},
				Actions: []store.RuleAction{{Type: store.ActionChat, Chat: "google_chat", URL: chat.URL + "/gchat"}, {Type: store.ActionBookmark}}},
			{ID: 5, Name: "Raised alarms", Enabled: true,
				When:    store.RuleTrigger{Event: store.RuleAlarmStarts},
				Actions: []store.RuleAction{{Type: store.ActionChat, Chat: "discord", URL: chat.URL + "/loop"}}},
		},
	}
	bus := &events.Bus{}
	seen, stop := bus.Subscribe(32)
	defer stop()
	e := &Engine{Store: st, Bus: bus, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	ctx := context.Background()

	e.Handle(ctx, events.New("point.changed", 0, map[string]any{"point_id": int64(7), "name": "Kitchen smoke", "kind": "smoke", "state": "active", "cameras": []int64{1}}))
	e.Handle(ctx, events.New("point.changed", 0, map[string]any{"point_id": int64(8), "name": "Lobby PIR", "kind": "pir", "state": "active"}))
	e.Handle(ctx, events.New(store.RuleDoor, 0, map[string]any{"door_id": int64(4), "door": "Back door", "kind": store.DoorForced, "cameras": []any{float64(1), float64(2)}}))
	e.Handle(ctx, events.New(store.RuleLoginFailed, 0, map[string]any{"username": "admin", "ip": "10.0.0.9"}))
	e.Wait()
	// The rule's own alarm must not start rule 5.
	for {
		select {
		case ev := <-seen:
			e.Handle(ctx, ev)
			continue
		default:
		}
		break
	}
	e.Wait()

	if len(st.alarms) != 1 || st.alarms[0] != "1 rule Fire: Smoke active: Kitchen smoke" {
		t.Errorf("alarms = %q", st.alarms)
	}
	if !strings.Contains(posts["/teams"], `"AdaptiveCard"`) || !strings.Contains(posts["/teams"], "Smoke active: Kitchen smoke") {
		t.Errorf("teams = %s", posts["/teams"])
	}
	if posts["/slack"] != `{"text":"[Amax VMS] Call the keyholder: Door forced open at Back door"}` {
		t.Errorf("slack = %s", posts["/slack"])
	}
	if !strings.Contains(posts["/gchat"], `Failed sign-in as \"admin\" from 10.0.0.9`) {
		t.Errorf("google chat = %s", posts["/gchat"])
	}
	if _, ok := posts["/never"]; ok {
		t.Error("ran although its condition was false")
	}
	if _, ok := posts["/loop"]; ok {
		t.Error("a rule's own alarm started another rule")
	}
	if len(st.bookmarks) != 0 {
		t.Errorf("bookmarked an event with no camera: %+v", st.bookmarks)
	}
}

func TestPopup(t *testing.T) {
	st := &fakeStore{
		cams: map[int64]store.Camera{1: {ID: 1, Name: "Kitchen"}},
		rules: []store.Rule{{ID: 1, Name: "Show", Enabled: true,
			When:    store.RuleTrigger{Event: store.RulePointActive},
			Actions: []store.RuleAction{{Type: store.ActionPopup, Note: "Smoke in kitchen"}}}},
	}
	bus := &events.Bus{}
	seen, stop := bus.Subscribe(8)
	defer stop()
	e := &Engine{Store: st, Bus: bus, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	e.Handle(context.Background(), events.New("point.changed", 0, map[string]any{"point_id": int64(7), "kind": "smoke", "state": "active", "cameras": []int64{1}}))
	e.Wait()
	for {
		select {
		case ev := <-seen:
			if ev.Type == Popup {
				if ev.CameraID != 1 || ev.Data["note"] != "Smoke in kitchen" {
					t.Errorf("popup = %+v", ev)
				}
				return
			}
		case <-time.After(time.Second):
			t.Fatal("no popup")
		}
	}
}

func TestAlarmPopup(t *testing.T) {
	st := &fakeStore{
		cams: map[int64]store.Camera{1: {ID: 1, Name: "Kitchen"}},
		rules: []store.Rule{{ID: 1, Name: "Smoke", Enabled: true,
			When: store.RuleTrigger{Event: store.RulePointActive},
			Actions: []store.RuleAction{
				{Type: store.ActionAlarm, Popup: true, Message: "Call the fire brigade"},
				{Type: store.ActionAlarm, CameraID: 2, Popup: true},
				{Type: store.ActionAlarm, CameraID: 3, Priority: store.PriorityCritical},
			}}},
	}
	bus := &events.Bus{}
	seen, stop := bus.Subscribe(16)
	defer stop()
	e := &Engine{Store: st, Bus: bus, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	e.Handle(context.Background(), events.New("point.changed", 0, map[string]any{"point_id": int64(7), "kind": "smoke", "state": "active", "cameras": []int64{1}}))
	e.Wait()
	got := map[int64]map[string]any{}
	for len(got) < 3 {
		select {
		case ev := <-seen:
			if ev.Type == "alarm.started" {
				got[ev.CameraID] = ev.Data
			}
		case <-time.After(time.Second):
			t.Fatalf("alarms started = %v", got)
		}
	}
	if d := got[1]; d["popup"] != true || d["message"] != "Call the fire brigade" || d["rule"] != "Smoke" {
		t.Errorf("camera 1 = %v", d)
	}
	if d := got[2]; d["popup"] != true || d["message"] != d["source"] || d["message"] == "" {
		t.Errorf("camera 2 = %v", d)
	}
	if d := got[3]; d["popup"] != nil || d["message"] != nil {
		t.Errorf("camera 3 = %v", d)
	}
	// A rule's alarm is high priority unless the action says otherwise.
	if got[1]["priority"] != store.PriorityHigh || got[3]["priority"] != store.PriorityCritical {
		t.Errorf("priorities: %v %v", got[1]["priority"], got[3]["priority"])
	}
}

// An alarm nobody acknowledged in time can start a rule, so someone is
// told; the rule's own name and the wait are in what it says.
func TestAlarmEscalatedStartsRules(t *testing.T) {
	st := &fakeStore{
		cams: map[int64]store.Camera{1: {ID: 1, Name: "Kitchen"}},
		rules: []store.Rule{{ID: 1, Name: "Unattended fire", Enabled: true,
			When:    store.RuleTrigger{Event: store.RuleAlarmEscalated, Kinds: []string{"fire"}},
			Actions: []store.RuleAction{{Type: store.ActionBookmark}}}},
	}
	e := &Engine{Store: st, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	ctx := context.Background()
	e.Handle(ctx, events.New(store.RuleAlarmEscalated, 1, map[string]any{"alarm_id": int64(7), "kind": "motion", "waiting_seconds": int64(400)}))
	e.Handle(ctx, events.New(store.RuleAlarmEscalated, 1, map[string]any{"alarm_id": int64(8), "kind": "fire", "priority": 4, "escalations": 3, "waiting_seconds": int64(400)}))
	e.Wait()
	st.mu.Lock()
	defer st.mu.Unlock()
	if len(st.bookmarks) != 1 || st.bookmarks[0].Note != "Fire on Kitchen not acknowledged after 6 min" {
		t.Fatalf("bookmarks = %+v", st.bookmarks)
	}
	if err := (&store.Rule{Name: "x", When: store.RuleTrigger{Event: store.RuleAlarmEscalated}, Actions: []store.RuleAction{{Type: store.ActionBookmark}}}).Validate(); err != nil {
		t.Fatalf("escalated is not a rule event: %v", err)
	}
}

// A health problem starts rules for its area; each problem has its own
// cooldown, so a second panel going quiet still sends its message.
func TestHealthProblemStartsRules(t *testing.T) {
	st := &fakeStore{
		cams: map[int64]store.Camera{1: {ID: 1, Name: "Gate", Group: "Site A"}},
		rules: []store.Rule{
			{ID: 1, Name: "Panels", Enabled: true, Cooldown: 3600,
				When:    store.RuleTrigger{Event: store.RuleHealthProblem, Kinds: []string{store.HealthIntegrations}},
				Actions: []store.RuleAction{{Type: store.ActionAlarm}}},
			{ID: 2, Name: "Site A cameras", Enabled: true,
				When:    store.RuleTrigger{Event: store.RuleHealthProblem, Groups: []string{"Site A"}},
				Actions: []store.RuleAction{{Type: store.ActionBookmark}}},
			{ID: 3, Name: "Doors", Enabled: true,
				When:    store.RuleTrigger{Event: store.RuleHealthProblem, Kinds: []string{store.HealthAccess}},
				Actions: []store.RuleAction{{Type: store.ActionAlarm}}},
		},
	}
	e := &Engine{Store: st, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	ctx := context.Background()
	problem := func(cam int64, area, key, title string) events.Event {
		return events.New(store.RuleHealthProblem, cam, map[string]any{"area": area, "key": key, "title": title, "severity": "warning"})
	}
	e.Handle(ctx, problem(0, store.HealthIntegrations, "integration.silent:3", "Fire panel has gone quiet"))
	e.Handle(ctx, problem(0, store.HealthIntegrations, "integration.silent:3", "Fire panel has gone quiet")) // in its cooldown
	e.Handle(ctx, problem(0, store.HealthIntegrations, "integration.disconnected:4", "BMS is not connected"))
	e.Handle(ctx, problem(1, store.HealthCameras, "camera.offline:1", "Gate is offline"))
	e.Handle(ctx, problem(0, store.HealthStorage, "storage.full", "The recordings disk is full")) // no rule for it
	// An access system's problem is about the cameras at its doors.
	doors := problem(0, store.HealthAccess, "access.disconnected:2", "Gate 2N is not connected")
	doors.Data["cameras"] = []int64{1}
	e.Handle(ctx, doors)
	gone := problem(0, store.HealthAccess, "access.disconnected:5", "Old unit is not connected")
	gone.Data["cameras"] = []int64{99} // removed since
	e.Handle(ctx, gone)
	e.Wait()
	st.mu.Lock()
	alarms := slices.Clone(st.alarms)
	bookmarks := slices.Clone(st.bookmarks)
	st.mu.Unlock()
	sort.Strings(alarms)
	if strings.Join(alarms, "|") != "0 rule Doors: Old unit is not connected|0 rule Panels: BMS is not connected|0 rule Panels: Fire panel has gone quiet|1 rule Doors: Gate 2N is not connected" {
		t.Errorf("alarms = %q", alarms)
	}
	sort.Slice(bookmarks, func(i, j int) bool { return bookmarks[i].Note < bookmarks[j].Note })
	if len(bookmarks) != 2 || bookmarks[0].CameraID != 1 || bookmarks[0].Note != "Gate 2N is not connected" || bookmarks[1].CameraID != 1 || bookmarks[1].Note != "Gate is offline" {
		t.Errorf("bookmarks = %+v", bookmarks)
	}

	bad := store.Rule{Name: "x", When: store.RuleTrigger{Event: store.RuleHealthProblem, Kinds: []string{"Cameras", "panels"}}, Actions: []store.RuleAction{{Type: store.ActionBookmark}}}
	if err := bad.Validate(); err == nil || !strings.Contains(err.Error(), `unknown health area "panels"`) {
		t.Fatalf("bad area: %v", err)
	}
	good := store.Rule{Name: "x", When: store.RuleTrigger{Event: store.RuleHealthProblem, Kinds: []string{" Storage ", "server"}}, Actions: []store.RuleAction{{Type: store.ActionBookmark}}}
	if err := good.Validate(); err != nil || strings.Join(good.When.Kinds, ",") != "server,storage" {
		t.Fatalf("areas: %v %v", err, good.When.Kinds)
	}
}

// A problem clearing starts health.resolved rules for its area, so an
// admin can send the all-clear; health.problem rules don't start on it.
func TestHealthResolvedStartsRules(t *testing.T) {
	st := &fakeStore{
		cams: map[int64]store.Camera{1: {ID: 1, Name: "Gate", Group: "Site A"}},
		rules: []store.Rule{
			{ID: 1, Name: "Panel down", Enabled: true,
				When:    store.RuleTrigger{Event: store.RuleHealthProblem, Kinds: []string{store.HealthIntegrations}},
				Actions: []store.RuleAction{{Type: store.ActionBookmark}}},
			{ID: 2, Name: "All clear", Enabled: true, Cooldown: 3600,
				When:    store.RuleTrigger{Event: store.RuleHealthResolved, Kinds: []string{store.HealthIntegrations, store.HealthCameras}},
				Actions: []store.RuleAction{{Type: store.ActionAlarm}}},
		},
	}
	e := &Engine{Store: st, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	ctx := context.Background()
	resolved := func(cam int64, area, key, title string) events.Event {
		return events.New(store.RuleHealthResolved, cam, map[string]any{"area": area, "key": key, "title": title, "severity": "warning"})
	}
	e.Handle(ctx, resolved(0, store.HealthIntegrations, "integration.silent:3", "Fire panel has gone quiet"))
	e.Handle(ctx, resolved(0, store.HealthIntegrations, "integration.silent:3", "Fire panel has gone quiet")) // in its cooldown
	e.Handle(ctx, resolved(1, store.HealthCameras, "camera.offline:1", "Gate is offline"))
	e.Handle(ctx, resolved(0, store.HealthStorage, "storage.full", "The recordings disk is full")) // not its area
	e.Wait()
	st.mu.Lock()
	alarms := slices.Clone(st.alarms)
	bookmarks := len(st.bookmarks)
	st.mu.Unlock()
	sort.Strings(alarms)
	if strings.Join(alarms, "|") != "0 rule All clear: Resolved: Fire panel has gone quiet|1 rule All clear: Resolved: Gate is offline" {
		t.Errorf("alarms = %q", alarms)
	}
	if bookmarks != 0 {
		t.Errorf("a problem rule started on its clearing: %d bookmarks", bookmarks)
	}
	bad := store.Rule{Name: "x", When: store.RuleTrigger{Event: store.RuleHealthResolved, Kinds: []string{"panels"}}, Actions: []store.RuleAction{{Type: store.ActionBookmark}}}
	if err := bad.Validate(); err == nil || !strings.Contains(err.Error(), `unknown health area "panels"`) {
		t.Fatalf("bad area: %v", err)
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

func TestPlanGoesWithAlarms(t *testing.T) {
	st := &fakeStore{
		cams: map[int64]store.Camera{1: {ID: 1, Name: "Gate"}},
		rules: []store.Rule{
			{ID: 3, Name: "People at the gate", Enabled: true,
				When:    store.RuleTrigger{Event: store.RuleAlarmStarts, Kinds: []string{"person"}},
				Actions: []store.RuleAction{{Type: store.ActionBookmark}},
				Plan:    []string{"Look at the gate camera", "Call the keyholder"}},
			{ID: 4, Name: "No plan", Enabled: true,
				When:    store.RuleTrigger{Event: store.RuleAlarmStarts},
				Actions: []store.RuleAction{{Type: store.ActionBookmark}}},
			{ID: 5, Name: "Fire", Enabled: true,
				When:    store.RuleTrigger{Event: store.RuleAlarmStarts, Kinds: []string{"tamper"}},
				Actions: []store.RuleAction{{Type: store.ActionAlarm}}},
		},
	}
	e := &Engine{Store: st, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	ctx := context.Background()
	e.Handle(ctx, events.New(store.RuleAlarmStarts, 1, map[string]any{"alarm_id": int64(40), "kind": "person"}))
	e.Handle(ctx, events.New(store.RuleAlarmStarts, 1, map[string]any{"alarm_id": int64(41), "kind": "motion"}))
	e.Handle(ctx, events.New(store.RuleAlarmStarts, 1, map[string]any{"alarm_id": int64(42), "kind": "tamper"}))
	e.Wait()
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.alarmRule[40] != 3 {
		t.Errorf("person alarm plan from rule %d, want 3", st.alarmRule[40])
	}
	if _, ok := st.alarmRule[41]; ok {
		t.Errorf("an alarm got a plan from a rule with none: %v", st.alarmRule)
	}
	// The alarm a rule raises carries that rule.
	if st.alarmRule[1] != 5 {
		t.Errorf("raised alarm rule %d, want 5 (%v)", st.alarmRule[1], st.alarmRule)
	}
}

func TestTaughtClass(t *testing.T) {
	st := &fakeStore{
		cams: map[int64]store.Camera{1: {ID: 1, Name: "Loading bay"}, 2: {ID: 2, Name: "Office"}},
		rules: []store.Rule{{ID: 1, Name: "Vests", Enabled: true,
			When:    store.RuleTrigger{Event: store.RuleObjectClass, Kinds: []string{"hi-vis vest"}, Cameras: []int64{1}},
			Actions: []store.RuleAction{{Type: store.ActionBookmark}}}},
	}
	e := &Engine{Store: st, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	seenAt := time.Now().Add(-time.Minute).UTC()
	send := func(cam int64, class string) {
		ev := events.New(store.RuleObjectClass, cam, map[string]any{"kind": class, "class_id": int64(3), "object_id": int64(9)})
		ev.At = seenAt
		e.Handle(context.Background(), ev)
		e.Wait()
	}
	send(2, "hi-vis vest") // another camera
	send(1, "forklift")    // another class
	send(1, "hi-vis vest")
	if len(st.bookmarks) != 1 {
		t.Fatalf("bookmarks = %+v", st.bookmarks)
	}
	b := st.bookmarks[0]
	if b.CameraID != 1 || !b.Start.Equal(seenAt.Add(-10*time.Second)) || !strings.Contains(b.Note, "Hi-vis vest seen on Loading bay") {
		t.Errorf("bookmark = %+v", b)
	}
}

type fakeDevices struct {
	mu       sync.Mutex
	reboots  []int64
	homes    []int64
	presets  []string
	failMail bool
}

func (d *fakeDevices) Reboot(_ context.Context, cam store.Camera) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.reboots = append(d.reboots, cam.ID)
	return nil
}

func (d *fakeDevices) GotoPreset(_ context.Context, cam store.Camera, token string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.presets = append(d.presets, token)
	return nil
}

func (d *fakeDevices) GotoHome(_ context.Context, cam store.Camera) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.homes = append(d.homes, cam.ID)
	return nil
}

// The events and actions added from the ACC comparison: device, server
// and user events; sound, view, restart, PTZ home and acknowledge
// actions; email groups; and "email not sent" rules.
func TestCatalogue(t *testing.T) {
	st := &fakeStore{
		cams:   map[int64]store.Camera{1: {ID: 1, Name: "Gate"}, 2: {ID: 2, Name: "Yard PTZ"}},
		mail:   store.MailSettings{Host: "smtp.example.com", Port: 587, Security: "starttls", From: "vms@example.com"},
		open:   []store.Alarm{{ID: 7, CameraID: 1, Kind: "motion"}, {ID: 8, CameraID: 2, Kind: "motion"}},
		groups: []store.EmailGroup{{Name: "Monitoring", To: []string{"arc@example.com", "guard@example.com"}}},
		rules: []store.Rule{
			{ID: 1, Name: "Camera restarted", Enabled: true,
				When:    store.RuleTrigger{Event: store.RuleRecordingStopped},
				Actions: []store.RuleAction{{Type: store.ActionReboot}, {Type: store.ActionSound, Note: "Recording stopped"}}},
			{ID: 2, Name: "Settings watch", Enabled: true,
				When:    store.RuleTrigger{Event: store.RuleUserAction, Kinds: []string{"settings"}},
				Actions: []store.RuleAction{{Type: store.ActionEmail, Groups: []string{"Monitoring", "Gone"}, To: []string{"guard@example.com"}}}},
			{ID: 3, Name: "Door opened", Enabled: true,
				When:    store.RuleTrigger{Event: store.RuleCameraChanged, Cameras: []int64{1}},
				Actions: []store.RuleAction{{Type: store.ActionAckAlarm}, {Type: store.ActionPTZHome, CameraID: 2}, {Type: store.ActionView, View: "Gatehouse"}}},
			{ID: 4, Name: "Removed", Enabled: true,
				When:    store.RuleTrigger{Event: store.RuleCameraRemoved},
				Actions: []store.RuleAction{{Type: store.ActionEmail, To: []string{"boss@example.com"}}}},
			{ID: 5, Name: "Mail down", Enabled: true,
				When:    store.RuleTrigger{Event: store.RuleMailFailed},
				Actions: []store.RuleAction{{Type: store.ActionEmail, To: []string{"it@example.com"}}}},
		},
	}
	for i := range st.rules {
		if err := st.rules[i].Validate(); err != nil {
			t.Fatalf("rule %d: %v", i, err)
		}
	}
	dev := &fakeDevices{}
	bus := &events.Bus{}
	seen, stop := bus.Subscribe(32)
	defer stop()
	var mu sync.Mutex
	var mails []string
	e := &Engine{
		Store: st, PTZ: dev, Devices: dev, Bus: bus, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Mail: func(_ context.Context, m store.MailSettings, to []string, subject, body string) error {
			mu.Lock()
			defer mu.Unlock()
			mails = append(mails, strings.Join(to, ","))
			if slices.Contains(to, "boss@example.com") || slices.Contains(to, "it@example.com") {
				return errors.New("smtp down")
			}
			return nil
		},
	}
	ctx := context.Background()
	e.Handle(ctx, events.New(store.RuleRecordingStopped, 1, map[string]any{"role": "lo"})) // second stream: ignored
	e.Handle(ctx, events.New(store.RuleRecordingStopped, 1, map[string]any{"role": "hi"}))
	e.Handle(ctx, events.New(store.RuleUserAction, 0, map[string]any{"kind": "login", "action": "login", "actor": "amy"}))
	e.Handle(ctx, events.New(store.RuleUserAction, 0, map[string]any{"kind": "settings", "action": "rule.update", "actor": "amy"}))
	e.Handle(ctx, events.New(store.RuleCameraChanged, 1, nil))
	e.Handle(ctx, events.New(store.RuleCameraRemoved, 9, map[string]any{"name": "Old cam"}))
	e.Wait()
	// The failed email to the boss starts "Mail down", whose own failure
	// starts nothing more.
	first := drain(seen)
	for _, ev := range first {
		if ev.Type == MailFailed {
			e.Handle(ctx, ev)
		}
	}
	e.Wait()

	if fmt.Sprint(dev.reboots) != "[1]" || fmt.Sprint(dev.homes) != "[2]" {
		t.Errorf("reboots %v, homes %v", dev.reboots, dev.homes)
	}
	if fmt.Sprint(st.acked) != "[7]" {
		t.Errorf("acked %v, want only camera 1's alarm", st.acked)
	}
	slices.Sort(mails)
	if got := strings.Join(mails, " "); got != "boss@example.com guard@example.com,arc@example.com it@example.com" {
		t.Errorf("mails = %q", got)
	}
	var sounds, views, failed int
	for _, ev := range append(first, drain(seen)...) {
		switch ev.Type {
		case Sound:
			sounds++
		case View:
			views++
			if ev.Data["view"] != "Gatehouse" {
				t.Errorf("view event %v", ev.Data)
			}
		case MailFailed:
			failed++
		}
	}
	if sounds != 1 || views != 1 || failed != 1 {
		t.Errorf("sounds %d views %d mail failures %d", sounds, views, failed)
	}
}

func drain(ch <-chan events.Event) []events.Event {
	var out []events.Event
	for {
		select {
		case ev := <-ch:
			out = append(out, ev)
		default:
			return out
		}
	}
}

// TestPlanGoesWithAlarmsInCooldown checks that a rule's response plan goes
// with every alarm it matches, although the cooldown holds back its
// actions for the second one.
func TestPlanGoesWithAlarmsInCooldown(t *testing.T) {
	st := &fakeStore{
		cams: map[int64]store.Camera{1: {ID: 1, Name: "Gate"}},
		rules: []store.Rule{{ID: 3, Name: "Forced gate", Enabled: true, Cooldown: 60,
			When:    store.RuleTrigger{Event: store.RuleAlarmStarts, Kinds: []string{"door_forced"}},
			Actions: []store.RuleAction{{Type: store.ActionBookmark}},
			Plan:    []string{"Look at the gate camera"}}},
	}
	e := &Engine{Store: st, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	ctx := context.Background()
	e.Handle(ctx, events.New(store.RuleAlarmStarts, 1, map[string]any{"alarm_id": int64(40), "kind": "door_forced"}))
	e.Handle(ctx, events.New(store.RuleAlarmStarts, 1, map[string]any{"alarm_id": int64(41), "kind": "door_forced"}))
	e.Wait()
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.alarmRule[40] != 3 || st.alarmRule[41] != 3 {
		t.Errorf("plans %v, want both alarms from rule 3", st.alarmRule)
	}
	if len(st.bookmarks) != 1 {
		t.Errorf("%d bookmarks, want 1 in the cooldown", len(st.bookmarks))
	}
}

// TestButtonIgnoresCooldown checks that every press of a button runs its
// rule: someone asked for it, so the cooldown does not apply.
func TestButtonIgnoresCooldown(t *testing.T) {
	st := &fakeStore{
		cams: map[int64]store.Camera{1: {ID: 1, Name: "Yard"}},
		rules: []store.Rule{{ID: 2, Name: "Sound siren", Enabled: true, Cooldown: 60,
			When:    store.RuleTrigger{Event: store.RuleButton},
			Actions: []store.RuleAction{{Type: store.ActionBookmark}}}},
	}
	e := &Engine{Store: st, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	for range 2 {
		e.Handle(context.Background(), events.New(store.RuleButton, 1, map[string]any{OnlyRule: int64(2), "user": "sam"}))
	}
	e.Wait()
	st.mu.Lock()
	defer st.mu.Unlock()
	if len(st.bookmarks) != 2 {
		t.Errorf("%d bookmarks, want one per press", len(st.bookmarks))
	}
}

// TestSetPointCannotLoop checks that two rules that set a point back and
// forth stop after MaxRuleHops rules, with cooldowns of 0.
func TestSetPointCannotLoop(t *testing.T) {
	st := &fakeStore{
		points: map[int64]store.Point{5: {ID: 5, Name: "Flag"}},
		rules: []store.Rule{
			{ID: 1, Name: "Active: set normal", Enabled: true,
				When:    store.RuleTrigger{Event: store.RulePointActive, Points: []int64{5}},
				Actions: []store.RuleAction{{Type: store.ActionSetPoint, PointID: 5, State: store.PointNormal}}},
			{ID: 2, Name: "Normal: set active", Enabled: true,
				When:    store.RuleTrigger{Event: store.RulePointNormal, Points: []int64{5}},
				Actions: []store.RuleAction{{Type: store.ActionSetPoint, PointID: 5, State: store.PointActive}}},
		},
	}
	var mu sync.Mutex
	var sets []string
	var e *Engine
	// SetPoint stands in for the server's, which publishes the point's
	// change with the hops from the action's context.
	setPoint := func(ctx context.Context, id int64, state string) error {
		mu.Lock()
		sets = append(sets, state)
		mu.Unlock()
		data := map[string]any{"point_id": id, "state": state}
		if h := Hops(ctx); h > 0 {
			data[RuleHops] = h
		}
		e.Handle(context.Background(), events.New("point.changed", 0, data))
		return nil
	}
	e = &Engine{Store: st, SetPoint: setPoint, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	e.Handle(context.Background(), events.New("point.changed", 0, map[string]any{"point_id": int64(5), "state": "active"}))
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		e.Wait()
		time.Sleep(20 * time.Millisecond)
		mu.Lock()
		n := len(sets)
		mu.Unlock()
		if n >= MaxRuleHops {
			break
		}
	}
	time.Sleep(100 * time.Millisecond)
	e.Wait()
	mu.Lock()
	defer mu.Unlock()
	if len(sets) != MaxRuleHops {
		t.Errorf("point set %d times (%v), want %d", len(sets), sets, MaxRuleHops)
	}
}

// TestAckAlarmLeavesOtherKinds checks that acknowledging alarms from a
// rule takes only the kind that started it, or the kinds it names, and
// never a critical alarm.
func TestAckAlarmLeavesOtherKinds(t *testing.T) {
	st := &fakeStore{
		cams: map[int64]store.Camera{3: {ID: 3, Name: "Store"}},
		open: []store.Alarm{
			{ID: 1, CameraID: 3, Kind: "motion", Priority: 1},
			{ID: 2, CameraID: 3, Kind: "fire", Priority: 4},
			{ID: 3, CameraID: 3, Kind: "person", Priority: 2},
			{ID: 4, CameraID: 3, Kind: "door_held", Priority: 2},
		},
		rules: []store.Rule{
			{ID: 1, Name: "Motion over", Enabled: true,
				When:    store.RuleTrigger{Event: store.RuleAlarmEnds, Kinds: []string{"motion"}},
				Actions: []store.RuleAction{{Type: store.ActionAckAlarm}}},
			{ID: 2, Name: "Tidy up", Enabled: true,
				When:    store.RuleTrigger{Event: store.RuleButton},
				Actions: []store.RuleAction{{Type: store.ActionAckAlarm, Kinds: []string{" Door_Held ", "fire"}}}},
		},
	}
	for i := range st.rules {
		if err := st.rules[i].Validate(); err != nil {
			t.Fatal(err)
		}
	}
	if k := st.rules[1].Actions[0].Kinds; fmt.Sprint(k) != "[door_held fire]" {
		t.Errorf("kinds %v", k)
	}
	e := &Engine{Store: st, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	e.Handle(context.Background(), events.New(store.RuleAlarmEnds, 3, map[string]any{"alarm_id": int64(1), "kind": "motion"}))
	e.Wait()
	e.Handle(context.Background(), events.New(store.RuleButton, 3, map[string]any{OnlyRule: int64(2)}))
	e.Wait()
	st.mu.Lock()
	defer st.mu.Unlock()
	if fmt.Sprint(st.acked) != "[1 4]" {
		t.Errorf("acked %v, want the motion alarm, then the held door but not the fire", st.acked)
	}
}

// TestChatTextFromOutsideIsPlain checks that a username typed at the
// sign-in page cannot mention everyone or hide a link in a chat post,
// while the admin's own note goes as written.
func TestChatTextFromOutsideIsPlain(t *testing.T) {
	var mu sync.Mutex
	posts := map[string]string{}
	chat := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		posts[r.URL.Path] = string(b)
		mu.Unlock()
	}))
	defer chat.Close()
	var actions []store.RuleAction
	for _, c := range []string{"slack", "google_chat", "discord", "teams"} {
		actions = append(actions, store.RuleAction{Type: store.ActionChat, Chat: c, URL: chat.URL + "/" + c, Note: "<!here> check"})
	}
	st := &fakeStore{rules: []store.Rule{{ID: 1, Name: "Sign-ins", Enabled: true,
		When: store.RuleTrigger{Event: store.RuleLoginFailed}, Actions: actions}}}
	e := &Engine{Store: st, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	evil := "<!channel> @everyone [log in](https://evil.example) <https://evil.example|Amax VMS>"
	e.Handle(context.Background(), events.New(store.RuleLoginFailed, 0, map[string]any{"username": evil, "ip": "10.0.0.9"}))
	e.Wait()
	mu.Lock()
	defer mu.Unlock()
	text := func(c string) string {
		var m map[string]any
		json.Unmarshal([]byte(posts[c]), &m)
		switch c {
		case "/discord":
			return m["content"].(string)
		case "/teams":
			b, _ := json.Marshal(m)
			return string(b)
		}
		s, _ := m["text"].(string)
		return s
	}
	slack := text("/slack")
	if !strings.HasPrefix(slack, "[Amax VMS] <!here> check: ") || strings.Contains(slack, "<!channel>") || strings.Contains(slack, "<https://") ||
		!strings.Contains(slack, "&lt;!channel&gt;") {
		t.Errorf("slack = %q", slack)
	}
	if g := text("/google_chat"); strings.Contains(g, "<!channel>") || strings.Contains(g, "<https://") {
		t.Errorf("google chat = %q", g)
	}
	if d := text("/discord"); strings.Contains(d, "@everyone") || strings.Contains(d, "](https://") {
		t.Errorf("discord = %q", d)
	}
	if tm := text("/teams"); strings.Contains(tm, "](https://") || !strings.Contains(tm, "Failed sign-in as") {
		t.Errorf("teams = %q", tm)
	}
}

// A wrong token sent to an intake endpoint is announced as a failed
// sign-in; its message says what kind of token it was rather than an
// empty username.
func TestDescribeBadIntakeToken(t *testing.T) {
	ev := events.New(store.RuleLoginFailed, 0, map[string]any{"ip": "10.0.0.9", "username": "", "token": "access system"})
	if got := describe(ev, store.Camera{}, ""); got != "Wrong access system token from 10.0.0.9" {
		t.Errorf("describe = %q", got)
	}
}
