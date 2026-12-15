package api

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/integrations"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

type fakeLinks struct{ status map[int64]integrations.Status }

func (f *fakeLinks) Reload()                               {}
func (f *fakeLinks) Status() map[int64]integrations.Status { return f.status }

// An MQTT or serial integration whose points and alarms the database
// refused to save showed only as a log line, or as an MQTT link that kept
// reconnecting (QUAL-5). It is now a System health problem that names the
// integration, until a save works again.
func TestIntegrationThatCannotSaveIsAHealthProblem(t *testing.T) {
	s := newCameraAPI(t)
	ctx := context.Background()
	panel, err := s.Store.AddIntegration(ctx, store.Integration{Type: store.IntegrationSerial, Name: "Fire panel", Enabled: true,
		Config: store.IntegrationConfig{Address: "10.0.0.40:4001", Kind: "smoke", Patterns: []store.LinePattern{{Match: "FIRE", Action: "active"}}}})
	if err != nil {
		t.Fatal(err)
	}
	lights, err := s.Store.AddIntegration(ctx, store.Integration{Type: store.IntegrationMQTT, Name: "Lights", Enabled: true,
		Config: store.IntegrationConfig{Address: "10.0.0.41:1883", Topics: []string{"site/#"}}})
	if err != nil {
		t.Fatal(err)
	}
	since := time.Now().Add(-5 * time.Minute).UTC()
	links := &fakeLinks{status: map[int64]integrations.Status{
		panel.ID:  {Connected: true, SaveError: "database is locked", SaveFailingSince: since},
		lights.ID: {Connected: false, Error: "the broker closed the link", SaveError: "disk I/O error", SaveFailingSince: since},
	}}
	s.Integrations = links
	problems := func() map[string]HealthProblem {
		t.Helper()
		ov, err := s.checkHealth(ctx, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]HealthProblem{}
		for _, p := range ov.Problems {
			out[p.Key] = p
		}
		return out
	}
	got := problems()
	for _, c := range []struct {
		id         int64
		name, says string
	}{{panel.ID, "Fire panel", "check its points at the panel"}, {lights.ID, "Lights", "The broker sends QoS 1 messages again until they are saved. QoS 0 messages are lost"}} {
		p, ok := got[fmt.Sprintf("integration.cannot_save:%d", c.id)]
		if !ok {
			t.Fatalf("no problem for %s: %v", c.name, got)
		}
		if p.Severity != SeverityCritical || p.Area != store.HealthIntegrations || p.IntegrationID != c.id || !p.began.Equal(since) ||
			p.Title != c.name+"'s points can't be saved" || !strings.Contains(p.Detail, c.says) {
			t.Errorf("%s: %+v", c.name, p)
		}
	}
	if _, ok := got[fmt.Sprintf("integration.disconnected:%d", lights.ID)]; !ok {
		t.Errorf("the MQTT link's own problem went: %v", got)
	}

	// A save that works clears it; so does turning the integration off.
	links.status[panel.ID] = integrations.Status{Connected: true}
	lights.Enabled = false
	if _, err := s.Store.UpdateIntegration(ctx, lights, false); err != nil {
		t.Fatal(err)
	}
	for key := range problems() {
		if strings.HasPrefix(key, "integration.cannot_save:") {
			t.Errorf("still raised: %s", key)
		}
	}
}
