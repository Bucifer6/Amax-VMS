package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"golang.org/x/net/websocket"

	"github.com/Bucifer6/amax-vms/server/internal/store"
	"github.com/Bucifer6/amax-vms/server/internal/talk"
)

// Talker sends operators' voices to camera speakers.
type Talker interface {
	// Probe says whether the camera takes sound, and in which codec.
	Probe(ctx context.Context, cam store.Camera) (talk.Info, error)
	// Open opens the camera's speaker for who; release closes it.
	Open(ctx context.Context, cam store.Camera, who string) (TalkSession, func(), error)
	// Talking says who is talking on the camera, or "".
	Talking(id int64) string
}

// TalkSession is an open camera speaker.
type TalkSession interface {
	Info() talk.Info
	// Write plays 8 kHz samples.
	Write(samples []int16) error
	// Done is closed when the camera ends the session; Err says why.
	Done() <-chan struct{}
	Err() error
}

// ONVIFTalk is the Talker for real cameras (ONVIF audio backchannel).
type ONVIFTalk struct{ talk.Service }

func (t *ONVIFTalk) Open(ctx context.Context, cam store.Camera, who string) (TalkSession, func(), error) {
	s, release, err := t.Service.Open(ctx, cam, who)
	if err != nil {
		return nil, nil, err
	}
	return s, release, nil
}

// Talk limits: a session ends after talkMax, or once the app has sent no
// sound for talkIdle (it sends silence too while the operator is quiet).
var (
	talkMax  = 10 * time.Minute
	talkIdle = 10 * time.Second
	// talkCheck is how often an open session checks that its operator
	// may still talk on the camera: still signed in, still an operator,
	// and still allowed the camera.
	talkCheck = 2 * time.Second
)

// talkInfo answers whether operators can talk through the camera:
// {"supported": true, "codec": "PCMU", "talking": "ann"}, or
// {"supported": false, "error": "..."}.
func (s *Server) talkInfo(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	cam, ok := s.cameraOr404(w, r, id)
	if !ok {
		return
	}
	if s.Talk == nil {
		writeJSON(w, http.StatusOK, map[string]any{"supported": false, "error": "this server can't send sound to cameras"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	info, err := s.Talk.Probe(ctx, cam)
	if err != nil {
		if !errors.Is(err, talk.ErrNoSpeaker) {
			s.Log.Info("cannot ask camera about its speaker", "camera", id, "err", err)
		}
		writeJSON(w, http.StatusOK, map[string]any{"supported": false, "error": err.Error()})
		return
	}
	out := map[string]any{"supported": true, "codec": info.Codec}
	if who := s.Talk.Talking(id); who != "" {
		out["talking"] = who
	}
	writeJSON(w, http.StatusOK, out)
}

// talkLive is a WebSocket: the app sends its microphone as binary
// messages of 16-bit little-endian mono PCM at ?rate= Hz (8000 by
// default), and the server plays it on the camera's speaker. The server
// sends JSON text messages: {"state": "open", "codec": "PCMU"} once the
// camera's speaker is open, and {"state": "ended", "error": "..."}
// before it closes the socket (no error when the app ended it).
func (s *Server) talkLive(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	cam, ok := s.cameraOr404(w, r, id)
	if !ok {
		return
	}
	if s.Talk == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "this server can't send sound to cameras"})
		return
	}
	rate := 8000
	if v := r.URL.Query().Get("rate"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad rate"})
			return
		}
		rate = n
	}
	rs, err := talk.NewResampler(rate)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	p := who(r)
	ws := websocket.Server{
		// The app is not a browser: the session token, not the page's
		// origin, says who it is.
		Handshake: func(*websocket.Config, *http.Request) error { return nil },
		Handler: func(c *websocket.Conn) {
			defer c.Close()
			c.MaxPayloadBytes = 64 << 10
			s.talkSession(r, c, cam, p, rs)
		},
	}
	ws.ServeHTTP(w, r)
}

func (s *Server) talkSession(r *http.Request, c *websocket.Conn, cam store.Camera, p principal, rs *talk.Resampler) {
	user := p.Name
	ended := func(err error) {
		msg := map[string]string{"state": "ended"}
		if err != nil {
			msg["error"] = err.Error()
		}
		_ = c.SetWriteDeadline(time.Now().Add(5 * time.Second))
		_ = websocket.JSON.Send(c, msg)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	sess, release, err := s.Talk.Open(ctx, cam, user)
	cancel()
	if err != nil {
		s.Log.Info("cannot open camera speaker", "camera", cam.ID, "err", err)
		ended(err)
		return
	}
	defer release()
	start := time.Now()
	s.audit(r, user, "camera.talk", fmt.Sprintf("camera %d (%s): started", cam.ID, cam.Name))
	defer func() {
		s.audit(r, user, "camera.talk", fmt.Sprintf("camera %d (%s): ended after %d s", cam.ID, cam.Name, int(time.Since(start).Seconds())))
	}()
	_ = c.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if err := websocket.JSON.Send(c, map[string]string{"state": "open", "codec": sess.Info().Codec}); err != nil {
		return
	}
	// Read the app's sound; a camera that ends the session closes the
	// socket so the read below returns.
	go func() {
		<-sess.Done()
		_ = c.SetReadDeadline(time.Now())
	}()
	limit := start.Add(talkMax)
	checked := start
	for {
		// Ending the operator's session, disabling them, making them a
		// viewer or taking the camera from them ends their talking too,
		// as it ends their video (video_revoke.go).
		if time.Since(checked) >= talkCheck {
			checked = time.Now()
			if !s.mayStillTalk(p, cam.ID) {
				s.Log.Info("talking ended: the operator may no longer talk on the camera", "user", user, "camera", cam.ID)
				ended(errors.New("your sign-in has ended, or you may no longer talk on this camera"))
				return
			}
		}
		dl := time.Now().Add(talkIdle)
		if dl.After(limit) {
			dl = limit
		}
		_ = c.SetReadDeadline(dl)
		var msg wsFrame
		if err := frames.Receive(c, &msg); err != nil {
			switch {
			case sess.Err() != nil:
				ended(sess.Err())
			case !time.Now().Before(limit):
				ended(fmt.Errorf("talking stops after %d minutes; press Talk again to go on", int(talkMax.Minutes())))
			case isTimeout(err):
				ended(errors.New("no sound came from the app"))
			}
			return
		}
		if msg.text {
			if string(msg.data) == "stop" {
				ended(nil)
				return
			}
			continue
		}
		if err := sess.Write(rs.Push(msg.data)); err != nil {
			ended(err)
			return
		}
	}
}

// mayStillTalk says whether the session p opened a talk session with
// may still talk on the camera. When that can't be read now it says yes,
// and the next check decides.
func (s *Server) mayStillTalk(p principal, camID int64) bool {
	if p.Token == "" || s.Store == nil {
		return true // no session to end (tests)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	now, err := s.viewer(ctx, p.Token)
	if err != nil {
		return true
	}
	if now == nil || !now.Role.AtLeast(store.RoleOperator) {
		return false
	}
	if _, err := s.camera(ctx, *now, camID); errors.Is(err, errNoCamera) {
		return false
	}
	return true
}

// wsFrame is one message from the app, and whether it was text.
type wsFrame struct {
	data []byte
	text bool
}

// frames reads messages keeping their kind, which websocket.Message
// doesn't tell.
var frames = websocket.Codec{Unmarshal: func(data []byte, payloadType byte, v any) error {
	f := v.(*wsFrame)
	f.data = data
	f.text = payloadType == websocket.TextFrame
	return nil
}}

func isTimeout(err error) bool {
	var ne interface{ Timeout() bool }
	return errors.As(err, &ne) && ne.Timeout()
}
