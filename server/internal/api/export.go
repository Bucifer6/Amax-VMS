package api

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/media"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// MaxExport is the longest clip one export may cover.
const MaxExport = 2 * time.Hour

// exportClip streams a camera's recording between two times as an MP4 file
// (fragmented, so it streams without holding the whole clip in memory). The
// export and the file's SHA-256 go in the audit log, so a copy handed on can
// later be checked against it.
func (s *Server) exportClip(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid camera id"})
		return
	}
	q := r.URL.Query()
	start, err1 := time.Parse(time.RFC3339Nano, q.Get("start"))
	end, err2 := time.Parse(time.RFC3339Nano, q.Get("end"))
	if err1 != nil || err2 != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "start and end must be RFC 3339 times"})
		return
	}
	length := end.Sub(start)
	if length < time.Second || length > MaxExport {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("a clip must be between 1 second and %s long", MaxExport)})
		return
	}
	role := q.Get("stream")
	if role == "" {
		role = "hi"
	}
	if role != "hi" && role != "lo" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "stream must be hi or lo"})
		return
	}
	cam, ok := s.cameraOr404(w, r, id)
	if !ok {
		return
	}
	base, client, err := s.playback()
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
		return
	}

	u := base.JoinPath("get")
	u.RawQuery = url.Values{
		"path":     {media.PathName(id, role)},
		"start":    {start.UTC().Format(time.RFC3339Nano)},
		"duration": {strconv.FormatFloat(length.Seconds(), 'f', 3, 64)},
		"format":   {"fmp4"},
	}.Encode()
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, u.String(), nil)
	if err != nil {
		s.internalError(w, "export request", err)
		return
	}
	// The media server checks the user's own session, like any viewer.
	// The export is audited itself, so the check needn't record it as
	// recorded video watched too.
	user := who(r)
	s.videoAudited.mark(videoKey(user.Name, VideoPlayback, media.PathName(id, role)), time.Now())
	token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	req.SetBasicAuth(user.Name, token)
	res, err := client.Do(req)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "the recording server did not answer"})
		return
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "nothing was recorded in that time"})
		return
	}
	if res.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 512))
		s.Log.Warn("export failed", "camera", id, "status", res.StatusCode, "body", string(msg))
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": fmt.Sprintf("the recording server answered %d", res.StatusCode)})
		return
	}

	name := fmt.Sprintf("%s_%s.mp4", fileSafe(cam.Name, id), start.Local().Format("2006-01-02_15-04-05"))
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename=%q`, name))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(w, sum), res.Body)
	target := fmt.Sprintf("camera %d %s to %s (%s), %d bytes, sha256 %s",
		id, start.UTC().Format(time.RFC3339), end.UTC().Format(time.RFC3339), role, n, hex.EncodeToString(sum.Sum(nil)))
	if err != nil {
		s.audit(r, user.Name, "export.incomplete", target)
		return
	}
	s.audit(r, user.Name, "export", target)
	rec := store.Export{CameraID: id, CameraName: cam.Name, Start: start, End: end, Stream: role,
		Bytes: n, SHA256: hex.EncodeToString(sum.Sum(nil)), By: user.Name, At: time.Now()}
	if err := s.Store.AddExport(context.WithoutCancel(r.Context()), &rec); err != nil {
		s.Log.Error("cannot record export", "err", err)
	}
}

// verifyExport says whether a file with this SHA-256 was exported by this
// server, and which clip it is, so a copy handed on can be checked. Only
// exports of cameras the user may see are listed.
func (s *Server) verifyExport(w http.ResponseWriter, r *http.Request) {
	sha := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("sha256")))
	if !store.ValidSHA256(sha) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "sha256 must be 64 hexadecimal characters"})
		return
	}
	list, err := s.Store.ExportsWithHash(r.Context(), sha)
	if err != nil {
		s.internalError(w, "verify export", err)
		return
	}
	p := who(r)
	if !p.allowsAll() {
		visible, err := s.visibleSet(r.Context(), p)
		if err != nil {
			s.internalError(w, "verify export", err)
			return
		}
		if visible != nil {
			kept := list[:0]
			for _, e := range list {
				if visible[e.CameraID] {
					kept = append(kept, e)
				}
			}
			list = kept
		}
	}
	s.audit(r, "", "export.verify", fmt.Sprintf("sha256 %s: %d match(es)", sha, len(list)))
	writeJSON(w, http.StatusOK, map[string]any{"sha256": sha, "matches": list})
}

// playback returns the media server's playback address and a client that
// trusts only this server's own certificate.
func (s *Server) playback() (*url.URL, *http.Client, error) {
	if s.PlaybackURL != "" && s.PlaybackClient != nil {
		u, err := url.Parse(s.PlaybackURL)
		return u, s.PlaybackClient, err
	}
	if s.Media == nil {
		return nil, nil, errors.New("recordings are not available: the media server is not running")
	}
	set := s.Media.Settings()
	certPEM, err := os.ReadFile(set.CertFile)
	if err != nil {
		return nil, nil, err
	}
	want, err := certDER(certPEM)
	if err != nil {
		return nil, nil, err
	}
	client := &http.Client{
		Timeout: MaxExport + 10*time.Minute,
		Transport: &http.Transport{
			Proxy: nil,
			TLSClientConfig: &tls.Config{
				// The certificate is self-signed and names the server's own
				// addresses, so compare it byte for byte instead.
				InsecureSkipVerify: true,
				VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
					if len(raw) == 0 || string(raw[0]) != string(want) {
						return errors.New("unexpected media server certificate")
					}
					return nil
				},
			},
		},
	}
	return &url.URL{Scheme: "https", Host: fmt.Sprintf("127.0.0.1:%d", set.PlaybackPort)}, client, nil
}

func certDER(b []byte) ([]byte, error) {
	for {
		var block *pem.Block
		block, b = pem.Decode(b)
		if block == nil {
			return nil, errors.New("no certificate in the server's certificate file")
		}
		if block.Type == "CERTIFICATE" {
			return block.Bytes, nil
		}
	}
}

// fileSafe turns a camera name into something safe in a file name.
func fileSafe(name string, id int64) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		case r == ' ':
			b.WriteRune('-')
		}
	}
	if b.Len() == 0 {
		return fmt.Sprintf("camera-%d", id)
	}
	return b.String()
}
