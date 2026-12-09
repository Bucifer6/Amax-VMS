package store

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestWebhookMatches(t *testing.T) {
	w := Webhook{Events: []string{"camera.*", "security.login_failed"}}
	for typ, want := range map[string]bool{
		"camera.offline":         true,
		"camera.added":           true,
		"cameraX.added":          false,
		"security.login_failed":  true,
		"security.login_blocked": false,
		"recording.started":      false,
	} {
		if got := w.Matches(typ); got != want {
			t.Errorf("Matches(%q) = %v, want %v", typ, got, want)
		}
	}
	if !(Webhook{Events: []string{"*"}}).Matches("anything") {
		t.Error(`"*" should match everything`)
	}
}

func TestWebhookStore(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()

	for _, bad := range []struct {
		url string
		evs []string
	}{
		{"ftp://example.com/x", []string{"*"}},
		{"not a url", []string{"*"}},
		{"https://example.com/hook", nil},
		{"https://example.com/hook", []string{" ", "a,b"}},
	} {
		if _, err := s.AddWebhook(ctx, bad.url, bad.evs); !errors.Is(err, ErrBadWebhook) {
			t.Errorf("AddWebhook(%q, %v) err = %v, want ErrBadWebhook", bad.url, bad.evs, err)
		}
	}

	w, err := s.AddWebhook(ctx, " https://example.com/hook ", []string{"camera.*", "recording.started"})
	if err != nil {
		t.Fatal(err)
	}
	if len(w.Secret) != 64 || w.URL != "https://example.com/hook" || !w.Enabled {
		t.Fatalf("unexpected webhook %+v", w)
	}

	// The secret is stored encrypted, never in plain text.
	var enc string
	if err := s.db.QueryRow(`SELECT secret_enc FROM webhooks WHERE id = ?`, w.ID).Scan(&enc); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(enc, w.Secret) {
		t.Fatal("secret stored in plain text")
	}

	list, err := s.Webhooks(ctx, false)
	if err != nil || len(list) != 1 || list[0].Secret != "" {
		t.Fatalf("list without secrets = %+v, %v", list, err)
	}
	got, err := s.Webhook(ctx, w.ID, true)
	if err != nil || got.Secret != w.Secret || len(got.Events) != 2 {
		t.Fatalf("Webhook with secret = %+v, %v", got, err)
	}

	if err := s.SetWebhookEnabled(ctx, w.ID, false); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Webhook(ctx, w.ID, false); got.Enabled {
		t.Fatal("webhook still enabled")
	}
	if err := s.DeleteWebhook(ctx, w.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteWebhook(ctx, w.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete err = %v", err)
	}
	if _, err := s.Webhook(ctx, w.ID, false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get after delete err = %v", err)
	}
}
