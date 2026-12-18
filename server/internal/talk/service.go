package talk

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/media"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// ErrBusy means someone else is talking on the camera.
type ErrBusy struct{ Who string }

func (e ErrBusy) Error() string {
	return fmt.Sprintf("%s is already talking on this camera", e.Who)
}

// probeKeep is how long a camera's answer to Probe is remembered.
const probeKeep = 10 * time.Minute

// Service opens backchannels to cameras, one operator per camera.
type Service struct {
	// Dial connects to cameras; nil dials directly.
	Dial Dialer
	// Now is the clock; nil is time.Now.
	Now func() time.Time

	mu     sync.Mutex
	busy   map[int64]string
	probes map[int64]probe
}

type probe struct {
	url  string
	at   time.Time
	info Info
	err  error
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// TargetOf is where the camera's backchannel is asked for: its main
// stream's RTSP address.
func TargetOf(cam store.Camera) (Target, error) {
	st, ok := media.SelectStreams(cam)["hi"]
	if !ok || st.RTSPURL == "" {
		return Target{}, errors.New("the camera has no video stream to ask for its speaker on")
	}
	return Target{URL: st.RTSPURL, Username: cam.Username, Password: cam.Password, Fingerprint: st.TLSFingerprint}, nil
}

// Probe says whether the camera takes sound, remembering the answer for
// a while so a wall of tiles doesn't ask every camera every time.
func (s *Service) Probe(ctx context.Context, cam store.Camera) (Info, error) {
	t, err := TargetOf(cam)
	if err != nil {
		return Info{}, err
	}
	s.mu.Lock()
	p, ok := s.probes[cam.ID]
	s.mu.Unlock()
	if ok && p.url == t.URL && s.now().Sub(p.at) < probeKeep {
		return p.info, p.err
	}
	info, err := Probe(ctx, t, s.Dial)
	if ctx.Err() != nil {
		return info, err // the asker went: don't remember a cut-off answer
	}
	s.remember(cam.ID, probe{url: t.URL, at: s.now(), info: info, err: err})
	return info, err
}

func (s *Service) remember(id int64, p probe) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.probes == nil {
		s.probes = map[int64]probe{}
	}
	s.probes[id] = p
}

// Forget drops what Probe remembered about a camera.
func (s *Service) Forget(id int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.probes, id)
}

// Open opens the camera's backchannel for who. Call release once done
// with the session, which also closes it.
func (s *Service) Open(ctx context.Context, cam store.Camera, who string) (sess *Session, release func(), err error) {
	t, err := TargetOf(cam)
	if err != nil {
		return nil, nil, err
	}
	s.mu.Lock()
	if other, ok := s.busy[cam.ID]; ok {
		s.mu.Unlock()
		return nil, nil, ErrBusy{Who: other}
	}
	if s.busy == nil {
		s.busy = map[int64]string{}
	}
	s.busy[cam.ID] = who
	s.mu.Unlock()
	free := func() {
		s.mu.Lock()
		delete(s.busy, cam.ID)
		s.mu.Unlock()
	}
	sess, err = Open(ctx, t, s.Dial)
	if err != nil {
		free()
		if errors.Is(err, ErrNoSpeaker) || errors.Is(err, ErrCodec) {
			s.remember(cam.ID, probe{url: t.URL, at: s.now(), err: err})
		}
		return nil, nil, err
	}
	s.remember(cam.ID, probe{url: t.URL, at: s.now(), info: sess.Info()})
	var once sync.Once
	return sess, func() {
		once.Do(func() {
			sess.Close()
			free()
		})
	}, nil
}

// Talking says who is talking on the camera, or "".
func (s *Service) Talking(id int64) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.busy[id]
}

// Resampler turns 16-bit little-endian mono PCM at a multiple of 8 kHz
// into 8 kHz samples, averaging each group of samples (a simple low-pass
// that keeps speech clear).
type Resampler struct {
	factor int
	odd    []byte // a byte left over from the last chunk
	sum    int
	n      int
}

// NewResampler makes a resampler from rate, which must be 8000, 16000,
// 24000, 32000 or 48000.
func NewResampler(rate int) (*Resampler, error) {
	switch rate {
	case 8000, 16000, 24000, 32000, 48000:
		return &Resampler{factor: rate / 8000}, nil
	}
	return nil, fmt.Errorf("sound must be 8, 16, 24, 32 or 48 kHz, not %d Hz", rate)
}

// Push takes the next chunk of PCM bytes and returns the 8 kHz samples
// it completes.
func (r *Resampler) Push(b []byte) []int16 {
	if len(r.odd) > 0 {
		b = append(append([]byte{}, r.odd...), b...)
		r.odd = nil
	}
	if len(b)%2 == 1 {
		r.odd = []byte{b[len(b)-1]}
		b = b[:len(b)-1]
	}
	out := make([]int16, 0, len(b)/2/r.factor+1)
	for i := 0; i+1 < len(b); i += 2 {
		r.sum += int(int16(uint16(b[i]) | uint16(b[i+1])<<8))
		r.n++
		if r.n == r.factor {
			out = append(out, int16(r.sum/r.factor))
			r.sum, r.n = 0, 0
		}
	}
	return out
}
