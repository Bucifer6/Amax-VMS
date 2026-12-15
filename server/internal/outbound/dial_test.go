package outbound

import (
	"context"
	"errors"
	"net"
	"runtime"
	"testing"
	"time"
)

// Servers the server talks to over their own protocols (email, MQTT, a
// serial converter's TCP port) are dialled with the same refusal of
// cloud metadata services as the HTTP clients, while this computer and
// the LAN stay allowed: a mail relay or broker installed alongside is a
// usual setup (INPUT-4).
func TestDialerRefusesMetadataOnly(t *testing.T) {
	defer func(v bool) { AllowLoopback = v }(AllowLoopback)
	AllowLoopback = false
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	refuse := []string{"169.254.169.254:25", "100.100.100.200:1883", "[::ffff:169.254.169.254]:587"}
	switch runtime.GOOS {
	case "aix", "windows", "openbsd":
		// Go dials 0.0.0.0 as 127.0.0.1 there before the check sees it,
		// and this computer is allowed.
	default:
		refuse = append(refuse, "0.0.0.0:25")
	}
	for _, addr := range refuse {
		if _, err := Dialer(time.Second).DialContext(ctx, "tcp", addr); !errors.Is(err, ErrRefused) {
			t.Errorf("%s: %v", addr, err)
		}
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	conn, err := Dialer(time.Second).DialContext(ctx, "tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("this computer: %v", err)
	}
	conn.Close()
}
