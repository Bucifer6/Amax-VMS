package embed

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/events"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

func TestFetch(t *testing.T) {
	files := map[string]string{}
	var sums strings.Builder
	for _, f := range Files {
		files[f] = "contents of " + f
		h := sha256.Sum256([]byte(files[f]))
		fmt.Fprintf(&sums, "%s  %s\n", hex.EncodeToString(h[:]), f)
	}
	files["SHA256SUMS"] = sums.String()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, ok := files[strings.TrimPrefix(r.URL.Path, "/m/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		io.WriteString(w, b)
	}))
	defer srv.Close()
	dir := t.TempDir()
	s := &Service{Dir: dir, Source: srv.URL + "/m", Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if err := s.fetch(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, f := range Files {
		if b, _ := os.ReadFile(filepath.Join(dir, f)); string(b) != files[f] {
			t.Errorf("%s: %q", f, b)
		}
	}
	if !s.present() || s.status.Done == 0 {
		t.Errorf("present %v, done %d", s.present(), s.status.Done)
	}
	// A damaged file is refused and not kept.
	files[TextFile] = "tampered"
	os.Remove(filepath.Join(dir, TextFile))
	if err := s.fetch(context.Background()); err == nil || !strings.Contains(err.Error(), "damaged") {
		t.Fatalf("damaged file: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, TextFile)); err == nil {
		t.Error("kept a damaged file")
	}
	if err := (&Service{}).Download(); err == nil {
		t.Error("download without ONNX Runtime")
	}
}

func TestAnnounce(t *testing.T) {
	bus := &events.Bus{}
	ch, stop := bus.Subscribe(8)
	defer stop()
	s := &Service{Bus: bus, classes: []store.Class{{ID: 3, Name: "hi-vis vest"}}}
	started := time.Now().Add(-time.Minute)
	s.announce(store.Object{ID: 9, CameraID: 2, Kind: "person", Started: started, Ended: time.Now()}, []int64{3})
	// Ones indexed long after they left start no rules.
	s.announce(store.Object{ID: 1, CameraID: 2, Kind: "person", Ended: time.Now().Add(-time.Hour)}, []int64{3})
	select {
	case ev := <-ch:
		if ev.Type != store.RuleObjectClass || ev.CameraID != 2 || ev.Data["kind"] != "hi-vis vest" || ev.Data["object_id"] != int64(9) || !ev.At.Equal(started) {
			t.Fatalf("event %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("no event")
	}
	select {
	case ev := <-ch:
		t.Fatalf("stale object announced: %+v", ev)
	case <-time.After(50 * time.Millisecond):
	}
}
