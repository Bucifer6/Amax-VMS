package store

import (
	"errors"
	"net"
	"strings"
)

// A saved password or key is only ever sent to the server it was typed
// for. Changing where it would go needs it typed again, so an admin token
// alone can't send it somewhere else (as UpdateAccessSystem does for
// access systems).

// ErrMailPasswordAgain means the email server changed without its
// password being entered again.
var ErrMailPasswordAgain = errors.New("the email server has changed, so enter its password again")

// ErrIntegrationPasswordAgain means an integration's broker changed, or
// stopped using TLS, without its password being entered again.
var ErrIntegrationPasswordAgain = badIntegration("the broker's address or TLS setting has changed, so enter its password again")

// ErrJoinKeyAgain means the relay changed without its join key being
// entered again.
var ErrJoinKeyAgain = errors.New("the relay has changed, so enter its join key again")

// endpoint writes a host and port one way, so the same server typed
// differently (in capitals, with a trailing dot, without its usual port)
// counts as the same.
func endpoint(addr, defaultPort string) string {
	addr = strings.TrimSpace(addr)
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		host, port = strings.Trim(addr, "[]"), defaultPort
	}
	return net.JoinHostPort(strings.TrimSuffix(strings.ToLower(host), "."), port)
}
