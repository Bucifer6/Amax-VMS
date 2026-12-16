package recordings

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// goldenFile is testdata/mediamtx_golden.json, written by
// testdata/mtxgolden/make-golden.sh from MediaMTX's own code.
type goldenFile struct {
	About    string            `json:"about"`
	MediaMTX string            `json:"mediamtx"`
	Blobs    map[string][]byte `json:"blobs"`
	Cases    []goldenCase      `json:"cases"`
}

type goldenCase struct {
	Name  string            `json:"name"`
	Auth  string            `json:"auth"` // "accept", or "check": only myuser:mypass
	Dirs  []string          `json:"dirs"`
	Files map[string]string `json:"files"` // "<path>/<name>": blob key
	Req   struct {
		Method  string            `json:"method"`
		Target  string            `json:"target"`
		Headers map[string]string `json:"headers"`
	} `json:"request"`
	Res struct {
		Status  int                 `json:"status"`
		Headers map[string][]string `json:"headers"`
		Body    []byte              `json:"body"`
	} `json:"response"`
}

func loadGolden(t *testing.T) goldenFile {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "mediamtx_golden.json"))
	if err != nil {
		t.Fatal(err)
	}
	var g goldenFile
	if err := json.Unmarshal(b, &g); err != nil {
		t.Fatal(err)
	}
	if len(g.Cases) == 0 {
		t.Fatal("no golden cases")
	}
	return g
}

// goldenAuth is the auth of the golden run: "accept" lets everyone in,
// "check" only myuser:mypass, as user and password.
func goldenAuth(mode string) Authorizer {
	return func(_ context.Context, req AuthRequest) error {
		if mode == "accept" {
			return nil
		}
		if req.Credentials.User == "myuser" && req.Credentials.Pass == "mypass" {
			return nil
		}
		return errors.New("wrong user or password")
	}
}

// Headers this package sets differently on purpose (doc.go, 6 and 9).
var goldenIgnoredHeaders = []string{"Date", "Server", "Access-Control-Expose-Headers"}

func TestMediaMTXGolden(t *testing.T) {
	g := loadGolden(t)
	if g.MediaMTX != MediaMTXVersion {
		t.Fatalf("golden file is from MediaMTX %s, package follows %s: run make-golden.sh",
			g.MediaMTX, MediaMTXVersion)
	}

	for _, c := range g.Cases {
		t.Run(c.Name, func(t *testing.T) {
			root := t.TempDir()
			for _, d := range c.Dirs {
				if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(d)), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			for name, key := range c.Files {
				blob, ok := g.Blobs[key]
				if !ok {
					t.Fatalf("missing blob %s", key)
				}
				writeFile(t, filepath.Join(root, filepath.FromSlash(name)), blob)
			}

			s, err := New(Config{
				Folders:   oneRoot(root),
				Authorize: goldenAuth(c.Auth),
				Log:       quietLog(),
			})
			if err != nil {
				t.Fatal(err)
			}
			s.authDelay = func() time.Duration { return 0 }

			got := do(t, s, c.Req.Method, c.Req.Target, c.Req.Headers)

			if got.status != c.Res.Status {
				t.Errorf("status %d, MediaMTX %d", got.status, c.Res.Status)
			}
			if !bytes.Equal(got.body, c.Res.Body) {
				t.Errorf("body differs\n got: %s\nwant: %s", show(got.body), show(c.Res.Body))
			}
			if s := got.header.Get("Server"); s != "amaxvms" {
				t.Errorf("Server %q, want amaxvms", s)
			}

			want := http.Header(c.Res.Headers).Clone()
			have := got.header.Clone()
			for _, h := range goldenIgnoredHeaders {
				want.Del(h)
				have.Del(h)
			}
			if !headersEqual(have, want) {
				t.Errorf("headers differ\n got: %v\nwant: %v", have, want)
			}

			// The extra CORS header comes only with an allowed origin.
			if _, ok := c.Res.Headers["Access-Control-Allow-Origin"]; ok {
				if got.header.Get("Access-Control-Expose-Headers") != "Amax-Unavailable, Amax-Skipped" {
					t.Errorf("Access-Control-Expose-Headers %q", got.header.Get("Access-Control-Expose-Headers"))
				}
			} else if got.header.Get("Access-Control-Expose-Headers") != "" {
				t.Errorf("Access-Control-Expose-Headers without an allowed origin")
			}
		})
	}
}

func headersEqual(a, b http.Header) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if !slices.Equal(v, b[k]) {
			return false
		}
	}
	return true
}

// show prints a body as text when it is text, else its size and start.
func show(b []byte) string {
	if len(b) < 600 && !bytes.ContainsFunc(b, func(r rune) bool { return r < 0x20 && r != '\n' }) {
		return string(b)
	}
	n := min(len(b), 48)
	return strings.TrimSpace(base64.StdEncoding.EncodeToString(b[:n])) + "... (" + strconv.Itoa(len(b)) + " bytes)"
}

// TestGoldenCoversTheContract makes sure the golden file keeps the cases
// the design relies on, so a regenerated file cannot silently drop them.
func TestGoldenCoversTheContract(t *testing.T) {
	g := loadGolden(t)
	names := map[string]bool{}
	for _, c := range g.Cases {
		names[c.Name] = true
	}
	for _, want := range []string{
		"list/unfiltered", "list/filtered", "list/zones-and-microseconds", "list/mtxi",
		"list/mtxi-break", "list/gap", "list/invalid-path", "list/not-configured",
		"list/auth-no-credentials", "list/auth-wrong-password", "cors/preflight",
		"route/unknown", "get/fmp4-mtxi", "get/fmp4-no-mtxi", "get/mp4-mtxi",
		"get/fmp4-zones-and-microseconds", "get/fmp4-gap-stops", "get/invalid-format",
		"get/auth-bearer-token", "list/x-forwarded-proto",
	} {
		if !names[want] {
			t.Errorf("golden file lacks case %s", want)
		}
	}
}
