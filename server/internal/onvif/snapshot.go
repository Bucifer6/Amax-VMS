package onvif

import (
	"context"
	"crypto/md5"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// MaxSnapshot is the largest snapshot image read from a camera.
const MaxSnapshot = 16 << 20

// SnapshotURI returns the address of a still JPEG of a profile's video,
// pointed at the host the client reached, like stream addresses.
func (c *Client) SnapshotURI(ctx context.Context, profileToken string) (string, error) {
	if c.mediaURL == "" {
		return "", fmt.Errorf("call Connect first")
	}
	var r struct {
		Body struct {
			Resp struct {
				MediaURI struct {
					URI string `xml:"Uri"`
				} `xml:"MediaUri"`
			} `xml:"GetSnapshotUriResponse"`
		} `xml:"Body"`
	}
	req := `<trt:GetSnapshotUri><trt:ProfileToken>` + xmlEscape(profileToken) + `</trt:ProfileToken></trt:GetSnapshotUri>`
	if err := c.call(ctx, c.mediaURL, true, req, &r); err != nil {
		return "", err
	}
	uri := strings.TrimSpace(r.Body.Resp.MediaURI.URI)
	u, err := url.Parse(uri)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return "", fmt.Errorf("camera gave no snapshot address")
	}
	if du, err := url.Parse(c.DeviceURL); err == nil && du.Hostname() != "" {
		port := u.Port()
		if port == "" && u.Scheme == du.Scheme {
			// Same service as the one reached, perhaps through a forwarded port.
			port = du.Port()
		}
		u.Host = du.Hostname()
		if strings.Contains(u.Host, ":") {
			u.Host = "[" + u.Host + "]"
		}
		if port != "" {
			u.Host += ":" + port
		}
	}
	u.User = nil
	return u.String(), nil
}

// Snapshot fetches a still image, answering the camera's digest or basic
// password challenge.
func (c *Client) Snapshot(ctx context.Context, uri string) ([]byte, error) {
	get := func(auth string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, uri, nil)
		if err != nil {
			return nil, err
		}
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		return c.HTTP.Do(req)
	}
	res, err := get("")
	if err != nil {
		return nil, err
	}
	if res.StatusCode == http.StatusUnauthorized {
		challenge := res.Header.Values("WWW-Authenticate")
		res.Body.Close()
		auth := ""
		for _, ch := range challenge {
			if strings.HasPrefix(strings.ToLower(ch), "digest ") {
				auth = digestAuth(ch, c.Username, c.Password, http.MethodGet, uri)
				break
			}
		}
		if auth == "" {
			req, _ := http.NewRequest(http.MethodGet, uri, nil)
			req.SetBasicAuth(c.Username, c.Password)
			auth = req.Header.Get("Authorization")
		}
		if res, err = get(auth); err != nil {
			return nil, err
		}
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden {
		return nil, ErrUnauthorized
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("snapshot: camera answered %s", res.Status)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, MaxSnapshot+1))
	if err != nil {
		return nil, err
	}
	if len(b) > MaxSnapshot {
		return nil, fmt.Errorf("snapshot is larger than %d MB", MaxSnapshot>>20)
	}
	return b, nil
}

// digestAuth answers an HTTP digest challenge (RFC 7616, MD5, qop auth).
func digestAuth(challenge, user, pass, method, uri string) string {
	p := map[string]string{}
	for _, part := range splitParams(challenge[len("Digest "):]) {
		k, v, ok := strings.Cut(part, "=")
		if ok {
			p[strings.ToLower(strings.TrimSpace(k))] = strings.Trim(strings.TrimSpace(v), `"`)
		}
	}
	path := uri
	if u, err := url.Parse(uri); err == nil {
		path = u.RequestURI()
	}
	h := func(s string) string { sum := md5.Sum([]byte(s)); return hex.EncodeToString(sum[:]) }
	ha1 := h(user + ":" + p["realm"] + ":" + pass)
	ha2 := h(method + ":" + path)
	var b [8]byte
	_, _ = rand.Read(b[:])
	cnonce := hex.EncodeToString(b[:])
	const nc = "00000001"
	qop := ""
	for _, q := range strings.Split(p["qop"], ",") {
		if strings.TrimSpace(q) == "auth" {
			qop = "auth"
		}
	}
	var resp string
	if qop != "" {
		resp = h(ha1 + ":" + p["nonce"] + ":" + nc + ":" + cnonce + ":" + qop + ":" + ha2)
	} else {
		resp = h(ha1 + ":" + p["nonce"] + ":" + ha2)
	}
	out := fmt.Sprintf(`Digest username="%s", realm="%s", nonce="%s", uri="%s", response="%s"`,
		quoteSafe(user), quoteSafe(p["realm"]), quoteSafe(p["nonce"]), quoteSafe(path), resp)
	if qop != "" {
		out += fmt.Sprintf(`, qop=%s, nc=%s, cnonce="%s"`, qop, nc, cnonce)
	}
	if o := p["opaque"]; o != "" {
		out += fmt.Sprintf(`, opaque="%s"`, quoteSafe(o))
	}
	if a := p["algorithm"]; a != "" {
		out += ", algorithm=" + quoteSafe(a)
	}
	return out
}

// splitParams splits a challenge on commas outside quotes.
func splitParams(s string) []string {
	var out []string
	var cur strings.Builder
	quoted := false
	for _, r := range s {
		switch {
		case r == '"':
			quoted = !quoted
			cur.WriteRune(r)
		case r == ',' && !quoted:
			out = append(out, cur.String())
			cur.Reset()
		default:
			cur.WriteRune(r)
		}
	}
	return append(out, cur.String())
}

func quoteSafe(s string) string { return strings.NewReplacer(`"`, "", "\r", "", "\n", "").Replace(s) }
