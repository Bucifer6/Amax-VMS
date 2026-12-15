package accessctl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// twoN talks to a 2N IP intercom or access unit through its HTTP API
// (2N OS 2.35 and later include it with no licence). The installer makes
// an HTTP API account on the device (Services > HTTP API > Account) with
// System, Switches and Access Control "Monitoring" and "Control" rights
// and Logging "Monitoring". Each enabled switch (relay) is a door.
//
// Sources: 2N IP HTTP API manual (wiki.2n.com/hip/hapi), sections
// api/system/info, api/switch/caps, api/switch/ctrl, api/log/caps,
// api/log/subscribe and api/log/pull.
type twoN struct {
	h    *httpClient
	name string
}

// twoNError is the error a 2N device returns with "success": false.
type twoNError struct {
	Code        int    `json:"code"`
	Description string `json:"description"`
	Param       string `json:"param"`
}

func (e twoNError) Error() string {
	switch e.Code {
	case 7, 8, 9, 10:
		return fmt.Sprintf("the 2N HTTP API account lacks a right this needs (2N error %d: %s)", e.Code, e.Description)
	}
	msg := fmt.Sprintf("2N error %d: %s", e.Code, e.Description)
	if e.Param != "" {
		msg += " (" + e.Param + ")"
	}
	return msg
}

// call GETs a 2N API path and decodes its result into out.
func (t *twoN) call(ctx context.Context, path string, q url.Values, out any) error {
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	status, body, err := t.h.do(ctx, http.MethodGet, path, nil, nil, "digest")
	if err != nil {
		return err
	}
	if status == http.StatusNotFound {
		return errors.New("this does not look like a 2N device: its HTTP API answered 404; check that the HTTP API is on")
	}
	var env struct {
		Success bool            `json:"success"`
		Result  json.RawMessage `json:"result"`
		Error   *twoNError      `json:"error"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		return fmt.Errorf("the device answered %d with something other than 2N HTTP API JSON", status)
	}
	if !env.Success {
		if env.Error != nil {
			return *env.Error
		}
		return errors.New("the 2N device refused the request")
	}
	if out != nil && len(env.Result) > 0 {
		return json.Unmarshal(env.Result, out)
	}
	return nil
}

func (t *twoN) Info(ctx context.Context) (string, error) {
	var info struct {
		Variant      string `json:"variant"`
		DeviceName   string `json:"deviceName"`
		SwVersion    string `json:"swVersion"`
		SerialNumber string `json:"serialNumber"`
	}
	if err := t.call(ctx, "/api/system/info", nil, &info); err != nil {
		return "", err
	}
	parts := []string{}
	for _, p := range []string{info.Variant, info.DeviceName} {
		if p = strings.TrimSpace(p); p != "" && !slices.Contains(parts, p) {
			parts = append(parts, p)
		}
	}
	if info.SwVersion != "" {
		parts = append(parts, "firmware "+info.SwVersion)
	}
	return strings.Join(parts, ", "), nil
}

// switches lists the device's enabled switches.
func (t *twoN) switches(ctx context.Context) ([]int, error) {
	var caps struct {
		Switches []struct {
			Switch  int  `json:"switch"`
			Enabled bool `json:"enabled"`
		} `json:"switches"`
	}
	if err := t.call(ctx, "/api/switch/caps", nil, &caps); err != nil {
		return nil, err
	}
	var out []int
	for _, s := range caps.Switches {
		if s.Enabled && s.Switch > 0 {
			out = append(out, s.Switch)
		}
	}
	slices.Sort(out)
	return out, nil
}

func (t *twoN) Doors(ctx context.Context) ([]store.SystemDoor, error) {
	sw, err := t.switches(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]store.SystemDoor, 0, len(sw))
	for _, n := range sw {
		name := t.name
		if len(sw) > 1 || name == "" {
			name = strings.TrimSpace(fmt.Sprintf("%s switch %d", t.name, n))
		}
		out = append(out, store.SystemDoor{ExternalID: switchID(n), Name: name, Controlled: true})
	}
	return out, nil
}

func switchID(n int) string { return "switch" + strconv.Itoa(n) }

func (t *twoN) Open(ctx context.Context, door string) error {
	n, err := strconv.Atoi(strings.TrimPrefix(door, "switch"))
	if err != nil || !strings.HasPrefix(door, "switch") {
		return fmt.Errorf("%q is not a 2N switch", door)
	}
	return t.call(ctx, "/api/switch/ctrl", url.Values{"switch": {strconv.Itoa(n)}, "action": {"trigger"}}, nil)
}

// twoNEvents are the log events the server uses, when the device has them.
var twoNEvents = []string{
	"CardEntered", "CodeEntered", "MobKeyEntered", "FingerEntered",
	"UserAuthenticated", "UserRejected", "AccessBlocked",
	"DoorStateChanged", "DoorOpenTooLong", "UnauthorizedDoorOpen",
}

// twoNCredential names each credential event's credential.
var twoNCredential = map[string]string{
	"CardEntered": "card", "CodeEntered": "PIN code", "MobKeyEntered": "mobile key", "FingerEntered": "fingerprint",
}

type twoNEvent struct {
	ID      int64          `json:"id"`
	UTCTime int64          `json:"utcTime"`
	Event   string         `json:"event"`
	Params  map[string]any `json:"params"`
}

func (t *twoN) Events(ctx context.Context, since time.Time, emit func(Event)) error {
	var caps struct {
		Events []string `json:"events"`
	}
	if err := t.call(ctx, "/api/log/caps", nil, &caps); err != nil {
		return err
	}
	// The device refuses the whole subscription if it names an event it
	// does not have, so ask only for the ones it lists.
	var want []string
	for _, e := range twoNEvents {
		if len(caps.Events) == 0 || slices.Contains(caps.Events, e) {
			want = append(want, e)
		}
	}
	if len(want) == 0 {
		return errors.New("the 2N device reports none of the access events the server uses")
	}
	var sub struct {
		ID json.Number `json:"id"`
	}
	q := url.Values{"filter": {strings.Join(want, ",")}, "duration": {"120"}}
	// include=-N also hands over the events of the last N seconds that
	// the device still has in its log: those that happened while the
	// server was not connected.
	from, catchUp := catchUpFrom(since, time.Now())
	if catchUp {
		q.Set("include", "-"+strconv.Itoa(max(1, int(time.Since(from).Seconds())+1)))
	}
	if err := t.call(ctx, "/api/log/subscribe", q, &sub); err != nil {
		return err
	}
	id := sub.ID.String()
	defer func() {
		c, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = t.call(c, "/api/log/unsubscribe", url.Values{"id": {id}}, nil)
	}()
	door := ""
	if sw, err := t.switches(ctx); err == nil && len(sw) > 0 {
		door = switchID(sw[0])
	}
	m := &twoNMapper{door: door, sessions: map[string]string{}}
	// backlog is while the pulls hand over the log's past events: until
	// one newer than from, or a pull with none. Live events come after
	// and are all reported, whatever time the device's clock gives them.
	backlog := catchUp
	for ctx.Err() == nil {
		var res struct {
			Events []twoNEvent `json:"events"`
		}
		start := time.Now()
		if err := t.call(ctx, "/api/log/pull", url.Values{"id": {id}, "timeout": {"20"}}, &res); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		for _, e := range res.Events {
			ev, ok := m.event(e)
			if !ok {
				continue
			}
			// The catch-up starts a second early, as the log counts whole
			// seconds; what the server already has is not reported again.
			if backlog && !ev.At.After(from) {
				continue
			}
			backlog = false
			emit(ev)
		}
		if len(res.Events) == 0 {
			backlog = false
		}
		// Some firmware answers at once rather than waiting; don't spin.
		if len(res.Events) == 0 && time.Since(start) < time.Second && !sleep(ctx, time.Second) {
			return nil
		}
	}
	return nil
}

// twoNMapper turns a 2N device's log events into door events. The access
// events do not say which switch they opened, so they go to the device's
// first door.
type twoNMapper struct {
	door string
	// sessions remembers each access session's credential, so the user
	// event that follows a card says "card".
	sessions map[string]string
}

func str(p map[string]any, key string) string {
	switch v := p[key].(type) {
	case string:
		return strings.TrimSpace(v)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(v)
	}
	return ""
}

func boolParam(p map[string]any, key string) (bool, bool) {
	switch v := p[key].(type) {
	case bool:
		return v, true
	case float64:
		return v != 0, true
	case string:
		b, err := strconv.ParseBool(v)
		return b, err == nil
	}
	return false, false
}

func (m *twoNMapper) event(e twoNEvent) (Event, bool) {
	if m.door == "" {
		return Event{}, false
	}
	at := time.Now().UTC()
	if e.UTCTime > 0 {
		at = time.Unix(e.UTCTime, 0).UTC()
	}
	p := e.Params
	if p == nil {
		p = map[string]any{}
	}
	ev := Event{Door: m.door, At: at}
	session := str(p, "session")
	switch e.Event {
	case "CardEntered", "CodeEntered", "MobKeyEntered", "FingerEntered":
		cred := twoNCredential[e.Event]
		if session != "" {
			if len(m.sessions) > 100 {
				clear(m.sessions)
			}
			m.sessions[session] = cred
		}
		// A known credential is followed by UserAuthenticated or
		// UserRejected, which name the person; only an unknown one is
		// reported here.
		if valid, ok := boolParam(p, "valid"); !ok || valid {
			return Event{}, false
		}
		ev.Kind, ev.Credential = store.DoorDenied, "unknown "+cred
	case "UserAuthenticated", "UserRejected":
		ev.Kind = store.DoorGranted
		if e.Event == "UserRejected" {
			ev.Kind = store.DoorDenied
		}
		ev.Person = str(p, "name")
		ev.Credential = m.sessions[session]
		delete(m.sessions, session)
	case "AccessBlocked":
		if str(p, "state") != "in" {
			return Event{}, false
		}
		ev.Kind = store.DoorDenied
		ev.Credential = "access blocked"
	case "DoorStateChanged":
		switch s := strings.ToLower(str(p, "state")); {
		case strings.HasPrefix(s, "open"):
			ev.Kind = store.DoorOpened
		case strings.HasPrefix(s, "clos"):
			ev.Kind = store.DoorClosed
		default:
			return Event{}, false
		}
	case "DoorOpenTooLong":
		if s := strings.ToLower(str(p, "state")); s != "" && s != "in" && s != "true" && s != "1" {
			return Event{}, false
		}
		ev.Kind = store.DoorHeld
	case "UnauthorizedDoorOpen":
		if s := strings.ToLower(str(p, "state")); s != "" && s != "in" && s != "true" && s != "1" {
			return Event{}, false
		}
		ev.Kind = store.DoorForced
	default:
		return Event{}, false
	}
	return ev, true
}
