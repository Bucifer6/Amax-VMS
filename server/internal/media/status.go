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
}

// Monitor polls MediaMTX for each stream's state and publishes an event
// when a camera goes online or offline, or recording starts or stops.
type Monitor struct {
	APIURL string // e.g. http://127.0.0.1:9997
	Bus    *events.Bus
	HTTP   *http.Client

	mu     sync.Mutex
	status map[string]PathStatus
	seeded bool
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
		Name        string     `json:"name"`
		Online      bool       `json:"online"`
		OnlineTime  *time.Time `json:"onlineTime"`
		Ready       bool       `json:"ready"` // older MediaMTX versions
		ReadyTime   *time.Time `json:"readyTime"`
		Recording   bool       `json:"recording"`
		ReaderCount uint64     `json:"readerCount"`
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
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.APIURL+"/v3/paths/list?itemsPerPage=1000", nil)
	if err != nil {
		return err
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("media API returned %d", res.StatusCode)
	}
	var list apiPathList
	if err := json.NewDecoder(res.Body).Decode(&list); err != nil {
		return err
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
		since := it.OnlineTime
		if since == nil {
			since = it.ReadyTime
		}
		next[it.Name] = PathStatus{
			Path: it.Name, CameraID: id, Role: role,
			Online: it.Online || it.Ready, Since: since,
			Recording: it.Recording, Viewers: it.ReaderCount,
		}
	}

	m.mu.Lock()
	prev, seeded := m.status, m.seeded
	m.status, m.seeded = next, true
	m.mu.Unlock()
	if !seeded || m.Bus == nil {
		return nil
	}
	for name, now := range next {
		was, known := prev[name]
		data := map[string]any{"path": name, "role": now.Role}
		if now.Online != was.Online && (known || now.Online) {
			typ := events.CameraOffline
			if now.Online {
				typ = events.CameraOnline
			}
			m.Bus.Publish(events.New(typ, now.CameraID, data))
		}
		if now.Recording != was.Recording && (known || now.Recording) {
			typ := events.RecordingStop
			if now.Recording {
				typ = events.RecordingStart
			}
			m.Bus.Publish(events.New(typ, now.CameraID, data))
		}
	}
	return nil
}
