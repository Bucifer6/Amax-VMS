package talk

import (
	"bufio"
	"context"
	"crypto/md5"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

func TestG711(t *testing.T) {
	cases := []struct {
		in   int16
		u, a byte
	}{
		{0, 0xFF, 0xD5},
		{-1, 0x7F, 0x55},
		{32767, 0x80, 0xAA},
		{-32768, 0x00, 0x2A},
		{1000, 0xCE, 0xFA},
		{-1000, 0x4E, 0x7A},
	}
	for _, c := range cases {
		if got := ulaw(c.in); got != c.u {
			t.Errorf("ulaw(%d) = %#x, want %#x", c.in, got, c.u)
		}
		if got := alaw(c.in); got != c.a {
			t.Errorf("alaw(%d) = %#x, want %#x", c.in, got, c.a)
		}
	}
}

func TestBackchannelSDP(t *testing.T) {
	sdp := "v=0\r\no=- 0 0 IN IP4 0.0.0.0\r\ns=cam\r\n" +
		"m=video 0 RTP/AVP 96\r\na=rtpmap:96 H264/90000\r\na=control:track1\r\na=recvonly\r\n" +
		"m=audio 0 RTP/AVP 0\r\na=rtpmap:0 PCMU/8000\r\na=control:track2\r\na=recvonly\r\n" +
		"m=audio 0 RTP/AVP 97 8\r\na=rtpmap:97 MPEG4-GENERIC/16000\r\na=rtpmap:8 PCMA/8000\r\na=control:track3\r\na=sendonly\r\n"
	tr, err := backchannel(sdp)
	if err != nil {
		t.Fatal(err)
	}
	if tr.control != "track3" || tr.pt != 8 || tr.codec != "PCMA" {
		t.Fatalf("got %+v", tr)
	}
	if _, err := backchannel(strings.ReplaceAll(sdp, "a=sendonly", "a=recvonly")); !errors.Is(err, ErrNoSpeaker) {
		t.Fatalf("no backchannel: %v", err)
	}
	aacOnly := "m=audio 0 RTP/AVP 97\r\na=rtpmap:97 MPEG4-GENERIC/16000\r\na=sendonly\r\n"
	if _, err := backchannel(aacOnly); !errors.Is(err, ErrCodec) {
		t.Fatalf("AAC only: %v", err)
	}
	if got := controlURL("rtsp://c/s/", "track3"); got != "rtsp://c/s/track3" {
		t.Fatal(got)
	}
	if got := controlURL("rtsp://c/s", "rtsp://c/other"); got != "rtsp://c/other" {
		t.Fatal(got)
	}
}

func TestResampler(t *testing.T) {
	r, err := NewResampler(16000)
	if err != nil {
		t.Fatal(err)
	}
	pcm := func(v ...int16) []byte {
		b := make([]byte, 2*len(v))
		for i, x := range v {
			binary.LittleEndian.PutUint16(b[2*i:], uint16(x))
		}
		return b
	}
	in := pcm(100, 300, -200, -400, 1000)
	got := r.Push(in[:3]) // a split sample
	got = append(got, r.Push(in[3:])...)
	got = append(got, r.Push(pcm(3000))...)
	want := []int16{200, -300, 2000}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if _, err := NewResampler(44100); err == nil {
		t.Fatal("44.1 kHz should be refused")
	}
}

// fakeCamera answers RTSP like a camera with a speaker, asking for HTTP
// digest sign-in, and collects the sound it is sent.
type fakeCamera struct {
	t        *testing.T
	ln       net.Listener
	sdp      string
	mu       sync.Mutex
	got      []byte
	pts      []byte
	methods  []string
	teardown chan struct{}
}

func newFakeCamera(t *testing.T, sdp string) *fakeCamera {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeCamera{t: t, ln: ln, sdp: sdp, teardown: make(chan struct{}, 4)}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(c)
		}
	}()
	return f
}

func (f *fakeCamera) url() string { return "rtsp://" + f.ln.Addr().String() + "/Streaming/101" }

func (f *fakeCamera) serve(c net.Conn) {
	defer c.Close()
	r := bufio.NewReader(c)
	const nonce = "abc123"
	for {
		b, err := r.Peek(1)
		if err != nil {
			return
		}
		if b[0] == '$' {
			var h [4]byte
			io.ReadFull(r, h[:])
			pkt := make([]byte, binary.BigEndian.Uint16(h[2:]))
			io.ReadFull(r, pkt)
			f.mu.Lock()
			f.got = append(f.got, pkt[12:]...)
			f.pts = append(f.pts, pkt[1])
			f.mu.Unlock()
			continue
		}
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		method, rest, _ := strings.Cut(strings.TrimSpace(line), " ")
		uri, _, _ := strings.Cut(rest, " ")
		hd := map[string]string{}
		for {
			l, err := r.ReadString('\n')
			if err != nil {
				return
			}
			l = strings.TrimSpace(l)
			if l == "" {
				break
			}
			k, v, _ := strings.Cut(l, ":")
			hd[strings.ToLower(k)] = strings.TrimSpace(v)
		}
		f.mu.Lock()
		f.methods = append(f.methods, method)
		f.mu.Unlock()
		reply := func(status string, extra string, body string) {
			fmt.Fprintf(c, "RTSP/1.0 %s\r\nCSeq: %s\r\n%sContent-Length: %d\r\n\r\n%s", status, hd["cseq"], extra, len(body), body)
		}
		if hd["require"] != Require {
			reply("551 Option not supported", "", "")
			continue
		}
		h := func(s string) string { sum := md5.Sum([]byte(s)); return hex.EncodeToString(sum[:]) }
		want := h(h("admin:cam:secret") + ":" + nonce + ":" + h(method+":"+uri))
		if !strings.Contains(hd["authorization"], `response="`+want+`"`) {
			reply("401 Unauthorized", `WWW-Authenticate: Digest realm="cam", nonce="`+nonce+`"`+"\r\n", "")
			continue
		}
		switch method {
		case "DESCRIBE":
			reply("200 OK", "Content-Base: "+f.url()+"/\r\nContent-Type: application/sdp\r\n", f.sdp)
		case "SETUP":
			if !strings.HasSuffix(uri, "/trackID=5") || !strings.Contains(hd["transport"], "interleaved=0-1") {
				reply("461 Unsupported transport", "", "")
				continue
			}
			reply("200 OK", "Session: 1234;timeout=60\r\nTransport: RTP/AVP/TCP;unicast;interleaved=2-3\r\n", "")
		case "PLAY":
			if hd["session"] != "1234" {
				reply("454 Session not found", "", "")
				continue
			}
			reply("200 OK", "Session: 1234\r\n", "")
			// RTCP from the camera, which the session must skip.
			c.Write([]byte{'$', 3, 0, 4, 0x81, 0xC9, 0, 1})
		case "TEARDOWN":
			reply("200 OK", "", "")
			f.teardown <- struct{}{}
			return
		default:
			reply("200 OK", "", "")
		}
	}
}

const speakerSDP = "v=0\r\ns=cam\r\n" +
	"m=video 0 RTP/AVP 96\r\na=control:trackID=1\r\na=recvonly\r\n" +
	"m=audio 0 RTP/AVP 0\r\na=control:trackID=5\r\na=rtpmap:0 PCMU/8000\r\na=sendonly\r\n"

func TestSessionSendsSound(t *testing.T) {
	cam := newFakeCamera(t, speakerSDP)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tg := Target{URL: cam.url(), Username: "admin", Password: "secret"}
	info, err := Probe(ctx, tg, nil)
	if err != nil || info.Codec != "PCMU" {
		t.Fatalf("probe: %+v %v", info, err)
	}
	s, err := Open(ctx, tg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Write(make([]int16, 100)); err != nil {
		t.Fatal(err)
	}
	if err := s.Write(make([]int16, 300)); err != nil { // 400: 2 packets, 80 left
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		cam.mu.Lock()
		n := len(cam.got)
		cam.mu.Unlock()
		if n == 2*samplesPerPacket || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	s.Close()
	select {
	case <-cam.teardown:
	case <-time.After(3 * time.Second):
		t.Fatal("no TEARDOWN")
	}
	cam.mu.Lock()
	defer cam.mu.Unlock()
	if len(cam.got) != 2*samplesPerPacket {
		t.Fatalf("camera got %d bytes of sound", len(cam.got))
	}
	for _, b := range cam.got {
		if b != 0xFF {
			t.Fatalf("silence should be 0xFF in mu-law, got %#x", b)
		}
	}
	if cam.pts[0] != 0x80 || cam.pts[1] != 0x00 {
		t.Fatalf("payload bytes %#x %#x: want the marker on the first packet only, PT 0", cam.pts[0], cam.pts[1])
	}
}

func TestProbeWithoutSpeaker(t *testing.T) {
	cam := newFakeCamera(t, strings.ReplaceAll(speakerSDP, "a=sendonly", "a=recvonly"))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := Probe(ctx, Target{URL: cam.url(), Username: "admin", Password: "secret"}, nil)
	if !errors.Is(err, ErrNoSpeaker) {
		t.Fatalf("got %v", err)
	}
	_, err = Probe(ctx, Target{URL: cam.url(), Username: "admin", Password: "wrong"}, nil)
	if err == nil || !strings.Contains(err.Error(), "user name and password") {
		t.Fatalf("wrong password: %v", err)
	}
}

func TestServiceOneTalkerPerCamera(t *testing.T) {
	cam := newFakeCamera(t, speakerSDP)
	c := store.Camera{ID: 7, Username: "admin", Password: "secret", Streams: []store.Stream{{RTSPURL: cam.url(), Width: 1920, Height: 1080, Encoding: "H264"}}}
	svc := &Service{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, release, err := svc.Open(ctx, c, "ann")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.Open(ctx, c, "bob"); !errors.As(err, &ErrBusy{}) || !strings.Contains(err.Error(), "ann") {
		t.Fatalf("second talker: %v", err)
	}
	if svc.Talking(7) != "ann" {
		t.Fatal("Talking should say ann")
	}
	release()
	release()
	if svc.Talking(7) != "" {
		t.Fatal("released")
	}
	info, err := svc.Probe(ctx, c)
	if err != nil || info.Codec != "PCMU" {
		t.Fatalf("probe after open: %+v %v", info, err)
	}
}

// Something at a camera's address that sends a line with no end is
// refused, instead of filling the server's memory.
func TestProbeEndlessLine(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		chunk := []byte(strings.Repeat("A", 64<<10))
		for range 1024 { // 64 MB, all one line
			if _, err := c.Write(chunk); err != nil {
				return
			}
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err = Probe(ctx, Target{URL: "rtsp://" + ln.Addr().String() + "/s", Username: "admin", Password: "secret"}, nil)
	if err == nil || !strings.Contains(err.Error(), "too long") {
		t.Fatalf("got %v", err)
	}
}
