package rules

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/outbound"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// The email server can't be a cloud metadata service (INPUT-4).
func TestMailDoesNotDialMetadata(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	for _, security := range []string{"starttls", "tls"} {
		m := store.MailSettings{Host: "169.254.169.254", Port: 25, Security: security, From: "vms@example.com"}
		if err := SMTP(ctx, m, []string{"a@example.com"}, "x", "y"); !errors.Is(err, outbound.ErrRefused) {
			t.Errorf("%s: %v", security, err)
		}
	}
}
