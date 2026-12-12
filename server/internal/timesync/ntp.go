package timesync

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"sync"
	"time"
)

// ntpEpoch is 1900-01-01, where NTP timestamps count from.
var ntpEpoch = time.Date(1900, 1, 1, 0, 0, 0, 0, time.UTC)

func toNTP(t time.Time) uint64 {
	d := t.Sub(ntpEpoch)
	secs := uint64(d / time.Second)
	frac := uint64(d%time.Second) << 32 / uint64(time.Second)
	return secs<<32 | frac
}

func fromNTP(v uint64) time.Time {
	secs := time.Duration(v>>32) * time.Second
	frac := time.Duration((v & 0xffffffff) * uint64(time.Second) >> 32)
	return ntpEpoch.Add(secs + frac)
}

// NTPServer answers SNTP time requests (RFC 4330) with the server
// computer's clock, so cameras can keep their clocks on the server's.
// Each answer is the same size as the request.
type NTPServer struct {
	// Addr is the UDP address to listen on, such as ":123".
	Addr string
	// Now is the clock to serve; nil uses time.Now.
	Now func() time.Time

	mu      sync.Mutex
	conn    net.PacketConn
	answers uint64
}

// Listen opens the UDP port; Serve then answers on it.
func (s *NTPServer) Listen() error {
	c, err := net.ListenPacket("udp", s.Addr)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.conn = c
	s.mu.Unlock()
	return nil
}

// LocalAddr is the address listened on, once Listen has worked.
func (s *NTPServer) LocalAddr() net.Addr {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == nil {
		return nil
	}
	return s.conn.LocalAddr()
}

// Answers is how many requests have been answered.
func (s *NTPServer) Answers() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.answers
}

// Serve answers requests until ctx ends.
func (s *NTPServer) Serve(ctx context.Context) error {
	s.mu.Lock()
	c := s.conn
	s.mu.Unlock()
	if c == nil {
		return errors.New("call Listen first")
	}
	go func() { <-ctx.Done(); c.Close() }()
	now := s.Now
	if now == nil {
		now = time.Now
	}
	buf := make([]byte, 512)
	for {
		n, from, err := c.ReadFrom(buf)
		received := now()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			return err
		}
		resp, ok := answer(buf[:n], received, now)
		if !ok {
			continue
		}
		if ua, ok := from.(*net.UDPAddr); ok && ua.Port == 0 {
			continue
		}
		if _, err := c.WriteTo(resp, from); err == nil {
			s.mu.Lock()
			s.answers++
			s.mu.Unlock()
		}
	}
}

// answer builds the reply to one request, or false to ignore it.
func answer(req []byte, received time.Time, now func() time.Time) ([]byte, bool) {
	if len(req) < 48 {
		return nil, false
	}
	version := (req[0] >> 3) & 7
	mode := req[0] & 7
	// Only client requests (mode 3); version 1 to 4.
	if mode != 3 || version < 1 || version > 4 {
		return nil, false
	}
	resp := make([]byte, 48)
	resp[0] = version<<3 | 4 // leap indicator 0 (clock in sync), server mode
	resp[1] = 3              // stratum: below a computer that sets its own clock from the internet
	resp[2] = req[2]         // poll interval, as asked
	resp[3] = 0xec           // precision 2^-20 s, about a microsecond
	// Root delay and dispersion: small, in 16.16 seconds.
	binary.BigEndian.PutUint32(resp[4:], 0x00000200)
	binary.BigEndian.PutUint32(resp[8:], 0x00000800)
	copy(resp[12:16], "LOCL")
	binary.BigEndian.PutUint64(resp[16:], toNTP(received.Add(-time.Minute))) // reference: last set
	copy(resp[24:32], req[40:48])                                            // originate = client's transmit
	binary.BigEndian.PutUint64(resp[32:], toNTP(received))
	binary.BigEndian.PutUint64(resp[40:], toNTP(now()))
	return resp, true
}

// Query asks an NTP server at addr (host:port) for the time and returns
// its clock minus ours. It is how the server checks whether something
// already answers NTP on this computer, and how tests check NTPServer.
func Query(ctx context.Context, addr string) (time.Duration, error) {
	var d net.Dialer
	c, err := d.DialContext(ctx, "udp", addr)
	if err != nil {
		return 0, err
	}
	defer c.Close()
	deadline := time.Now().Add(2 * time.Second)
	if dl, ok := ctx.Deadline(); ok && dl.Before(deadline) {
		deadline = dl
	}
	c.SetDeadline(deadline)
	req := make([]byte, 48)
	req[0] = 4<<3 | 3
	sent := time.Now()
	binary.BigEndian.PutUint64(req[40:], toNTP(sent))
	if _, err := c.Write(req); err != nil {
		return 0, err
	}
	resp := make([]byte, 128)
	n, err := c.Read(resp)
	got := time.Now()
	if err != nil {
		return 0, err
	}
	if n < 48 || resp[0]&7 != 4 {
		return 0, errors.New("not an NTP answer")
	}
	if resp[0]>>6 == 3 || resp[1] == 0 || resp[1] >= 16 {
		return 0, errors.New("the NTP server says its own clock is not set")
	}
	if binary.BigEndian.Uint64(resp[24:]) != binary.BigEndian.Uint64(req[40:]) {
		return 0, errors.New("the NTP answer is not for our request")
	}
	t2 := fromNTP(binary.BigEndian.Uint64(resp[32:]))
	t3 := fromNTP(binary.BigEndian.Uint64(resp[40:]))
	// Offset = ((t2 - t1) + (t3 - t4)) / 2
	return (t2.Sub(sent) + t3.Sub(got)) / 2, nil
}
