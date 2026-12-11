// Package rules runs the admin's rules: when an event matches a rule, it
// does the rule's actions, such as turning a PTZ camera to a preset or
// sending an email.
package rules

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/events"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// Fired is the event sent after a rule runs. Its data has the rule's id
// and name and the outcome of each action.
const Fired = "rule.fired"

// Store is what the engine reads and writes.
type Store interface {
	Rules(ctx context.Context) ([]store.Rule, error)
	Camera(ctx context.Context, id int64) (store.Camera, error)
	AddBookmark(ctx context.Context, b *store.Bookmark) error
	Mail(ctx context.Context) (store.MailSettings, error)
	Point(ctx context.Context, id int64) (store.Point, error)
	StartAlarm(ctx context.Context, cameraID int64, kind, source string, at time.Time) (store.Alarm, bool, error)
	EndAlarm(ctx context.Context, cameraID int64, kind, source string, at time.Time) (store.Alarm, bool, error)
	SetAlarmRule(ctx context.Context, id, ruleID int64) error
	Alarms(ctx context.Context, f store.AlarmFilter) ([]store.Alarm, error)
	AckAlarm(ctx context.Context, id int64, by string, at time.Time) (store.Alarm, bool, error)
	EmailGroups(ctx context.Context) ([]store.EmailGroup, error)
}

// Sound is the event that asks every open app to play an alert sound.
const Sound = "rule.sound"

// View is the event that asks every open app to open a saved view.
const View = "rule.view"

// MailFailed is the event sent when a rule's email could not be sent.
const MailFailed = store.RuleMailFailed

// Devices restarts cameras.
type Devices interface {
	Reboot(ctx context.Context, cam store.Camera) error
}

// Homer is a PTZ that can go to its home position.
type Homer interface {
	GotoHome(ctx context.Context, cam store.Camera) error
}

// Popup is the event that asks every open app to show a camera.
const Popup = "rule.popup"

// AlarmKind is the kind of alarm a rule raises.
const AlarmKind = "rule"

// PTZ turns a camera to a preset.
type PTZ interface {
	GotoPreset(ctx context.Context, cam store.Camera, token string) error
}

// Relays switch camera outputs.
type Relays interface {
	// Pulse switches an output on, and off again after seconds.
	Pulse(ctx context.Context, cam store.Camera, token string, seconds int) error
}

// Mailer sends one email.
type Mailer func(ctx context.Context, m store.MailSettings, to []string, subject, body string) error

// Engine matches events against rules and runs their actions.
type Engine struct {
	Store  Store
	PTZ    PTZ
	Relays Relays
	// Devices restarts cameras; nil means rules can't.
	Devices Devices
	Mail    Mailer
	HTTP    *http.Client
	Bus     *events.Bus
	Log     *slog.Logger
	Server  string // name used in emails, such as the host name

	// Now and Location give the time schedules are checked against;
	// the defaults are time.Now and the server's zone.
	Now      func() time.Time
	Location *time.Location

	mu   sync.Mutex
	last map[[3]int64]time.Time // rule, camera, door or point -> last run
	wg   sync.WaitGroup
}

// ActionTimeout bounds each action.
const ActionTimeout = 30 * time.Second

// Run handles events until ctx ends.
func (e *Engine) Run(ctx context.Context) {
	ch, stop := e.Bus.Subscribe(256)
	defer stop()
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-ch:
			if !ok {
				return
			}
			e.Handle(ctx, ev)
		}
	}
}

// Wait waits for actions that are still running, for tests.
func (e *Engine) Wait() { e.wg.Wait() }

func (e *Engine) now() time.Time {
	t := time.Now()
	if e.Now != nil {
		t = e.Now()
	}
	if e.Location != nil {
		t = t.In(e.Location)
	}
	return t
}

// pointChanged is the event integrations send; rules see it as
// point.active, point.fault or point.normal.
const pointChanged = "point.changed"

// Handle runs the rules that ev starts. Actions run in the background.
func (e *Engine) Handle(ctx context.Context, ev events.Event) {
	// Events a rule made, such as its own alarm, never start rules, so
	// rules cannot loop.
	if _, own := ev.Data["rule_id"]; own {
		return
	}
	typ := ev.Type
	var cams []int64
	if ev.CameraID != 0 {
		cams = []int64{ev.CameraID}
	}
	var door, point int64
	var removed store.Camera
	switch ev.Type {
	case store.RuleAlarmStarts, store.RuleAlarmEnds, store.RuleCameraAdded, store.RuleCameraChanged:
	case store.RuleCameraOffline, store.RuleCameraOnline, store.RuleRecordingStarted, store.RuleRecordingStopped:
		// Each camera has a main and a second stream; rules follow the main one.
		if role, _ := ev.Data["role"].(string); role != "" && role != "hi" {
			return
		}
	case store.RuleCameraRemoved:
		// The camera is gone, so the event says what it was.
		name, _ := ev.Data["name"].(string)
		removed = store.Camera{ID: ev.CameraID, Name: name}
		cams = nil
	case store.RuleServerStarted, store.RuleServerStopping, store.RuleMailFailed, store.RuleUserAction:
		cams = nil // not about a camera, whatever camera the event names
	case store.RuleDoor:
		door = toInt(ev.Data["door_id"])
		cams = toInts(ev.Data["cameras"])
	case pointChanged:
		state, _ := ev.Data["state"].(string)
		typ = "point." + state
		switch typ {
		case store.RulePointActive, store.RulePointFault, store.RulePointNormal:
		default:
			return
		}
		point = toInt(ev.Data["point_id"])
		cams = toInts(ev.Data["cameras"])
	case store.RuleLoginFailed, store.RuleDiskFull, store.RuleObjectClass:
	default:
		return
	}
	list, err := e.Store.Rules(ctx)
	if err != nil {
		e.Log.Error("rules: cannot load rules", "err", err)
		return
	}
	var loaded []store.Camera
	loadedOK := false
	kind, _ := ev.Data["kind"].(string)
	now := e.now()
	for _, r := range list {
		if !r.Enabled || r.When.Event != typ {
			continue
		}
		if !loadedOK {
			for _, id := range cams {
				if c, err := e.Store.Camera(ctx, id); err == nil {
					loaded = append(loaded, c)
				}
			}
			loadedOK = true
			if len(cams) > 0 && len(loaded) == 0 && door == 0 && point == 0 {
				return // camera removed meanwhile
			}
		}
		// The rule's camera is the first of the event's cameras that it
		// allows; an event with none has a zero camera.
		cam, ok := store.Camera{}, false
		if removed.ID != 0 {
			loaded = []store.Camera{removed}
		}
		for _, c := range loaded {
			if r.MatchesSubject(typ, c, kind, door, point, now) {
				cam, ok = c, true
				break
			}
		}
		if !ok && r.MatchesSubject(typ, store.Camera{}, kind, door, point, now) {
			ok = true
			if len(loaded) > 0 {
				cam = loaded[0]
			}
		}
		if !ok || !e.holds(ctx, r) || !e.due(r, cam.ID, door+point, now) {
			continue
		}
		// The rule's response plan goes with the alarm that started it.
		if id := toInt(ev.Data["alarm_id"]); id != 0 && len(r.Plan) > 0 && typ == store.RuleAlarmStarts {
			if err := e.Store.SetAlarmRule(ctx, id, r.ID); err != nil {
				e.Log.Warn("rules: cannot link the alarm to the rule's plan", "rule", r.ID, "err", err)
			}
		}
		e.wg.Add(1)
		go func() {
			defer e.wg.Done()
			e.run(context.WithoutCancel(ctx), r, cam, ev, kind)
		}()
	}
}

// holds reports whether the rule's conditions are all true.
func (e *Engine) holds(ctx context.Context, r store.Rule) bool {
	for _, c := range r.When.Conditions {
		p, err := e.Store.Point(ctx, c.PointID)
		if err != nil || p.State != c.State {
			return false
		}
	}
	return true
}

func toInt(v any) int64 {
	switch n := v.(type) {
	case int64:
		return n
	case int:
		return int64(n)
	case float64:
		return int64(n)
	}
	return 0
}

func toInts(v any) []int64 {
	switch l := v.(type) {
	case []int64:
		return l
	case []any:
		out := make([]int64, 0, len(l))
		for _, x := range l {
			if n := toInt(x); n != 0 {
				out = append(out, n)
			}
		}
		return out
	}
	return nil
}

// due reports whether the rule may run for the camera and door or point
// now, and if so records that it did.
func (e *Engine) due(r store.Rule, camID, subject int64, now time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.last == nil {
		e.last = map[[3]int64]time.Time{}
	}
	k := [3]int64{r.ID, camID, subject}
	if last, ok := e.last[k]; ok && now.Sub(last) < time.Duration(r.Cooldown)*time.Second {
		return false
	}
	e.last[k] = now
	return true
}

// Result is how one action went.
type Result struct {
	Action string `json:"action"`
	OK     bool   `json:"ok"`
	Error  string `json:"error,omitempty"`
}

func (e *Engine) run(ctx context.Context, r store.Rule, cam store.Camera, ev events.Event, kind string) {
	results := make([]Result, len(r.Actions))
	var wg sync.WaitGroup
	for i, a := range r.Actions {
		wg.Add(1)
		go func() {
			defer wg.Done()
			actx, cancel := context.WithTimeout(ctx, ActionTimeout)
			defer cancel()
			err := e.do(actx, a, r, cam, ev, kind)
			results[i] = Result{Action: a.Type, OK: err == nil}
			if err != nil {
				results[i].Error = err.Error()
				e.Log.Warn("rules: action failed", "rule", r.Name, "action", a.Type, "camera", cam.ID, "err", err)
				// An email that failed starts "email not sent" rules, unless
				// it was sent by one, which could go round for ever.
				if a.Type == store.ActionEmail && ev.Type != store.RuleMailFailed && e.Bus != nil {
					e.Bus.Publish(events.New(MailFailed, cam.ID, map[string]any{"rule": r.Name, "error": err.Error()}))
				}
			}
		}()
	}
	wg.Wait()
	e.Log.Info("rules: rule ran", "rule", r.Name, "camera", cam.ID, "event", ev.Type)
	if e.Bus != nil {
		e.Bus.Publish(events.New(Fired, cam.ID, map[string]any{"rule_id": r.ID, "name": r.Name, "event": ev.Type, "results": results}))
	}
}

// describe says what happened, for email subjects and bookmark notes.
func describe(ev events.Event, cam store.Camera, kind string) string {
	name := cam.Name
	if name == "" && cam.ID != 0 {
		name = fmt.Sprintf("Camera %d", cam.ID)
	}
	str := func(k string) string { v, _ := ev.Data[k].(string); return v }
	switch ev.Type {
	case store.RuleAlarmStarts, store.RuleAlarmEnds:
		// Alarms from points and doors with no camera say where instead.
		where, sep := name, "on"
		if cam.ID == 0 {
			where, sep = str("source"), "at"
			if where == "" {
				where = "the site"
			}
		}
		if ev.Type == store.RuleAlarmEnds {
			return fmt.Sprintf("%s ended %s %s", label(kind), sep, where)
		}
		return fmt.Sprintf("%s %s %s", label(kind), sep, where)
	case store.RuleCameraOffline:
		return name + " went offline"
	case store.RuleCameraOnline:
		return name + " is back online"
	case store.RuleDoor:
		return fmt.Sprintf("%s at %s", doorLabel(kind), str("door"))
	case pointChanged:
		p := str("name")
		switch str("state") {
		case store.PointActive:
			return fmt.Sprintf("%s active: %s", label(kind), p)
		case store.PointFault:
			return "Fault on " + p
		}
		return p + " back to normal"
	case store.RuleLoginFailed:
		return fmt.Sprintf("Failed sign-in as %q from %s", str("username"), str("ip"))
	case store.RuleCameraAdded:
		return name + " was added"
	case store.RuleCameraRemoved:
		return name + " was removed"
	case store.RuleCameraChanged:
		return name + " settings changed"
	case store.RuleRecordingStarted:
		return name + " started recording"
	case store.RuleRecordingStopped:
		return name + " stopped recording"
	case store.RuleServerStarted:
		return "Server started"
	case store.RuleServerStopping:
		return "Server shutting down"
	case store.RuleMailFailed:
		return fmt.Sprintf("Email from rule %q not sent: %s", str("rule"), str("error"))
	case store.RuleUserAction:
		what := str("action")
		if t := str("target"); t != "" {
			what += " " + t
		}
		return fmt.Sprintf("%s: %s", str("actor"), what)
	case store.RuleDiskFull:
		return "Disk full: oldest recordings deleted early"
	case store.RuleObjectClass:
		what := kind
		if what != "" {
			what = strings.ToUpper(what[:1]) + what[1:]
		}
		return fmt.Sprintf("%s seen on %s", what, name)
	}
	if name == "" {
		return ev.Type
	}
	return ev.Type + " on " + name
}

func doorLabel(kind string) string {
	switch kind {
	case store.DoorGranted:
		return "Access granted"
	case store.DoorDenied:
		return "Access denied"
	case store.DoorForced:
		return "Door forced open"
	case store.DoorHeld:
		return "Door held open"
	}
	return "Door " + kind
}

func label(kind string) string {
	switch kind {
	case "":
		return "Alarm"
	case "input":
		return "Alarm input"
	case "object":
		return "Detection"
	}
	return strings.ToUpper(kind[:1]) + strings.ReplaceAll(kind[1:], "_", " ")
}

func (e *Engine) do(ctx context.Context, a store.RuleAction, r store.Rule, cam store.Camera, ev events.Event, kind string) error {
	what := describe(ev, cam, kind)
	switch a.Type {
	case store.ActionPTZPreset:
		if e.PTZ == nil {
			return errors.New("PTZ is not available")
		}
		target := cam
		if a.CameraID == 0 && cam.ID == 0 {
			return errors.New("the event has no camera; pick one in the action")
		}
		if a.CameraID != 0 && a.CameraID != cam.ID {
			var err error
			if target, err = e.Store.Camera(ctx, a.CameraID); err != nil {
				return fmt.Errorf("camera %d: %w", a.CameraID, err)
			}
		}
		return e.PTZ.GotoPreset(ctx, target, a.Preset)
	case store.ActionRelay:
		if e.Relays == nil {
			return errors.New("camera outputs are not available")
		}
		target := cam
		if a.CameraID == 0 && cam.ID == 0 {
			return errors.New("the event has no camera; pick one in the action")
		}
		if a.CameraID != 0 && a.CameraID != cam.ID {
			var err error
			if target, err = e.Store.Camera(ctx, a.CameraID); err != nil {
				return fmt.Errorf("camera %d: %w", a.CameraID, err)
			}
		}
		return e.Relays.Pulse(ctx, target, a.Relay, a.Seconds)
	case store.ActionBookmark:
		if cam.ID == 0 {
			return errors.New("the event has no camera to bookmark")
		}
		note := a.Note
		if note == "" {
			note = what
		}
		b := store.Bookmark{CameraID: cam.ID, Start: ev.At.Add(-10 * time.Second), Note: note, By: "rule: " + r.Name}
		if err := e.Store.AddBookmark(ctx, &b); err != nil {
			return err
		}
		if e.Bus != nil {
			e.Bus.Publish(events.New("bookmark.added", cam.ID, map[string]any{"id": b.ID, "start": b.Start, "note": b.Note, "by": b.By}))
		}
		return nil
	case store.ActionEmail:
		if e.Mail == nil {
			return errors.New("email is not available")
		}
		m, err := e.Store.Mail(ctx)
		if err != nil {
			return err
		}
		if !m.Configured() {
			return errors.New("no email server is set up")
		}
		at := ev.At
		if e.Location != nil {
			at = at.In(e.Location)
		} else {
			at = at.Local()
		}
		server := e.Server
		if server == "" {
			server = "Amax VMS"
		}
		camLine := ""
		if cam.ID != 0 {
			camLine = "Camera: " + cam.Name + groupNote(cam) + "\n"
		}
		to := a.To
		if len(a.Groups) > 0 {
			groups, err := e.Store.EmailGroups(ctx)
			if err != nil {
				return err
			}
			var missing []string
			to, missing = store.Recipients(a, groups)
			if len(missing) > 0 {
				e.Log.Warn("rules: email groups not found", "rule", r.Name, "groups", missing)
			}
			if len(to) == 0 {
				return fmt.Errorf("the email groups %s no longer exist", strings.Join(missing, ", "))
			}
		}
		body := fmt.Sprintf("%s at %s.\n\nRule: %s\n%sServer: %s\n\nOpen Amax VMS to watch it live or play it back.\n",
			what, at.Format("Mon 2 Jan 2006 15:04:05 MST"), r.Name, camLine, server)
		return e.Mail(ctx, m, to, "[Amax VMS] "+what, body)
	case store.ActionHTTP:
		client := e.HTTP
		if client == nil {
			client = &http.Client{Timeout: 10 * time.Second}
		}
		req, err := http.NewRequestWithContext(ctx, a.Method, a.URL, nil)
		if err != nil {
			return err
		}
		req.Header.Set("User-Agent", "amax-vms-rules")
		res, err := client.Do(req)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
		if res.StatusCode >= 300 {
			return fmt.Errorf("the URL answered %s", res.Status)
		}
		return nil
	case store.ActionAlarm:
		return e.raise(ctx, a, r, cam, ev, what)
	case store.ActionPopup:
		target := a.CameraID
		if target == 0 {
			target = cam.ID
		}
		if target == 0 {
			return errors.New("the event has no camera to show")
		}
		if e.Bus == nil {
			return errors.New("no apps to show it on")
		}
		note := a.Note
		if note == "" {
			note = what
		}
		e.Bus.Publish(events.New(Popup, target, map[string]any{"rule_id": r.ID, "name": r.Name, "note": note}))
		return nil
	case store.ActionSound, store.ActionView:
		if e.Bus == nil {
			return errors.New("no apps to tell")
		}
		note := a.Note
		if note == "" {
			note = what
		}
		typ := Sound
		if a.Type == store.ActionView {
			typ = View
		}
		e.Bus.Publish(events.New(typ, cam.ID, map[string]any{"rule_id": r.ID, "name": r.Name, "note": note, "view": a.View}))
		return nil
	case store.ActionReboot, store.ActionPTZHome:
		target, err := e.target(ctx, a, cam)
		if err != nil {
			return err
		}
		if a.Type == store.ActionReboot {
			if e.Devices == nil {
				return errors.New("restarting cameras is not available")
			}
			return e.Devices.Reboot(ctx, target)
		}
		h, ok := e.PTZ.(Homer)
		if !ok || e.PTZ == nil {
			return errors.New("PTZ is not available")
		}
		return h.GotoHome(ctx, target)
	case store.ActionAckAlarm:
		target := a.CameraID
		if target == 0 {
			target = cam.ID
		}
		if target == 0 {
			return errors.New("the event has no camera; pick one in the action")
		}
		open, err := e.Store.Alarms(ctx, store.AlarmFilter{CameraID: target, Unacked: true, Before: time.Now().Add(time.Minute), Limit: 100})
		if err != nil {
			return err
		}
		by := "rule: " + r.Name
		for _, al := range open {
			acked, ok, err := e.Store.AckAlarm(ctx, al.ID, by, time.Now())
			if err != nil {
				return err
			}
			if ok && e.Bus != nil {
				e.Bus.Publish(events.New("alarm.acknowledged", acked.CameraID, map[string]any{"alarm_id": acked.ID, "kind": acked.Kind, "by": by, "rule_id": r.ID}))
			}
		}
		return nil
	case store.ActionChat:
		text := what
		if a.Note != "" {
			text = a.Note + ": " + what
		}
		return e.chat(ctx, a, "[Amax VMS] "+text)
	}
	return fmt.Errorf("unknown action %q", a.Type)
}

// target is the camera an action works on: its own, or the event's.
func (e *Engine) target(ctx context.Context, a store.RuleAction, cam store.Camera) (store.Camera, error) {
	if a.CameraID == 0 {
		if cam.ID == 0 {
			return cam, errors.New("the event has no camera; pick one in the action")
		}
		return cam, nil
	}
	if a.CameraID == cam.ID {
		return cam, nil
	}
	c, err := e.Store.Camera(ctx, a.CameraID)
	if err != nil {
		return c, fmt.Errorf("camera %d: %w", a.CameraID, err)
	}
	return c, nil
}

// raise records an alarm for operators to acknowledge. Like a door event,
// it is a moment: it starts and ends at once and stays until acknowledged.
func (e *Engine) raise(ctx context.Context, a store.RuleAction, r store.Rule, cam store.Camera, ev events.Event, what string) error {
	camID := a.CameraID
	if camID == 0 {
		camID = cam.ID
	}
	source := a.Note
	if source == "" {
		source = r.Name + ": " + what
	}
	if n := []rune(source); len(n) > 200 {
		source = string(n[:200])
	}
	at := ev.At
	if at.IsZero() {
		at = time.Now()
	}
	al, isNew, err := e.Store.StartAlarm(ctx, camID, AlarmKind, source, at)
	if err != nil {
		return err
	}
	if isNew {
		if err := e.Store.SetAlarmRule(ctx, al.ID, r.ID); err != nil {
			return err
		}
	}
	if isNew && e.Bus != nil {
		started := events.New("alarm.started", camID, map[string]any{"alarm_id": al.ID, "kind": AlarmKind, "source": source, "rule_id": r.ID})
		started.At = at
		e.Bus.Publish(started)
	}
	al, ended, err := e.Store.EndAlarm(ctx, camID, AlarmKind, source, at)
	if err != nil {
		return err
	}
	if ended && e.Bus != nil {
		end := events.New("alarm.ended", camID, map[string]any{"alarm_id": al.ID, "kind": AlarmKind, "source": source, "rule_id": r.ID, "started_at": al.Started})
		end.At = at
		e.Bus.Publish(end)
	}
	return nil
}

// chat posts text to a chat service's incoming webhook.
func (e *Engine) chat(ctx context.Context, a store.RuleAction, text string) error {
	var payload any
	switch a.Chat {
	case "teams":
		// Teams workflows take an Adaptive Card message.
		payload = map[string]any{"type": "message", "attachments": []any{map[string]any{
			"contentType": "application/vnd.microsoft.card.adaptive",
			"content": map[string]any{
				"$schema": "http://adaptivecards.io/schemas/adaptive-card.json",
				"type":    "AdaptiveCard", "version": "1.4",
				"body": []any{map[string]any{"type": "TextBlock", "text": text, "wrap": true}},
			},
		}}}
	case "discord":
		payload = map[string]any{"content": text}
	default: // slack, google_chat
		payload = map[string]any{"text": text}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	client := e.HTTP
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.URL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "amax-vms-rules")
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	if res.StatusCode >= 300 {
		return fmt.Errorf("the chat answered %s", res.Status)
	}
	return nil
}

func groupNote(cam store.Camera) string {
	if cam.Group == "" {
		return ""
	}
	return " (" + cam.Group + ")"
}
