package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/media"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// fakeMediaAPI imitates MediaMTX's API: cam1_hi brings in 4 Mbps and
// sends out 8 (two viewers), cam1_lo brings in 1 Mbps, and "guard" has
// one WebRTC session open.
func fakeMediaAPI(t *testing.T) *httptest.Server {
	start := time.Now()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, _ := r.BasicAuth(); u != "srv" || p != "pw" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		secs := time.Since(start).Seconds()
		bytes := func(mbps float64) uint64 { return uint64(mbps * 1e6 / 8 * secs) }
		switch r.URL.Path {
		case "/v3/paths/list":
			fmt.Fprintf(w, `{"items":[
				{"name":"cam1_hi","available":true,"readerCount":2,"inboundBytes":%d,"outboundBytes":%d},
				{"name":"cam1_lo","available":true,"readerCount":0,"inboundBytes":%d,"outboundBytes":0}]}`,
				bytes(4), bytes(8), bytes(1))
		case "/v3/webrtcsessions/list":
			fmt.Fprint(w, `{"items":[{"state":"read","user":"guard","path":"cam1_hi"}]}`)
		case "/v3/rtspssessions/list":
			fmt.Fprint(w, `{"items":[]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(ts.Close)
	return ts
}

func newLoadedAPI(t *testing.T, lim store.StreamLimits) *Server {
	t.Helper()
	s := newCameraAPI(t)
	if err := s.Store.SetStreamLimits(context.Background(), lim); err != nil {
		t.Fatal(err)
	}
	mon := &media.Monitor{APIURL: fakeMediaAPI(t).URL, APIUser: "srv", APIPass: "pw"}
	ctx := context.Background()
	if err := mon.Poll(ctx); err != nil {
		t.Fatal(err)
	}
	time.Sleep(700 * time.Millisecond)
	if err := mon.Poll(ctx); err != nil {
		t.Fatal(err)
	}
	s.Monitor = mon
	return s
}

func TestMonitorMeasuresLoad(t *testing.T) {
	s := newLoadedAPI(t, store.DefaultStreamLimits)
	l := s.Monitor.Load()
	near := func(got, want float64) bool { return got > want*0.8 && got < want*1.2 }
	if !near(l.InboundMbps, 5) || !near(l.OutboundMbps, 8) {
		t.Errorf("in %.2f out %.2f Mbps, want about 5 and 8", l.InboundMbps, l.OutboundMbps)
	}
	if l.Viewers != 2 || l.PerUser["guard"] != 1 {
		t.Errorf("viewers %d, per user %v", l.Viewers, l.PerUser)
	}
}

func TestAdmitPerUser(t *testing.T) {
	s := newLoadedAPI(t, store.StreamLimits{MaxStreamsPerUser: 2})
	ctx := context.Background()
	if ok, why := s.admitLive(ctx, "guard", "cam1_lo"); !ok {
		t.Fatalf("second stream refused: %s", why)
	}
	if ok, _ := s.admitLive(ctx, "guard", "cam1_lo"); ok {
		t.Error("third stream let in over a limit of 2")
	}
	if ok, why := s.admitLive(ctx, "someone", "cam1_lo"); !ok {
		t.Errorf("another user refused: %s", why)
	}
}

func TestAdmitBandwidth(t *testing.T) {
	// 8 Mbps out already. A cap of 11: another hi (+4) goes over, so it
	// is refused; lo (+1) fits; then lo keeps fitting until a fifth over.
	s := newLoadedAPI(t, store.StreamLimits{MaxOutboundMbps: 11})
	ctx := context.Background()
	if ok, _ := s.admitLive(ctx, "guard", "cam1_hi"); ok {
		t.Error("full-quality stream let in over the limit")
	}
	if ok, _ := s.admitLive(ctx, "guard", "cam1_web"); ok {
		t.Error("web stream (estimated from hi) let in over the limit")
	}
	admitted := 0
	for range 10 {
		if ok, _ := s.admitLive(ctx, "guard", "cam1_lo"); ok {
			admitted++
		}
	}
	// 8 + n×1 must stay within 13.2.
	if admitted < 4 || admitted > 5 {
		t.Errorf("%d small streams let in, want 5", admitted)
	}
}

func TestAdmitWithoutLimits(t *testing.T) {
	s := newLoadedAPI(t, store.StreamLimits{})
	for range 100 {
		if ok, why := s.admitLive(context.Background(), "guard", "cam1_hi"); !ok {
			t.Fatalf("refused without limits: %s", why)
		}
	}
}

func TestStreamingSettings(t *testing.T) {
	s := newLoadedAPI(t, store.DefaultStreamLimits)
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	res, body := do(t, ts, "PUT", "/api/v1/streaming", map[string]any{"max_outbound_mbps": 200, "max_streams_per_user": 32, "max_viewers_per_stream": 20})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("put: %d %s", res.StatusCode, body)
	}
	res, body = do(t, ts, "PUT", "/api/v1/streaming", map[string]any{"max_streams_per_user": -1})
	if res.StatusCode != http.StatusBadRequest {
		t.Errorf("negative limit: %d %s", res.StatusCode, body)
	}
	res, body = do(t, ts, "GET", "/api/v1/streaming", nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("get: %d %s", res.StatusCode, body)
	}
	var out struct {
		Limits store.StreamLimits `json:"limits"`
		Load   struct {
			Viewers     int     `json:"viewers"`
			CameraPulls int     `json:"camera_pulls"`
			Out         float64 `json:"outbound_mbps"`
		} `json:"load"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	if out.Limits.MaxStreamsPerUser != 32 || out.Limits.MaxViewersPerStream != 20 || out.Limits.MaxOutboundMbps != 200 {
		t.Errorf("limits %+v", out.Limits)
	}
	if out.Load.Viewers != 2 || out.Load.CameraPulls != 2 || out.Load.Out < 6 {
		t.Errorf("load %+v", out.Load)
	}
}
