package media

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/events"
)

// PathStatus is the live state of one stream path.
type PathStatus struct {
	Path      string     `json:"path"`
	CameraID  int64      `json:"camera_id"`
	Role      string     `json:"role"`
	Online    bool       `json:"online"`
	Since     *time.Time `json:"online_since,omitempty"`
	Recording bool       `json:"recording"`
	Viewers   uint64     `json:"viewers"`
	// Audio names the stream's sound track, such as "G711" or
	// "MPEG-4 Audio"; empty when the camera sends no sound.
	Audio string `json:"audio,omitempty"`
}

// audioTrack returns the first sound track of a MediaMTX track list.
func audioTrack(tracks []string) string {
	for _, t := range tracks {
		switch t {
		case "H264", "H265", "AV1", "VP8", "VP9", "M-JPEG", "MPEG-1/2 Video", "MPEG-4 Video", "KLV", "Generic":
			continue
		}
		return t
	}
	return ""
}

// Monitor polls MediaMTX for each stream's state and publishes an event
// when a camera goes online or offline, or recording starts or stops.
//
// When MediaMTX stops answering (DownAfter polls in a row fail), every
// stream is marked offline and not recording, and one events.MediaDown
// is published instead of an event per camera; events.MediaUp follows
// when it answers again.
type Monitor struct {
	APIURL string // e.g. http://127.0.0.1:9997
	Bus    *events.Bus
	HTTP   *http.Client
	// APIUser and APIPass sign in to MediaMTX's API.
	APIUser, APIPass string

	mu     sync.Mutex
	status map[string]PathStatus
	seeded bool
	load   Load
	// bytes is each path's byte counters at the last poll, for rates.
	bytes   map[string][2]uint64
	bytesAt time.Time

	// checkedAt is the last poll MediaMTX answered.
	checkedAt time.Time
	// failures counts polls in a row that failed, since firstFail, the
	// last with lastErr.
	failures  int
	firstFail time.Time
	lastErr   string
	// down is true once DownAfter polls in a row failed. baseline is the
	// state before, which streams are compared with once MediaMTX is back
	// and has had settle to reconnect them, so cameras that come back
	// raise no events and only those that stay off do.
	down     bool
	baseline map[string]PathStatus
	settle   time.Time
	// offAt and stopAt are when a path was first seen offline, or not
	// recording, before that is announced (see OfflineHold).
	offAt, stopAt map[string]time.Time
}

// OfflineHold is how long a camera must stay offline, or stop
// recording, before it is announced. A camera back within it (a network
// blip, MediaMTX reloading a path) raises no event either way, so
// "camera offline" rules don't fire for every camera at once.
var OfflineHold = 20 * time.Second

// DownAfter is how many polls in a row must fail before MediaMTX counts
// as down: 3 polls, about 9 seconds.
const DownAfter = 3

// mediaSettle is how long cameras have to reconnect after MediaMTX comes
// back before the ones still off are announced.
var mediaSettle = 15 * time.Second

// ServerState is whether MediaMTX answers.
type ServerState struct {
	// Running is true once MediaMTX has answered and until it stops
	// answering for DownAfter polls.
	Running bool `json:"running"`
	// CheckedAt is when it last answered; zero if it never has.
	CheckedAt time.Time `json:"checked_at,omitzero"`
	// DownSince is when it stopped answering, while it doesn't.
	DownSince time.Time `json:"down_since,omitzero"`
	// Error is why the last poll failed.
	Error string `json:"error,omitempty"`
}

// State says whether MediaMTX answers.
func (m *Monitor) State() ServerState {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := ServerState{Running: m.seeded && !m.down, CheckedAt: m.checkedAt, Error: m.lastErr}
	if m.down || !m.seeded {
		st.DownSince = m.firstFail
	}
	return st
}

// PathLoad is the traffic of one stream path.
type PathLoad struct {
	// InMbps is what the camera sends (one pull, however many watch).
	InMbps float64 `json:"in_mbps"`
	// OutMbps is what goes out to viewers of it in all.
	OutMbps float64 `json:"out_mbps"`
	Viewers uint64  `json:"viewers"`
}

// Load is how busy live video is, as of the last poll.
type Load struct {
	At           time.Time           `json:"at"`
	InboundMbps  float64             `json:"inbound_mbps"`
	OutboundMbps float64             `json:"outbound_mbps"`
	Viewers      uint64              `json:"viewers"`
	Paths        map[string]PathLoad `json:"paths"`
	// PerUser counts the live streams each user watches (WebRTC and
	// RTSPS sessions; HLS has no sessions to count).
	PerUser map[string]int `json:"per_user"`
	// Seq counts polls, so callers can tell whether a poll has happened
	// since they last looked (clocks can be too coarse for that).
	Seq uint64 `json:"-"`
}

// Load returns the latest traffic figures.
func (m *Monitor) Load() Load {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.load
}

// Status returns the latest state of every known path.
func (m *Monitor) Status() []PathStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]PathStatus, 0, len(m.status))
	for _, s := range m.status {
		out = append(out, s)
	}
	return out
}

// Run polls every interval until ctx ends.
func (m *Monitor) Run(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		_ = m.Poll(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

type apiPathList struct {
	Items []struct {
		InboundBytes  uint64 `json:"inboundBytes"`
		OutboundBytes uint64 `json:"outboundBytes"`
		BytesReceived uint64 `json:"bytesReceived"` // older MediaMTX versions
		BytesSent     uint64 `json:"bytesSent"`
		Name          string `json:"name"`
		// Available says video is coming in (MediaMTX 1.13 and later).
		// "online" is not read: it stays true for a configured source
		// that can't connect, so a camera that stopped sending video
		// would never read offline.
		Available     *bool      `json:"available"`
		AvailableTime *time.Time `json:"availableTime"`
		Ready         bool       `json:"ready"` // older MediaMTX versions
		ReadyTime     *time.Time `json:"readyTime"`
		Recording     bool       `json:"recording"`
		ReaderCount   uint64     `json:"readerCount"`
		Tracks        []string   `json:"tracks"`
	} `json:"items"`
}

// Poll reads the current state once and publishes any changes.
// The first successful poll only records state, so a restart doesn't
// announce every camera as newly online.
func (m *Monitor) Poll(ctx context.Context) error {
	client := m.HTTP
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}
	var list apiPathList
	if err := m.getAll(ctx, client, "/v3/paths/list", func(raw json.RawMessage) error {
		var page apiPathList
		if err := json.Unmarshal(raw, &page.Items); err != nil {
			return err
		}
		list.Items = append(list.Items, page.Items...)
		return nil
	}); err != nil {
		if ctx.Err() == nil {
			m.failed(err)
		}
		return err
	}
	// Who watches what: WebRTC and RTSPS sessions carry the user name.
	perUser := map[string]int{}
	for _, kind := range []string{"webrtcsessions", "rtspssessions"} {
		_ = m.getAll(ctx, client, "/v3/"+kind+"/list", func(raw json.RawMessage) error {
			var page []struct {
				State string `json:"state"`
				User  string `json:"user"`
			}
			if err := json.Unmarshal(raw, &page); err != nil {
				return err
			}
			for _, it := range page {
				if it.State == "read" {
					perUser[it.User]++
				}
			}
			return nil
		})
	}

	now := time.Now()
	m.mu.Lock()
	prevBytes, prevAt := m.bytes, m.bytesAt
	m.mu.Unlock()
	secs := now.Sub(prevAt).Seconds()
	load := Load{At: now, Paths: map[string]PathLoad{}, PerUser: perUser}
	bytes := map[string][2]uint64{}
	for _, it := range list.Items {
		in, out := max(it.InboundBytes, it.BytesReceived), max(it.OutboundBytes, it.BytesSent)
		bytes[it.Name] = [2]uint64{in, out}
		pl := PathLoad{Viewers: it.ReaderCount}
		if was, ok := prevBytes[it.Name]; ok && secs > 0.5 && in >= was[0] && out >= was[1] {
			pl.InMbps = float64(in-was[0]) * 8 / secs / 1e6
			pl.OutMbps = float64(out-was[1]) * 8 / secs / 1e6
		}
		load.Paths[it.Name] = pl
		load.InboundMbps += pl.InMbps
		load.OutboundMbps += pl.OutMbps
		load.Viewers += pl.Viewers
	}

	next := map[string]PathStatus{}
	for _, it := range list.Items {
		var id int64
		var role string
		if n, _ := fmt.Sscanf(it.Name, "cam%d_%s", &id, &role); n != 2 {
			continue
		}
		if role == "web" {
			continue // pulled only while watched, so its state says nothing
		}
		online, since := it.Ready, it.ReadyTime
		if it.Available != nil {
			online, since = *it.Available, it.AvailableTime
			if since == nil {
				since = it.ReadyTime
			}
		}
		if !online {
			since = nil
		}
		next[it.Name] = PathStatus{
			Path: it.Name, CameraID: id, Role: role,
			Online: online, Since: since,
			Recording: it.Recording, Viewers: it.ReaderCount,
			Audio: audioTrack(it.Tracks),
		}
	}

	m.mu.Lock()
	prev, seeded, wasDown, downSince := m.status, m.seeded, m.down, m.firstFail
	m.status, m.seeded = next, true
	m.bytes, m.bytesAt = bytes, now
	m.checkedAt, m.failures, m.firstFail, m.lastErr, m.down = now, 0, time.Time{}, "", false
	if wasDown && seeded {
		// Back: give cameras time to reconnect, then compare with how
		// they were before MediaMTX stopped.
		m.settle = now.Add(mediaSettle)
	}
	quiet, hold := false, OfflineHold
	if !m.settle.IsZero() {
		if now.Before(m.settle) {
			quiet = true
		} else {
			// Cameras have had mediaSettle to reconnect, which is hold
			// enough: those still off are announced now.
			prev, m.baseline, m.settle, hold = m.baseline, nil, time.Time{}, 0
		}
	}
	if prevAt.IsZero() {
		load.InboundMbps, load.OutboundMbps = 0, 0 // no rate yet
	}
	load.Seq = m.load.Seq + 1
	m.load = load
	m.mu.Unlock()
	if wasDown && m.Bus != nil {
		m.Bus.Publish(events.New(events.MediaUp, 0, map[string]any{"down_since": downSince.UTC()}))
	}
	if !seeded || quiet || m.Bus == nil {
		return nil
	}
	m.mu.Lock()
	var out []events.Event
	for name, st := range next {
		was, known := prev[name]
		if e, ok := change(st, now, hold, &m.offAt, st.Online, was.Online, known, events.CameraOnline, events.CameraOffline); ok {
			out = append(out, e)
		}
		if e, ok := change(st, now, hold, &m.stopAt, st.Recording, was.Recording, known, events.RecordingStart, events.RecordingStop); ok {
			out = append(out, e)
		}
	}
	for _, held := range []map[string]time.Time{m.offAt, m.stopAt} {
		for name := range held {
			if _, ok := next[name]; !ok {
				delete(held, name) // the camera was removed
			}
		}
	}
	m.mu.Unlock()
	for _, e := range out {
		m.Bus.Publish(e)
	}
	return nil
}

// change works out the event, if any, for one state of a path (online,
// or recording): on is the state now, was at the last poll. Going off is
// held for hold in held; coming back on within it raises nothing.
func change(st PathStatus, now time.Time, hold time.Duration, held *map[string]time.Time, on, was, known bool, onType, offType string) (events.Event, bool) {
	if *held == nil {
		*held = map[string]time.Time{}
	}
	name, cam := st.Path, st.CameraID
	data := map[string]any{"path": name, "role": st.Role}
	since, holding := (*held)[name]
	switch {
	case on && holding:
		// Back before it was announced as off.
		delete(*held, name)
		return events.Event{}, false
	case on && !was:
		return events.New(onType, cam, data), true
	case !on && (was && known || holding):
		if !holding {
			since = now
			(*held)[name] = since
		}
		if now.Sub(since) < hold {
			return events.Event{}, false
		}
		delete(*held, name)
		if !since.Equal(now) {
			data["since"] = since.UTC()
		}
		return events.New(offType, cam, data), true
	}
	return events.Event{}, false
}

// failed counts a poll MediaMTX didn't answer. At DownAfter in a row,
// every stream is marked offline and not recording, without an event per
// camera, and one events.MediaDown is published.
func (m *Monitor) failed(err error) {
	now := time.Now()
	m.mu.Lock()
	if m.failures == 0 {
		m.firstFail = now
	}
	m.failures++
	m.lastErr = err.Error()
	if m.failures < DownAfter || m.down {
		m.mu.Unlock()
		return
	}
	m.down = true
	if m.settle.IsZero() {
		// Down again while settling keeps the first baseline.
		m.baseline = m.status
	}
	m.settle = time.Time{}
	off := make(map[string]PathStatus, len(m.status))
	for name, st := range m.status {
		st.Online, st.Since, st.Recording, st.Viewers = false, nil, false, 0
		off[name] = st
	}
	m.status = off
	data := map[string]any{"since": m.firstFail.UTC(), "error": m.lastErr}
	m.mu.Unlock()
	if m.Bus != nil {
		m.Bus.Publish(events.New(events.MediaDown, 0, data))
	}
}

// listPageSize is how many items a MediaMTX list answer holds.
const listPageSize = 1000

// maxPages bounds reading one list, in case an answer's page count is
// wrong.
const maxPages = 100

// getAll reads every page of a MediaMTX list and hands each page's items
// to items. Reading only the first page would leave a large site's
// cameras past it with no state and no events, and their viewers
// uncounted.
func (m *Monitor) getAll(ctx context.Context, client *http.Client, path string, items func(json.RawMessage) error) error {
	for page := 0; page < maxPages; page++ {
		var p struct {
			PageCount int             `json:"pageCount"`
			Items     json.RawMessage `json:"items"`
		}
		if err := m.get(ctx, client, fmt.Sprintf("%s?itemsPerPage=%d&page=%d", path, listPageSize, page), &p); err != nil {
			return err
		}
		if len(p.Items) > 0 {
			if err := items(p.Items); err != nil {
				return err
			}
		}
		if page+1 >= p.PageCount {
			return nil
		}
	}
	return nil
}

func (m *Monitor) get(ctx context.Context, client *http.Client, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.APIURL+path, nil)
	if err != nil {
		return err
	}
	if m.APIUser != "" {
		req.SetBasicAuth(m.APIUser, m.APIPass)
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return fmt.Errorf("media API returned %d: %w", res.StatusCode, errNoList)
	}
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("media API returned %d", res.StatusCode)
	}
	return json.NewDecoder(res.Body).Decode(out)
}
