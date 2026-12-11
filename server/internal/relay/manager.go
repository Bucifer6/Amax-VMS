package relay

import (
	"context"
	"crypto/tls"
	"log/slog"
	"net"
	"sync"
)

// Manager runs the server's Agent for the relay settings of the moment.
type Manager struct {
	Cert tls.Certificate
	API  *Listener
	// Local returns the other ports' local addresses; nil serves the API
	// only.
	Local func() map[string]string
	Log   *slog.Logger

	mu     sync.Mutex
	ctx    context.Context
	cancel context.CancelFunc
	agent  *Agent
}

// Start sets the context the agents run in; call it once before Apply.
func (m *Manager) Start(ctx context.Context) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ctx = ctx
}

// Apply connects to a relay, replacing any earlier one; an empty address
// disconnects.
func (m *Manager) Apply(address, joinKey string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cancel != nil {
		m.cancel()
		m.cancel, m.agent = nil, nil
	}
	if address == "" || m.ctx == nil {
		return
	}
	var local map[string]string
	if m.Local != nil {
		local = m.Local()
	}
	a := &Agent{Relay: address, JoinKey: joinKey, Cert: m.Cert, API: m.API, Local: local, Log: m.Log}
	ctx, cancel := context.WithCancel(m.ctx)
	m.agent, m.cancel = a, cancel
	go a.Run(ctx)
}

// Status reports the link; with no relay set, only the site ID.
func (m *Manager) Status() Status {
	m.mu.Lock()
	a := m.agent
	m.mu.Unlock()
	if a != nil {
		return a.Status()
	}
	st := Status{}
	if len(m.Cert.Certificate) > 0 {
		st.SiteID = SiteID(m.Cert.Certificate[0])
	}
	return st
}

// ICEServers are the STUN servers that help video go peer to peer for
// apps outside the site: the relay's, when one is set.
func ICEServers(address string) []string {
	host, err := Address(address)
	if address == "" || err != nil {
		return nil
	}
	name, _, _ := net.SplitHostPort(host)
	return []string{"stun:" + net.JoinHostPort(name, "3478")}
}
