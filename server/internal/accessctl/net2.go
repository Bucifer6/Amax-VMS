package accessctl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// net2 talks to a Paxton Net2 server through the Net2 Local API (HTTPS,
// port 8443 by default). The API needs a client ID, which Paxton issues
// with its API licence to approved integrators, and a Net2 operator
// whose rights cover what the server does (doors, events, door control).
//
// Sources: Paxton "How to integrate with Net2"; the open-source Net2
// clients greboid/net2 and Prinsessen/openhab-net2-binding, which use
// POST /api/v1/authorization/tokens, GET /api/v1/doors,
// GET /api/v1/events?startDate&endDate&pageSize and
// POST /api/v1/commands/door/open {"DoorId"}.
type net2 struct {
	h        *httpClient
	clientID string

	mu      sync.Mutex
	token   string
	expires time.Time
	// names maps door names to ids, for events that name the door only.
	names map[string]string
	// every is how often to ask for events; 0 means every 3 seconds.
	every time.Duration
}

func (n *net2) signIn(ctx context.Context) (string, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.token != "" && time.Now().Before(n.expires) {
		return n.token, nil
	}
	form := url.Values{"username": {n.h.user}, "password": {n.h.pass}, "grant_type": {"password"},
		"client_id": {n.clientID}, "scope": {"offline_access"}}
	status, body, err := n.h.do(ctx, http.MethodPost, "/api/v1/authorization/tokens", []byte(form.Encode()),
		http.Header{"Content-Type": {"application/x-www-form-urlencoded"}}, "")
	if err != nil && status != http.StatusBadRequest {
		return "", err
	}
	var tok struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	_ = json.Unmarshal(body, &tok)
	if status != http.StatusOK || tok.AccessToken == "" {
		if tok.Error != "" {
			return "", fmt.Errorf("Net2 refused the sign-in: %s %s; check the operator's name and password and the API client ID", tok.Error, tok.Description)
		}
		if status == http.StatusNotFound {
			return "", errors.New("Net2 answered 404: check that the Net2 Local API is installed and on, and the port (usually 8443)")
		}
		return "", fmt.Errorf("Net2 refused the sign-in (HTTP %d); check the operator's name and password and the API client ID", status)
	}
	life := time.Duration(tok.ExpiresIn) * time.Second
	if life <= 0 {
		life = 30 * time.Minute
	}
	n.token, n.expires = tok.AccessToken, time.Now().Add(life*9/10)
	return n.token, nil
}

// call sends a request with the operator's token and decodes the answer.
func (n *net2) call(ctx context.Context, method, path string, body any, out any) error {
	for try := 0; ; try++ {
		tok, err := n.signIn(ctx)
		if err != nil {
			return err
		}
		hdr := http.Header{"Authorization": {"Bearer " + tok}, "Accept": {"application/json"}}
		var b []byte
		if body != nil {
			b, _ = json.Marshal(body)
			hdr.Set("Content-Type", "application/json")
		}
		status, res, err := n.h.do(ctx, method, path, b, hdr, "")
		if status == http.StatusUnauthorized && try == 0 {
			// The token ran out early: sign in again once.
			n.mu.Lock()
			n.token = ""
			n.mu.Unlock()
			continue
		}
		if err != nil {
			return err
		}
		if status/100 != 2 {
			return fmt.Errorf("Net2 answered HTTP %d to %s", status, strings.SplitN(path, "?", 2)[0])
		}
		if out != nil && len(res) > 0 {
			if err := json.Unmarshal(res, out); err != nil {
				return fmt.Errorf("Net2 sent an answer the server cannot read: %v", err)
			}
		}
		return nil
	}
}

func (n *net2) Info(ctx context.Context) (string, error) {
	if _, err := n.signIn(ctx); err != nil {
		return "", err
	}
	doors, err := n.Doors(ctx)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Paxton Net2, %d doors", len(doors)), nil
}

func (n *net2) Doors(ctx context.Context) ([]store.SystemDoor, error) {
	var list []struct {
		ID   json.Number `json:"id"`
		Name string      `json:"name"`
	}
	if err := n.call(ctx, http.MethodGet, "/api/v1/doors", nil, &list); err != nil {
		return nil, err
	}
	names := map[string]string{}
	out := make([]store.SystemDoor, 0, len(list))
	for _, d := range list {
		id := d.ID.String()
		if id == "" {
			continue
		}
		names[strings.ToLower(strings.TrimSpace(d.Name))] = id
		out = append(out, store.SystemDoor{ExternalID: id, Name: d.Name, Controlled: true})
	}
	n.mu.Lock()
	n.names = names
	n.mu.Unlock()
	return out, nil
}

func (n *net2) Open(ctx context.Context, door string) error {
	id, err := strconv.ParseInt(door, 10, 64)
	if err != nil {
		return fmt.Errorf("%q is not a Net2 door", door)
	}
	return n.call(ctx, http.MethodPost, "/api/v1/commands/door/open", map[string]int64{"DoorId": id}, nil)
}

// net2Event is an event as the Net2 Local API lists it.
type net2Event struct {
	ID          json.Number `json:"id"`
	EventTime   string      `json:"eventTime"`
	EventType   int         `json:"eventType"`
	Description string      `json:"eventDescription"`
	DeviceName  string      `json:"deviceName"`
	DoorID      json.Number `json:"doorId"`
	DeviceID    json.Number `json:"deviceId"`
	FirstName   string      `json:"firstName"`
	Surname     string      `json:"surname"`
	UserName    string      `json:"userName"`
}

// net2PageSize is how many events the server asks Net2 for at a time.
const net2PageSize = 500

// net2Slack is how far before the newest event the server asks Net2 for
// events again, as events can arrive late.
const net2Slack = 30 * time.Second

// Events polls Net2's event list every few seconds; Net2's live feed is
// SignalR, which needs more than plain HTTP.
//
// Each poll asks for the events from a little before the newest event yet
// seen. That point only ever moves forward, and seen remembers what was
// reported inside the window, so an event is reported once however often
// it is listed.
func (n *net2) Events(ctx context.Context, since time.Time, emit func(Event)) error {
	if n.names == nil {
		if _, err := n.Doors(ctx); err != nil {
			return err
		}
	}
	every := n.every
	if every <= 0 {
		every = 3 * time.Second
	}
	now := time.Now().UTC()
	// newest is the newest event time seen so far. With nothing to catch
	// up on, the first poll looks back a minute without reporting what it
	// finds: those events are older than the connection.
	from, catchUp := catchUpFrom(since, now)
	newest := now.Add(-time.Minute)
	if catchUp {
		newest = from
	}
	first := !catchUp
	seen := map[string]time.Time{}
	var forgotten time.Time // seen holds no event older than this
	for ctx.Err() == nil {
		now := time.Now().UTC()
		before := newest
		start := newest.Add(-net2Slack)
		q := url.Values{"startDate": {start.Format(time.RFC3339)}, "endDate": {now.Add(time.Minute).Format(time.RFC3339)},
			"pageSize": {strconv.Itoa(net2PageSize)}}
		var raw json.RawMessage
		if err := n.call(ctx, http.MethodGet, "/api/v1/events?"+q.Encode(), nil, &raw); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		list, err := net2EventList(raw)
		if err != nil {
			return err
		}
		for _, e := range list {
			key := e.ID.String()
			at := parseNet2Time(e.EventTime, now)
			if key == "" {
				key = e.EventTime + "|" + strconv.Itoa(e.EventType) + "|" + e.DeviceName
			}
			// Events from before what seen remembers could be reported a
			// second time, and events up to since were reported before.
			if _, dup := seen[key]; dup || at.Before(forgotten) || (catchUp && !at.After(from)) {
				continue
			}
			seen[key] = at
			if at.After(newest) {
				newest = at
			}
			if first {
				continue
			}
			if ev, ok := n.event(e, at); ok {
				emit(ev)
			}
		}
		first = false
		// Forget events that the next window no longer covers.
		forgotten = newest.Add(-net2Slack - time.Minute)
		for k, t := range seen {
			if t.Before(forgotten) {
				delete(seen, k)
			}
		}
		// Net2 lists at most a page of events. A full page means more may
		// be waiting, so ask again at once from the newest of them, as long
		// as that moves on.
		if len(list) >= net2PageSize && newest.After(before) {
			slog.Info("access system: Net2 listed a full page of events; asking for the rest")
			continue
		}
		if !sleep(ctx, every) {
			return nil
		}
	}
	return nil
}

func net2EventList(raw json.RawMessage) ([]net2Event, error) {
	var list []net2Event
	if err := json.Unmarshal(raw, &list); err == nil {
		return list, nil
	}
	var wrap struct {
		Events  []net2Event `json:"events"`
		Data    []net2Event `json:"data"`
		Results []net2Event `json:"results"`
		Items   []net2Event `json:"items"`
	}
	if err := json.Unmarshal(raw, &wrap); err != nil {
		return nil, errors.New("Net2 sent an event list the server cannot read")
	}
	for _, l := range [][]net2Event{wrap.Events, wrap.Data, wrap.Results, wrap.Items} {
		if len(l) > 0 {
			return l, nil
		}
	}
	return nil, nil
}

// parseNet2Time reads Net2's event time, which has no zone when it is the
// Net2 server's local time.
func parseNet2Time(s string, fallback time.Time) time.Time {
	s = strings.TrimSpace(s)
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.UTC()
	}
	for _, layout := range []string{"2006-01-02T15:04:05.9999999", "2006-01-02T15:04:05", "2006-01-02 15:04:05"} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t.UTC()
		}
	}
	return fallback
}

// net2Kind maps a Net2 event type to a door event kind. The numbers are
// the ones Net2 v7 reports; the description is the fallback.
func net2Kind(typ int, desc string) string {
	switch typ {
	case 20, 26, 33:
		return store.DoorGranted
	case 16, 17, 23, 24, 25, 27, 112:
		return store.DoorDenied
	case 28, 46:
		return store.DoorOpened
	case 47:
		return store.DoorClosed
	case 93:
		return store.DoorHeld
	}
	d := strings.ToLower(desc)
	switch {
	case strings.Contains(d, "forced"):
		return store.DoorForced
	case strings.Contains(d, "left open"), strings.Contains(d, "held open"), strings.Contains(d, "open too long"):
		return store.DoorHeld
	case strings.Contains(d, "access permitted"), strings.Contains(d, "access granted"):
		return store.DoorGranted
	case strings.Contains(d, "access denied"), strings.Contains(d, "unknown token"):
		return store.DoorDenied
	case d == "door opened":
		return store.DoorOpened
	case d == "door closed":
		return store.DoorClosed
	}
	return ""
}

func (n *net2) event(e net2Event, at time.Time) (Event, bool) {
	kind := net2Kind(e.EventType, e.Description)
	if kind == "" {
		return Event{}, false
	}
	n.mu.Lock()
	names := n.names
	n.mu.Unlock()
	door := ""
	ids := map[string]bool{}
	for _, id := range names {
		ids[id] = true
	}
	for _, c := range []string{e.DoorID.String(), e.DeviceID.String()} {
		if c != "" && ids[c] {
			door = c
			break
		}
	}
	if door == "" {
		door = names[strings.ToLower(strings.TrimSpace(e.DeviceName))]
	}
	if door == "" {
		return Event{}, false
	}
	person := strings.TrimSpace(strings.Join(strings.Fields(e.FirstName+" "+e.Surname), " "))
	if person == "" {
		person = strings.TrimSpace(e.UserName)
	}
	cred := ""
	if kind == store.DoorGranted || kind == store.DoorDenied {
		cred = strings.TrimSpace(e.Description)
	}
	return Event{Door: door, Kind: kind, Person: person, Credential: cred, At: at}, true
}
