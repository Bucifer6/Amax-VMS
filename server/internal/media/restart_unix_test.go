//go:build unix

package media

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Restart stops MediaMTX, and Run starts it again at once without
// counting it as stopping by itself.
func TestManagerRestart(t *testing.T) {
	dir := t.TempDir()
	starts := filepath.Join(dir, "starts")
	bin := filepath.Join(dir, "mediamtx")
	script := "#!/bin/sh\necho started >> '" + starts + "'\nexec sleep 30\n"
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	m, err := NewManager(Settings{DataDir: t.TempDir(), Binary: bin}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if m.Restart("before Run") {
		t.Error("restarted with nothing running")
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { m.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	count := func() int {
		b, _ := os.ReadFile(starts)
		return strings.Count(string(b), "started")
	}
	waitFor := func(n int) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for count() < n || !m.Process().Running {
			if time.Now().After(deadline) {
				t.Fatalf("started %d times, want %d; %+v", count(), n, m.Process())
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	waitFor(1)
	if !m.Restart("a recording disk stopped answering") {
		t.Fatal("Restart found nothing running")
	}
	waitFor(2)
	if p := m.Process(); p.Restarts != 0 || p.LastError != "" {
		t.Errorf("a restart on purpose counted as stopping: %+v", p)
	}
}
