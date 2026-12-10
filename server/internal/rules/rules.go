// Package rules runs the admin's rules: when an event matches a rule, it
// does the rule's actions, such as turning a PTZ camera to a preset or
// sending an email.
package rules

import (
	"context"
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
}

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
	Mail   Mailer
	HTTP   *http.Client
	Bus    *events.Bus
	Log    *slog.Logger
	Server string // name used in emails, such as the host name

	// Now and Location give the time schedules are checked against;
	// the defaults are time.Now and the server's zone.
	Now      func() time.Time
	Location *time.Location

	mu   sync.Mutex
	last map[[2]int64]time.Time // rule, camera -> last run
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

// Handle runs the rules that ev starts. Actions run in the background.
func (e *Engine) Handle(ctx context.Context, ev events.Event) {
	switch ev.Type {
	case store.RuleAlarmStarts, store.RuleAlarmEnds, store.RuleCameraOffline, store.RuleCameraOnline:
	default:
		return
	}
	if ev.CameraID == 0 {
		return
	}
	list, err := e.Store.Rules(ctx)
	if err != nil {
		e.Log.Error("rules: cannot load rules", "err", err)
		return
	}
	var cam store.Camera
	loaded := false
	kind, _ := ev.Data["kind"].(string)
	now := e.now()
	for _, r := range list {
		if !r.Enabled || r.When.Event != ev.Type {
			continue
		}
		if !loaded {
			if cam, err = e.Store.Camera(ctx, ev.CameraID); err != nil {
				return // removed meanwhile
			}
			loaded = true
		}
		if !r.Matches(ev.Type, cam, kind, now) || !e.due(r, cam.ID, now) {
			continue
		}
		e.wg.Add(1)
		go func() {
			defer e.wg.Done()
			e.run(context.WithoutCancel(ctx), r, cam, ev, kind)
		}()
	}
}

// due reports whether the rule may run for the camera now, and if so
// records that it did.
func (e *Engine) due(r store.Rule, camID int64, now time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.last == nil {
		e.last = map[[2]int64]time.Time{}
	}
	k := [2]int64{r.ID, camID}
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
	if name == "" {
		name = fmt.Sprintf("Camera %d", cam.ID)
	}
	switch ev.Type {
	case store.RuleAlarmStarts:
		return fmt.Sprintf("%s on %s", label(kind), name)
	case store.RuleAlarmEnds:
		return fmt.Sprintf("%s ended on %s", label(kind), name)
	case store.RuleCameraOffline:
		return name + " went offline"
	case store.RuleCameraOnline:
		return name + " is back online"
	}
	return ev.Type + " on " + name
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
	return strings.ToUpper(kind[:1]) + kind[1:]
}

func (e *Engine) do(ctx context.Context, a store.RuleAction, r store.Rule, cam store.Camera, ev events.Event, kind string) error {
	what := describe(ev, cam, kind)
	switch a.Type {
	case store.ActionPTZPreset:
		if e.PTZ == nil {
			return errors.New("PTZ is not available")
		}
		target := cam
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
		if a.CameraID != 0 && a.CameraID != cam.ID {
			var err error
			if target, err = e.Store.Camera(ctx, a.CameraID); err != nil {
				return fmt.Errorf("camera %d: %w", a.CameraID, err)
			}
		}
		return e.Relays.Pulse(ctx, target, a.Relay, a.Seconds)
	case store.ActionBookmark:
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
		body := fmt.Sprintf("%s at %s.\n\nRule: %s\nCamera: %s%s\nServer: %s\n\nOpen Amax VMS to watch it live or play it back.\n",
			what, at.Format("Mon 2 Jan 2006 15:04:05 MST"), r.Name, cam.Name, groupNote(cam), server)
		return e.Mail(ctx, m, a.To, "[Amax VMS] "+what, body)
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
	}
	return fmt.Errorf("unknown action %q", a.Type)
}

func groupNote(cam store.Camera) string {
	if cam.Group == "" {
		return ""
	}
	return " (" + cam.Group + ")"
}
