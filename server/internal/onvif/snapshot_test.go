package onvif

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"testing"
)

// snapshot answers like a camera with digest authentication.
func (f *fakeCamera) snapshot(w http.ResponseWriter, r *http.Request) {
	const realm, nonce = "AXIS_ACCC8E", "abc123"
	auth := r.Header.Get("Authorization")
	if !strings.HasPrefix(auth, "Digest ") {
		w.Header().Set("WWW-Authenticate", `Digest realm="`+realm+`", nonce="`+nonce+`", qop="auth,auth-int", algorithm=MD5`)
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	p := map[string]string{}
	for _, part := range splitParams(auth[len("Digest "):]) {
		k, v, _ := strings.Cut(part, "=")
		p[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"`)
	}
	h := func(s string) string { sum := md5.Sum([]byte(s)); return hex.EncodeToString(sum[:]) }
	ha1 := h(p["username"] + ":" + realm + ":" + f.pass)
	ha2 := h(r.Method + ":" + r.URL.RequestURI())
	want := h(ha1 + ":" + nonce + ":" + p["nc"] + ":" + p["cnonce"] + ":" + p["qop"] + ":" + ha2)
	if p["uri"] != r.URL.RequestURI() || p["response"] != want || p["qop"] != "auth" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Write([]byte("JPEG for " + r.URL.Query().Get("token")))
}

func TestSnapshot(t *testing.T) {
	cam := newFakeCamera(t)
	c := NewClient(cam.srv.URL+"/onvif/device_service", "admin", "p@ss<word>")
	ctx := context.Background()
	if err := c.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	uri, err := c.SnapshotURI(ctx, "profile_2_h264")
	if err != nil {
		t.Fatal(err)
	}
	// The camera's own address is replaced by the one reached, port too.
	if want := cam.srv.URL + "/onvif/snapshot.jpg?token=profile_2_h264"; uri != want {
		t.Fatalf("uri = %q, want %q", uri, want)
	}
	b, err := c.Snapshot(ctx, uri)
	if err != nil || string(b) != "JPEG for profile_2_h264" {
		t.Fatalf("snapshot = %q, %v", b, err)
	}
	c.Password = "wrong"
	if _, err := c.Snapshot(ctx, uri); !errors.Is(err, ErrUnauthorized) {
		t.Errorf("wrong password: %v", err)
	}
}

func TestRelays(t *testing.T) {
	cam := newFakeCamera(t)
	c := NewClient(cam.srv.URL+"/onvif/device_service", "admin", "p@ss<word>")
	ctx := context.Background()
	if err := c.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	rs, err := c.RelayOutputs(ctx)
	if err != nil || len(rs) != 1 || rs[0].Token != "RelayOutput_0" || rs[0].Mode != "Bistable" || rs[0].IdleState != "open" {
		t.Fatalf("relays = %+v, %v", rs, err)
	}
	if err := c.SetRelay(ctx, "RelayOutput_0", true); err != nil {
		t.Fatal(err)
	}
	if len(cam.relayCalls) != 1 || !strings.Contains(cam.relayCalls[0], "<tds:LogicalState>active</tds:LogicalState>") || !strings.Contains(cam.relayCalls[0], "RelayOutput_0") {
		t.Errorf("calls = %v", cam.relayCalls)
	}
}
