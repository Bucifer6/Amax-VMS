// Package talk sends an operator's voice to a camera's speaker over the
// camera's ONVIF audio backchannel (ONVIF Streaming Specification,
// "Back channel connection"): an RTSP session that asks for
// "Require: www.onvif.org/ver20/backchannel", whose SDP lists the
// speaker as an audio track marked a=sendonly (the client sends). The
// server sends G.711 audio (PCMU or PCMA, 8 kHz) to it as RTP over the
// RTSP connection (interleaved), so it passes the same firewall and NAT
// as the camera's video.
package talk

import (
	"bufio"
	"context"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Require is the RTSP option that asks a camera for its backchannel.
const Require = "www.onvif.org/ver20/backchannel"

// ErrNoSpeaker means the camera offers no audio backchannel: it has no
// speaker or audio output, or it doesn't take sound over ONVIF.
var ErrNoSpeaker = errors.New("the camera does not take sound from the server (no ONVIF audio backchannel)")

// ErrCodec means the camera's speaker takes only codecs the server can't
// send (it sends G.711).
var ErrCodec = errors.New("the camera's speaker needs a sound format the server can't send (it sends G.711)")

// Info says what a camera's speaker takes.
type Info struct {
	// Codec is "PCMU" (G.711 mu-law) or "PCMA" (G.711 A-law).
	Codec string `json:"codec"`
}

// Dialer opens TCP connections to cameras.
type Dialer func(ctx context.Context, network, addr string) (net.Conn, error)

// Target is where a camera's RTSP service is.
type Target struct {
	// URL is an rtsp:// or rtsps:// address of one of the camera's
	// streams; the backchannel is asked for on it.
	URL      string
	Username string
	Password string
	// Fingerprint pins the camera's certificate (SHA-256, hex) for rtsps.
	Fingerprint string
}

// track is the backchannel track in a camera's SDP.
type track struct {
	control string
	pt      byte
	codec   string
}

// conn is one RTSP connection to a camera.
type conn struct {
	c      net.Conn
	r      *bufio.Reader
	url    string // without user and password
	t      Target
	cseq   int
	auth   string // the camera's last challenge
	sess   string
	userAg string
}

const rtspTimeout = 10 * time.Second

func dial(ctx context.Context, t Target, d Dialer) (*conn, error) {
	u, err := url.Parse(t.URL)
	if err != nil || (u.Scheme != "rtsp" && u.Scheme != "rtsps") || u.Host == "" {
		return nil, fmt.Errorf("bad camera stream address")
	}
	if u.User != nil {
		if t.Username == "" {
			t.Username = u.User.Username()
			t.Password, _ = u.User.Password()
		}
		u.User = nil
	}
	host := u.Host
	if u.Port() == "" {
		port := "554"
		if u.Scheme == "rtsps" {
			port = "322"
		}
		host = net.JoinHostPort(u.Hostname(), port)
	}
	if d == nil {
		nd := &net.Dialer{Timeout: rtspTimeout}
		d = nd.DialContext
	}
	c, err := d(ctx, "tcp", host)
	if err != nil {
		return nil, err
	}
	if u.Scheme == "rtsps" {
		pin := strings.ToLower(strings.ReplaceAll(t.Fingerprint, ":", ""))
		if pin == "" {
			c.Close()
			return nil, errors.New("the camera's RTSPS certificate is not pinned")
		}
		tc := tls.Client(c, &tls.Config{
			ServerName: u.Hostname(),
			// Cameras sign their own certificates: the pin is the check.
			InsecureSkipVerify: true,
			MinVersion:         tls.VersionTLS12,
			VerifyConnection: func(cs tls.ConnectionState) error {
				if len(cs.PeerCertificates) == 0 {
					return errors.New("the camera sent no certificate")
				}
				if fingerprint(cs.PeerCertificates[0]) != pin {
					return errors.New("the camera's certificate is not the one pinned when it was added")
				}
				return nil
			},
		})
		hctx, cancel := context.WithTimeout(ctx, rtspTimeout)
		err := tc.HandshakeContext(hctx)
		cancel()
		if err != nil {
			c.Close()
			return nil, err
		}
		c = tc
	}
	return &conn{c: c, r: bufio.NewReaderSize(c, 16<<10), url: u.String(), t: t, userAg: "Amax VMS"}, nil
}

func fingerprint(cert *x509.Certificate) string {
	sum := sha256.Sum256(cert.Raw)
	return hex.EncodeToString(sum[:])
}

// response is an RTSP answer.
type response struct {
	status int
	reason string
	header map[string][]string
	body   []byte
}

func (r *response) get(k string) string {
	if v := r.header[strings.ToLower(k)]; len(v) > 0 {
		return v[0]
	}
	return ""
}

// write sends a request without waiting for the answer.
func (c *conn) write(method, uri string, extra ...string) error {
	c.cseq++
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s RTSP/1.0\r\nCSeq: %d\r\nUser-Agent: %s\r\nRequire: %s\r\n", method, uri, c.cseq, c.userAg, Require)
	if a := c.authorization(method, uri); a != "" {
		b.WriteString("Authorization: " + a + "\r\n")
	}
	if c.sess != "" {
		b.WriteString("Session: " + c.sess + "\r\n")
	}
	for _, h := range extra {
		b.WriteString(h + "\r\n")
	}
	b.WriteString("\r\n")
	_ = c.c.SetWriteDeadline(time.Now().Add(rtspTimeout))
	_, err := io.WriteString(c.c, b.String())
	return err
}

// do sends a request and reads its answer, signing in once if asked.
func (c *conn) do(method, uri string, extra ...string) (*response, error) {
	for try := 0; ; try++ {
		if err := c.write(method, uri, extra...); err != nil {
			return nil, err
		}
		_ = c.c.SetReadDeadline(time.Now().Add(rtspTimeout))
		res, err := c.read()
		if err != nil {
			return nil, err
		}
		if res.status == 401 && try == 0 && c.t.Username != "" {
			if ch := pickChallenge(res.header["www-authenticate"]); ch != "" {
				c.auth = ch
				continue
			}
		}
		if res.status == 401 {
			return nil, errors.New("the camera turned down its user name and password")
		}
		if res.status == 551 || res.status == 451 || res.status == 461 {
			// Option not supported, parameter or transport not understood.
			return res, ErrNoSpeaker
		}
		if res.status/100 != 2 {
			return res, fmt.Errorf("the camera answered %s with %d %s", method, res.status, res.reason)
		}
		return res, nil
	}
}

// read reads the next RTSP answer, skipping interleaved data.
func (c *conn) read() (*response, error) {
	for {
		b, err := c.r.Peek(1)
		if err != nil {
			return nil, err
		}
		if b[0] == '$' {
			var h [4]byte
			if _, err := io.ReadFull(c.r, h[:]); err != nil {
				return nil, err
			}
			if _, err := c.r.Discard(int(binary.BigEndian.Uint16(h[2:]))); err != nil {
				return nil, err
			}
			continue
		}
		line, err := c.readLine()
		if err != nil {
			return nil, err
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, "RTSP/") {
			// A request from the camera (some send ANNOUNCE or
			// GET_PARAMETER) or noise: read its headers and body, drop it.
			if _, err := c.headers(); err != nil {
				return nil, err
			}
			continue
		}
		parts := strings.SplitN(line, " ", 3)
		if len(parts) < 2 {
			return nil, fmt.Errorf("bad RTSP answer %q", line)
		}
		st, err := strconv.Atoi(parts[1])
		if err != nil {
			return nil, fmt.Errorf("bad RTSP answer %q", line)
		}
		res := &response{status: st}
		if len(parts) == 3 {
			res.reason = parts[2]
		}
		hd, err := c.headers()
		if err != nil {
			return nil, err
		}
		res.header = hd.h
		res.body = hd.body
		return res, nil
	}
}

// maxRTSPLine is the longest line taken from a camera: a camera (or
// whatever answers at its address) sending a line with no end would
// otherwise fill the server's memory.
const maxRTSPLine = 16 << 10

// readLine reads one line of at most maxRTSPLine bytes.
func (c *conn) readLine() (string, error) {
	var b []byte
	for {
		frag, err := c.r.ReadSlice('\n')
		b = append(b, frag...)
		if len(b) > maxRTSPLine {
			return "", errors.New("the camera sent an RTSP line that is too long")
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return string(b), err
	}
}

type headerBlock struct {
	h    map[string][]string
	body []byte
}

func (c *conn) headers() (headerBlock, error) {
	hb := headerBlock{h: map[string][]string{}}
	for n := 0; ; n++ {
		if n > 100 {
			return hb, errors.New("too many RTSP headers")
		}
		line, err := c.readLine()
		if err != nil {
			return hb, err
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			break
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		k = strings.ToLower(strings.TrimSpace(k))
		hb.h[k] = append(hb.h[k], strings.TrimSpace(v))
	}
	if cl := hb.h["content-length"]; len(cl) > 0 {
		n, err := strconv.Atoi(cl[0])
		if err != nil || n < 0 || n > 1<<20 {
			return hb, errors.New("bad RTSP Content-Length")
		}
		hb.body = make([]byte, n)
		if _, err := io.ReadFull(c.r, hb.body); err != nil {
			return hb, err
		}
	}
	return hb, nil
}

func pickChallenge(chs []string) string {
	for _, ch := range chs {
		if strings.HasPrefix(strings.ToLower(ch), "digest ") {
			return ch
		}
	}
	for _, ch := range chs {
		if strings.HasPrefix(strings.ToLower(ch), "basic") {
			return ch
		}
	}
	return ""
}

// authorization signs a request to the camera's last challenge.
func (c *conn) authorization(method, uri string) string {
	if c.auth == "" {
		return ""
	}
	if strings.HasPrefix(strings.ToLower(c.auth), "basic") {
		return "Basic " + basic(c.t.Username, c.t.Password)
	}
	p := params(c.auth[len("Digest "):])
	h := func(s string) string { sum := md5.Sum([]byte(s)); return hex.EncodeToString(sum[:]) }
	ha1 := h(c.t.Username + ":" + p["realm"] + ":" + c.t.Password)
	ha2 := h(method + ":" + uri)
	qop := ""
	for _, q := range strings.Split(p["qop"], ",") {
		if strings.TrimSpace(q) == "auth" {
			qop = "auth"
		}
	}
	out := fmt.Sprintf(`Digest username="%s", realm="%s", nonce="%s", uri="%s"`,
		quote(c.t.Username), quote(p["realm"]), quote(p["nonce"]), quote(uri))
	if qop != "" {
		var b [8]byte
		_, _ = rand.Read(b[:])
		cnonce := hex.EncodeToString(b[:])
		nc := fmt.Sprintf("%08x", c.cseq)
		out += fmt.Sprintf(`, response="%s", qop=auth, nc=%s, cnonce="%s"`,
			h(ha1+":"+p["nonce"]+":"+nc+":"+cnonce+":auth:"+ha2), nc, cnonce)
	} else {
		out += fmt.Sprintf(`, response="%s"`, h(ha1+":"+p["nonce"]+":"+ha2))
	}
	if o := p["opaque"]; o != "" {
		out += fmt.Sprintf(`, opaque="%s"`, quote(o))
	}
	return out
}

func basic(user, pass string) string {
	return base64.StdEncoding.EncodeToString([]byte(user + ":" + pass))
}

func quote(s string) string { return strings.NewReplacer(`"`, ``, "\r", "", "\n", "").Replace(s) }

// params splits a challenge's key="value" list, allowing commas in quotes.
func params(s string) map[string]string {
	out := map[string]string{}
	var parts []string
	inQ := false
	start := 0
	for i, r := range s {
		switch {
		case r == '"':
			inQ = !inQ
		case r == ',' && !inQ:
			parts = append(parts, s[start:i])
			start = i + 1
		}
	}
	parts = append(parts, s[start:])
	for _, p := range parts {
		k, v, ok := strings.Cut(p, "=")
		if ok {
			out[strings.ToLower(strings.TrimSpace(k))] = strings.Trim(strings.TrimSpace(v), `"`)
		}
	}
	return out
}

// describe asks for the camera's SDP with the backchannel and finds the
// speaker's track in it.
func (c *conn) describe() (track, string, error) {
	res, err := c.do("DESCRIBE", c.url, "Accept: application/sdp")
	if err != nil {
		return track{}, "", err
	}
	base := c.url
	if b := res.get("Content-Base"); b != "" {
		base = b
	} else if b := res.get("Content-Location"); b != "" {
		base = b
	}
	tr, err := backchannel(string(res.body))
	if err != nil {
		return track{}, "", err
	}
	return tr, base, nil
}

// backchannel finds the audio track a client sends on: a=sendonly.
func backchannel(sdp string) (track, error) {
	var sections [][]string
	for _, line := range strings.Split(strings.ReplaceAll(sdp, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "m=") {
			sections = append(sections, nil)
		}
		if len(sections) > 0 {
			sections[len(sections)-1] = append(sections[len(sections)-1], line)
		}
	}
	found := false
	for _, sec := range sections {
		f := strings.Fields(strings.TrimPrefix(sec[0], "m="))
		if len(f) < 4 || f[0] != "audio" {
			continue
		}
		send := false
		control := ""
		names := map[string]string{}
		for _, a := range sec[1:] {
			switch {
			case a == "a=sendonly":
				send = true
			case strings.HasPrefix(a, "a=control:"):
				control = strings.TrimPrefix(a, "a=control:")
			case strings.HasPrefix(a, "a=rtpmap:"):
				pt, enc, _ := strings.Cut(strings.TrimPrefix(a, "a=rtpmap:"), " ")
				names[pt] = strings.ToUpper(enc)
			}
		}
		if !send {
			continue
		}
		found = true
		for _, pt := range f[3:] {
			n, err := strconv.Atoi(pt)
			if err != nil || n < 0 || n > 127 {
				continue
			}
			enc := names[pt]
			codec := ""
			switch {
			case strings.HasPrefix(enc, "PCMU/8000"), enc == "" && n == 0:
				codec = "PCMU"
			case strings.HasPrefix(enc, "PCMA/8000"), enc == "" && n == 8:
				codec = "PCMA"
			}
			if codec != "" {
				return track{control: control, pt: byte(n), codec: codec}, nil
			}
		}
	}
	if found {
		return track{}, ErrCodec
	}
	return track{}, ErrNoSpeaker
}

func controlURL(base, control string) string {
	switch {
	case control == "" || control == "*":
		return base
	case strings.HasPrefix(control, "rtsp://") || strings.HasPrefix(control, "rtsps://"):
		return control
	}
	if strings.HasSuffix(base, "/") {
		return base + control
	}
	return base + "/" + control
}

// Probe asks the camera whether it takes sound and in which codec.
func Probe(ctx context.Context, t Target, d Dialer) (Info, error) {
	c, err := dial(ctx, t, d)
	if err != nil {
		return Info{}, err
	}
	defer c.c.Close()
	stop := context.AfterFunc(ctx, func() { c.c.Close() })
	defer stop()
	tr, _, err := c.describe()
	if err != nil {
		return Info{}, err
	}
	return Info{Codec: tr.codec}, nil
}

// Session is an open backchannel: audio written to it plays on the
// camera's speaker.
type Session struct {
	c       *conn
	info    Info
	encode  func(int16) byte
	channel byte
	pt      byte
	ssrc    uint32
	ts      uint32
	seq     uint16
	first   bool
	pending []byte
	keep    time.Duration

	mu     sync.Mutex // guards writes to the connection
	done   chan struct{}
	closed sync.Once
	err    error
}

// samplesPerPacket is 20 ms of 8 kHz audio.
const samplesPerPacket = 160

// Open opens the camera's backchannel.
func Open(ctx context.Context, t Target, d Dialer) (*Session, error) {
	c, err := dial(ctx, t, d)
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			c.c.Close()
		}
	}()
	stop := context.AfterFunc(ctx, func() { c.c.Close() })
	defer stop()
	tr, base, err := c.describe()
	if err != nil {
		return nil, err
	}
	res, err := c.do("SETUP", controlURL(base, tr.control), "Transport: RTP/AVP/TCP;unicast;interleaved=0-1")
	if err != nil {
		return nil, err
	}
	sess, opts, _ := strings.Cut(res.get("Session"), ";")
	c.sess = strings.TrimSpace(sess)
	keep := 25 * time.Second
	if _, v, ok := strings.Cut(opts, "timeout="); ok {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n >= 4 && n < 3600 {
			keep = time.Duration(n) * time.Second / 2
		}
	}
	channel := byte(0)
	for _, part := range strings.Split(res.get("Transport"), ";") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(part), "interleaved="); ok {
			first, _, _ := strings.Cut(v, "-")
			if n, err := strconv.Atoi(first); err == nil && n >= 0 && n < 256 {
				channel = byte(n)
			}
		}
	}
	if _, err := c.do("PLAY", base, "Range: npt=0.000-"); err != nil {
		return nil, err
	}
	var id [4]byte
	_, _ = rand.Read(id[:])
	s := &Session{
		c: c, info: Info{Codec: tr.codec}, encode: encoder(tr.codec), channel: channel, pt: tr.pt,
		ssrc: binary.BigEndian.Uint32(id[:]), seq: uint16(id[0]) << 8, first: true, keep: keep,
		done: make(chan struct{}),
	}
	_ = c.c.SetReadDeadline(time.Time{})
	go s.drain()
	go s.keepAlive()
	ok = true
	return s, nil
}

// Info says which codec the session sends.
func (s *Session) Info() Info { return s.info }

// Done is closed when the session ends, from either side.
func (s *Session) Done() <-chan struct{} { return s.done }

// Err says why the session ended, once Done is closed.
func (s *Session) Err() error {
	select {
	case <-s.done:
		return s.err
	default:
		return nil
	}
}

func (s *Session) end(err error) {
	s.closed.Do(func() {
		s.err = err
		close(s.done)
		s.c.c.Close()
	})
}

// drain reads what the camera sends (RTCP, keep-alive answers) so its
// buffers never fill, and notices when the connection goes.
func (s *Session) drain() {
	for {
		if _, err := s.c.read(); err != nil {
			s.end(fmt.Errorf("the camera closed the sound connection: %w", err))
			return
		}
	}
}

func (s *Session) keepAlive() {
	t := time.NewTicker(s.keep)
	defer t.Stop()
	for {
		select {
		case <-s.done:
			return
		case <-t.C:
			s.mu.Lock()
			err := s.c.write("GET_PARAMETER", s.c.url)
			s.mu.Unlock()
			if err != nil {
				s.end(err)
				return
			}
		}
	}
}

// Write plays 8 kHz mono samples on the camera's speaker. It sends whole
// 20 ms packets, keeping any part packet for the next call.
func (s *Session) Write(samples []int16) error {
	if err := s.Err(); err != nil {
		return err
	}
	for _, v := range samples {
		s.pending = append(s.pending, s.encode(v))
	}
	for len(s.pending) >= samplesPerPacket {
		if err := s.send(s.pending[:samplesPerPacket]); err != nil {
			s.end(err)
			return err
		}
		s.pending = s.pending[samplesPerPacket:]
	}
	if len(s.pending) == 0 {
		s.pending = nil
	}
	return nil
}

func (s *Session) send(payload []byte) error {
	pkt := make([]byte, 4+12+len(payload))
	pkt[0] = '$'
	pkt[1] = s.channel
	binary.BigEndian.PutUint16(pkt[2:], uint16(12+len(payload)))
	h := pkt[4:]
	h[0] = 0x80
	h[1] = s.pt & 0x7F
	if s.first {
		h[1] |= 0x80 // marker: the start of a talkspurt
		s.first = false
	}
	binary.BigEndian.PutUint16(h[2:], s.seq)
	binary.BigEndian.PutUint32(h[4:], s.ts)
	binary.BigEndian.PutUint32(h[8:], s.ssrc)
	copy(h[12:], payload)
	s.seq++
	s.ts += uint32(len(payload))
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.c.c.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_, err := s.c.c.Write(pkt)
	return err
}

// Close ends the session, telling the camera.
func (s *Session) Close() error {
	select {
	case <-s.done:
		return nil
	default:
	}
	s.mu.Lock()
	_ = s.c.write("TEARDOWN", s.c.url)
	s.mu.Unlock()
	s.end(nil)
	return nil
}
