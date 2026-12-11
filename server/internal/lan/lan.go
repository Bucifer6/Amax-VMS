// Package lan lets apps on the local network find Amax VMS servers. An
// app broadcasts a short question on UDP to the server's port (7443 by
// default) and each server answers with its name, port and whether it
// still needs its first-run setup. The answer is only a hint: the app
// still checks the server's certificate when it connects.
package lan

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"time"
)

// Question starts every discovery packet. Packets are padded to
// MinQuestion bytes, so an answer is never much larger than the question
// and the server can't be used to amplify traffic.
const (
	Question    = "AMAXVMS-DISCOVER/1"
	MinQuestion = 128
)

// Answer is what a server tells an app that asks.
type Answer struct {
	Service string `json:"service"` // always "amaxvms"
	Name    string `json:"name"`
	Port    int    `json:"port"`
	Version string `json:"version"`
	// SetupNeeded is true until the first account exists.
	SetupNeeded bool `json:"setup_needed"`
	// Fingerprint is the SHA-256 of the server's certificate, in hex.
	Fingerprint string `json:"fingerprint"`
}

// Responder answers discovery questions on a UDP port.
type Responder struct {
	// Addr is the UDP address to listen on, such as ":7443".
	Addr string
	// Answer builds the answer at the time of each question.
	Answer func(ctx context.Context) Answer
	Log    *slog.Logger
}

// Run answers until ctx ends. A port that can't be opened is logged; the
// server works without discovery.
func (r *Responder) Run(ctx context.Context) {
	conn, err := net.ListenPacket("udp", r.Addr)
	if err != nil {
		r.Log.Warn("apps on the network can't find this server by themselves", "err", err)
		return
	}
	go func() {
		<-ctx.Done()
		conn.Close()
	}()
	r.serve(ctx, conn)
}

func (r *Responder) serve(ctx context.Context, conn net.PacketConn) {
	buf := make([]byte, 2048)
	var last time.Time
	for {
		n, from, err := conn.ReadFrom(buf)
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		if n < MinQuestion || !bytes.HasPrefix(buf[:n], []byte(Question)) || !local(from) {
			continue
		}
		// At most 20 answers a second, whoever asks.
		if time.Since(last) < 50*time.Millisecond {
			continue
		}
		last = time.Now()
		b, err := json.Marshal(r.Answer(ctx))
		if err != nil || len(b) > 2*MinQuestion+n {
			continue
		}
		conn.WriteTo(b, from)
	}
}

// local reports whether an address is on a private, link-local or
// loopback network: apps on the internet get no answer.
func local(a net.Addr) bool {
	u, ok := a.(*net.UDPAddr)
	if !ok {
		return false
	}
	ip, ok := netip.AddrFromSlice(u.IP)
	if !ok {
		return false
	}
	ip = ip.Unmap()
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()
}
