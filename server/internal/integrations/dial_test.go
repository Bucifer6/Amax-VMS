package integrations

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/outbound"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// An MQTT broker or serial converter address can't be a cloud metadata
// service (INPUT-4).
func TestIntegrationsDoNotDialMetadata(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cfg := store.IntegrationConfig{Address: "169.254.169.254:1883"}
	if _, err := mqttDial(ctx, cfg, "", false); !errors.Is(err, outbound.ErrRefused) {
		t.Errorf("MQTT: %v", err)
	}
	cfg.TLS = true
	if _, err := mqttDial(ctx, cfg, "", false); !errors.Is(err, outbound.ErrRefused) {
		t.Errorf("MQTT over TLS: %v", err)
	}
	in := store.Integration{Type: store.IntegrationSerial, Config: store.IntegrationConfig{Address: "169.254.169.254:4001"}}
	if err := runSerial(ctx, in, func(Update) {}, func(string) {}, func() {}); !errors.Is(err, outbound.ErrRefused) {
		t.Errorf("serial: %v", err)
	}
}
