package store

import (
	"context"
	"testing"
	"time"
)

func TestRelayOffs(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	if got, err := s.RelayOffs(ctx); err != nil || len(got) != 0 {
		t.Fatalf("none yet: %v %v", got, err)
	}
	at := time.Now().UTC().Truncate(time.Millisecond)
	if err := s.SetRelayOffs(ctx, []RelayOff{{CameraID: 3, Token: "gate", At: at}}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.RelayOffs(ctx); len(got) != 1 || got[0].Token != "gate" || !got[0].At.Equal(at) {
		t.Errorf("saved: %v", got)
	}
	s.SetRelayOffs(ctx, nil)
	if got, _ := s.RelayOffs(ctx); len(got) != 0 {
		t.Errorf("cleared: %v", got)
	}
}
