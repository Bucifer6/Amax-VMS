package relay

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/tlsutil"
)

// enrolSetup starts a relay with a join key, approved-sites list and admin
// page, and an agent with no join key.
func enrolSetup(t *testing.T, code string) (*Relay, *httptest.Server, *Agent, string) {
	t.Helper()
	sites, err := LoadSites(filepath.Join(t.TempDir(), "sites.json"))
	if err != nil {
		t.Fatal(err)
	}
	rel := &Relay{JoinKey: "the join key", AdminKey: "the admin key 123", Sites: sites, Wait: 2 * time.Second, Ping: 50 * time.Millisecond}
	ts := httptest.NewUnstartedServer(rel.Handler())
	ts.TLS = &tls.Config{ClientAuth: tls.RequestClientCert}
	ts.StartTLS()
	t.Cleanup(ts.Close)
	roots := x509.NewCertPool()
	roots.AddCert(ts.Certificate())
	cert, _, err := tlsutil.EnsureCertificate(t.TempDir(), []string{"localhost"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	a := &Agent{Relay: ts.URL, EnrolCode: code, Name: "Office server", Cert: cert, API: NewListener(), Pool: 2, RootCAs: roots, PendingRetry: 50 * time.Millisecond}
	go a.Run(ctx)
	return rel, ts, a, SiteID(cert.Certificate[0])
}

func adminDo(t *testing.T, ts *httptest.Server, key, method, path string, body any) *http.Response {
	t.Helper()
	var b []byte
	if body != nil {
		b, _ = json.Marshal(body)
	}
	req, _ := http.NewRequest(method, ts.URL+path, bytes.NewReader(b))
	req.Header.Set("Authorization", "Bearer "+key)
	res, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { res.Body.Close() })
	return res
}

func TestServerWaitsForApprovalThenJoins(t *testing.T) {
	rel, ts, a, site := enrolSetup(t, "")
	waitFor(t, func() bool { return a.Status().Pending })
	st := a.Status()
	if st.Match != MatchCode(site) || st.Waiting != 0 || !strings.Contains(st.Error, "approve") {
		t.Fatalf("status = %+v", st)
	}

	// The admin page needs the admin key.
	if res := adminDo(t, ts, "wrong", "GET", "/admin/api/sites", nil); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong key: %d", res.StatusCode)
	}
	res := adminDo(t, ts, "the admin key 123", "GET", "/admin/api/sites", nil)
	var list SiteList
	json.NewDecoder(res.Body).Decode(&list)
	if len(list.Pending) != 1 || list.Pending[0].ID != site || list.Pending[0].Name != "Office server" || list.Pending[0].Match != MatchCode(site) {
		t.Fatalf("list = %+v", list)
	}

	if res := adminDo(t, ts, "the admin key 123", "POST", "/admin/api/sites/"+site+"/approve", nil); res.StatusCode != http.StatusNoContent {
		t.Fatalf("approve: %d", res.StatusCode)
	}
	waitFor(t, func() bool { return a.Status().Waiting == 2 })
	if st := a.Status(); st.Pending || st.Error != "" {
		t.Errorf("after approval: %+v", st)
	}

	// The list survives a restart.
	again, err := LoadSites(rel.Sites.Path)
	if err != nil || !again.Approved(site) {
		t.Fatalf("reloaded: %v %v", again, err)
	}

	// Removing the server cuts it off at once.
	adminDo(t, ts, "the admin key 123", "DELETE", "/admin/api/sites/"+site, nil)
	waitFor(t, func() bool { return a.Status().Pending })
}

func TestServerJoinsWithEnrolmentCode(t *testing.T) {
	sites := &Sites{}
	code, exp, err := sites.NewCode("Smith Ltd")
	if err != nil || len(code) != 9 || code[4] != '-' || time.Until(exp) < 23*time.Hour {
		t.Fatalf("code %q %v %v", code, exp, err)
	}
	// Codes are typed by hand: case and dashes don't matter, and they work once.
	ok, err := sites.Enrol(strings.Repeat("a", 20), "A", "1.2.3.4", strings.ToLower(strings.ReplaceAll(code, "-", "")))
	if !ok || err != nil {
		t.Fatalf("enrol = %v %v", ok, err)
	}
	if _, err := sites.Enrol(strings.Repeat("b", 20), "B", "1.2.3.4", code); err != ErrBadCode {
		t.Fatalf("reused code: %v", err)
	}

	_, ts, _, _ := enrolSetup(t, "")
	res := adminDo(t, ts, "the admin key 123", "POST", "/admin/api/codes", map[string]string{"note": "site"})
	var made struct{ Code string }
	json.NewDecoder(res.Body).Decode(&made)
	if len(made.Code) != 9 {
		t.Fatalf("made %+v", made)
	}
}

func TestAgentWithCodeJoinsAtOnce(t *testing.T) {
	sites, _ := LoadSites("")
	code, _, _ := sites.NewCode("")
	rel := &Relay{JoinKey: "k", Sites: sites, Wait: 2 * time.Second, Ping: 50 * time.Millisecond}
	ts := httptest.NewUnstartedServer(rel.Handler())
	ts.TLS = &tls.Config{ClientAuth: tls.RequestClientCert}
	ts.StartTLS()
	defer ts.Close()
	roots := x509.NewCertPool()
	roots.AddCert(ts.Certificate())
	cert, _, _ := tlsutil.EnsureCertificate(t.TempDir(), []string{"localhost"})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := &Agent{Relay: ts.URL, EnrolCode: code, Cert: cert, API: NewListener(), Pool: 1, RootCAs: roots, PendingRetry: 50 * time.Millisecond}
	go a.Run(ctx)
	waitFor(t, func() bool { return a.Status().Waiting == 1 })

	// A wrong code says so, and the server then waits for approval.
	b := &Agent{Relay: ts.URL, EnrolCode: "WRNG-CODE", Cert: cert, API: NewListener(), Pool: 1, RootCAs: roots, PendingRetry: 50 * time.Millisecond}
	cert2, _, _ := tlsutil.EnsureCertificate(t.TempDir(), []string{"localhost"})
	b.Cert = cert2
	go b.Run(ctx)
	waitFor(t, func() bool { st := b.Status(); return st.Pending })
}

func TestAdminPageOffWithoutKey(t *testing.T) {
	rel := &Relay{JoinKey: "k", Sites: &Sites{}}
	ts := httptest.NewTLSServer(rel.Handler())
	defer ts.Close()
	for _, p := range []string{"/admin", "/admin/api/sites"} {
		res, err := ts.Client().Get(ts.URL + p)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusNotFound {
			t.Errorf("%s: %d", p, res.StatusCode)
		}
	}
	rel.AdminKey = "an admin key here"
	res, err := ts.Client().Get(ts.URL + "/admin")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 || !strings.Contains(res.Header.Get("Content-Security-Policy"), "script-src 'self'") {
		t.Errorf("page: %d %v", res.StatusCode, res.Header)
	}
}
