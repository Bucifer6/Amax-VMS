package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Bucifer6/amax-vms/server/internal/media"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

type fakeService struct {
	exe      string
	args     []string
	running  bool
	actions  []string
	applied  []string
	appliedR string
	owned    []string
	// given are the folders given to the service's account, and account
	// the account it runs as.
	given   []string
	account media.ServiceAccount
}

func (f *fakeService) State() (svcState, error) {
	return svcState{Installed: true, Running: f.running, Detail: "x"}, nil
}
func (f *fakeService) Control(a string) error {
	f.actions = append(f.actions, a)
	f.running = a != "stop"
	return nil
}
func (f *fakeService) Definition() (string, []string, error) { return f.exe, f.args, nil }
func (f *fakeService) Apply(exe, dataDir, recDir string, args []string) error {
	f.applied, f.appliedR, f.args = args, recDir, args
	return nil
}
func (f *fakeService) Logs(dataDir string, n int) (string, error) {
	return tailFile(filepath.Join(dataDir, "amaxvms.log"), n)
}
func (f *fakeService) Own(p string) error { f.owned = append(f.owned, p); return nil }
func (f *fakeService) GiveFolder(dir string) error {
	f.given = append(f.given, dir)
	return nil
}
func (f *fakeService) Account() media.ServiceAccount { return f.account }

func adminClient(t *testing.T, tool *adminTool) func(method, path string, body any) *httptest.ResponseRecorder {
	return func(method, path string, body any) *httptest.ResponseRecorder {
		var r *http.Request
		switch b := body.(type) {
		case nil:
			r = httptest.NewRequest(method, path, nil)
		case *multipart.Writer:
			t.Fatal("use a form")
		default:
			j, _ := json.Marshal(b)
			r = httptest.NewRequest(method, path, bytes.NewReader(j))
		}
		r.Host = tool.host
		r.AddCookie(&http.Cookie{Name: adminCookie, Value: tool.session})
		r.Header.Set("X-Amax-Admin", "1")
		w := httptest.NewRecorder()
		tool.ServeHTTP(w, r)
		return w
	}
}

func TestAdminToolGuards(t *testing.T) {
	tool := newAdminTool(&fakeService{}, "127.0.0.1:5000")
	do := func(r *http.Request) int {
		w := httptest.NewRecorder()
		tool.ServeHTTP(w, r)
		return w.Code
	}
	r := httptest.NewRequest("GET", "/?t=wrong", nil)
	r.Host = tool.host
	if c := do(r); c != http.StatusForbidden {
		t.Errorf("wrong token: %d", c)
	}
	// The printed link sets a cookie of its own, not the link's key.
	r = httptest.NewRequest("GET", "/?t="+tool.token, nil)
	r.Host = tool.host
	w := httptest.NewRecorder()
	tool.ServeHTTP(w, r)
	if w.Code != http.StatusSeeOther || !strings.Contains(w.Header().Get("Set-Cookie"), tool.session) || strings.Contains(w.Header().Get("Set-Cookie"), tool.token) {
		t.Fatalf("link: %d %v", w.Code, w.Header())
	}
	// The link works once: another user of the computer who read it
	// from the browser's command line gets nothing, and the key is no
	// cookie either.
	r = httptest.NewRequest("GET", "/?t="+tool.token, nil)
	r.Host = tool.host
	if c := do(r); c != http.StatusForbidden {
		t.Errorf("link used again: %d", c)
	}
	r = httptest.NewRequest("GET", "/api/status", nil)
	r.Host = tool.host
	r.AddCookie(&http.Cookie{Name: adminCookie, Value: tool.token})
	if c := do(r); c != http.StatusForbidden {
		t.Errorf("the link's key as a cookie: %d", c)
	}
	// Without the cookie nothing answers.
	r = httptest.NewRequest("GET", "/api/status", nil)
	r.Host = tool.host
	if c := do(r); c != http.StatusForbidden {
		t.Errorf("no cookie: %d", c)
	}
	// Another name for this computer (DNS rebinding) is refused.
	r = httptest.NewRequest("GET", "/api/status", nil)
	r.Host = "evil.example:5000"
	r.AddCookie(&http.Cookie{Name: adminCookie, Value: tool.session})
	if c := do(r); c != http.StatusMisdirectedRequest {
		t.Errorf("other host: %d", c)
	}
	// A change needs the header another site's page can't send.
	r = httptest.NewRequest("POST", "/api/service/stop", nil)
	r.Host = tool.host
	r.AddCookie(&http.Cookie{Name: adminCookie, Value: tool.session})
	if c := do(r); c != http.StatusForbidden {
		t.Errorf("no header: %d", c)
	}
	r = httptest.NewRequest("GET", "/", nil)
	r.Host = tool.host
	r.AddCookie(&http.Cookie{Name: adminCookie, Value: tool.session})
	w = httptest.NewRecorder()
	tool.ServeHTTP(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Amax Server Admin Tool") {
		t.Errorf("page: %d", w.Code)
	}
}

func TestAdminTool(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	s, err := store.Open(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.AddCamera(ctx, &store.Camera{Name: "Gate", DeviceURL: "http://192.0.2.1/onvif/device_service"}); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dataDir, "setup.code"), []byte("ABCD-EFGH-JKMN\n"), 0o600)
	os.WriteFile(filepath.Join(dataDir, "amaxvms.log"), []byte("one\ntwo\nthree\n"), 0o600)

	svc := &fakeService{exe: "/opt/amaxvms/amaxvms", running: true,
		args: []string{"serve", "-data", dataDir, "-listen", ":7443", "-retention-days", "30", "-log", "x.log"}}
	tool := newAdminTool(svc, "127.0.0.1:5000")
	call := adminClient(t, tool)

	w := call("GET", "/api/status", nil)
	var st adminStatus
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil || w.Code != 200 {
		t.Fatalf("status %d %s", w.Code, w.Body)
	}
	if !st.Service.Running || st.Config.DataDir != dataDir || st.Config.RetentionDays != 30 || st.SetupCode != "ABCD-EFGH-JKMN" {
		t.Errorf("status %+v", st)
	}
	if st.Data.Total == 0 || st.Ports[0].Port != "7443" || st.Cert.Error == "" {
		t.Errorf("disk %+v ports %+v cert %+v", st.Data, st.Ports, st.Cert)
	}

	if w := call("POST", "/api/service/restart", nil); w.Code != 200 || svc.actions[0] != "restart" {
		t.Errorf("restart %d %v", w.Code, svc.actions)
	}
	if w := call("POST", "/api/service/format", nil); w.Code != 404 {
		t.Errorf("unknown action %d", w.Code)
	}

	// Settings rewrite the service's arguments. The recordings folder is
	// no setting: recording disks are added in their own table.
	w = call("PUT", "/api/settings", map[string]any{"listen": "8443", "retention_days": 60, "min_free_gb": 10, "recordings_dir": "/mnt/video"})
	if w.Code != 200 {
		t.Fatalf("settings %d %s", w.Code, w.Body)
	}
	want := []string{"serve", "-data", dataDir, "-listen", ":8443", "-retention-days", "60", "-min-free-gb", "10"}
	if !reflect.DeepEqual(svc.applied, want) || svc.appliedR != "" {
		t.Errorf("applied %q %q", svc.applied, svc.appliedR)
	}
	// Automatic free space.
	w = call("PUT", "/api/settings", map[string]any{"listen": "8443", "retention_days": 60, "min_free_gb": 0})
	want = []string{"serve", "-data", dataDir, "-listen", ":8443", "-retention-days", "60"}
	if w.Code != 200 || !reflect.DeepEqual(svc.applied, want) {
		t.Errorf("applied %q (%d %s)", svc.applied, w.Code, w.Body)
	}
	for _, bad := range []map[string]any{
		{"listen": "99999"},
		{"retention_days": -1},
		{"min_free_gb": 80},
	} {
		if w := call("PUT", "/api/settings", bad); w.Code != 400 {
			t.Errorf("%v: %d %s", bad, w.Code, w.Body)
		}
	}

	if w := call("GET", "/api/logs?lines=2", nil); !strings.Contains(w.Body.String(), `"two\nthree"`) {
		t.Errorf("logs %s", w.Body)
	}

	// A backup is made while the server runs and restored from the list.
	if w := call("POST", "/api/backup", map[string]string{"passphrase": "short"}); w.Code != 400 {
		t.Errorf("short passphrase %d", w.Code)
	}
	w = call("POST", "/api/backup", map[string]string{"passphrase": "correct horse"})
	var made struct{ Name string }
	json.Unmarshal(w.Body.Bytes(), &made)
	if w.Code != 200 || !strings.HasSuffix(made.Name, ".amaxbackup") {
		t.Fatalf("backup %d %s", w.Code, w.Body)
	}
	w = call("GET", "/api/status", nil)
	json.Unmarshal(w.Body.Bytes(), &st)
	if len(st.Backups) != 1 || st.Backups[0].Name != made.Name {
		t.Errorf("backups %+v", st.Backups)
	}
	restore := func(fields map[string]string) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		for k, v := range fields {
			mw.WriteField(k, v)
		}
		mw.Close()
		r := httptest.NewRequest("POST", "/api/restore", &buf)
		r.Header.Set("Content-Type", mw.FormDataContentType())
		r.Host = tool.host
		r.AddCookie(&http.Cookie{Name: adminCookie, Value: tool.session})
		r.Header.Set("X-Amax-Admin", "1")
		w := httptest.NewRecorder()
		tool.ServeHTTP(w, r)
		return w
	}
	if w := restore(map[string]string{"name": "../amaxvms.db", "passphrase": "correct horse"}); w.Code != 400 {
		t.Errorf("path outside backups: %d", w.Code)
	}
	if w := restore(map[string]string{"name": made.Name, "passphrase": "wrong one!"}); w.Code != 400 {
		t.Errorf("wrong passphrase: %d", w.Code)
	}
	svc.actions = nil
	if w := restore(map[string]string{"name": made.Name, "passphrase": "correct horse"}); w.Code != 200 {
		t.Fatalf("restore %d %s", w.Code, w.Body)
	}
	if !store.RestorePending(dataDir) || len(svc.owned) != 1 || !reflect.DeepEqual(svc.actions, []string{"restart"}) {
		t.Errorf("pending %v owned %v actions %v", store.RestorePending(dataDir), svc.owned, svc.actions)
	}
}

func TestAdminUpdate(t *testing.T) {
	rel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"tag_name":"v99.0.0","html_url":"https://example.com/r"}`))
	}))
	defer rel.Close()
	old := latestReleaseURL
	latestReleaseURL = rel.URL
	defer func() { latestReleaseURL = old }()
	tool := newAdminTool(&fakeService{}, "127.0.0.1:5000")
	w := adminClient(t, tool)("GET", "/api/update", nil)
	if !strings.Contains(w.Body.String(), `"latest":"v99.0.0"`) {
		t.Errorf("update %s", w.Body)
	}
	for _, c := range []struct {
		a, b string
		want bool
	}{{"v0.13.0", "v0.12.0", true}, {"v0.12.0", "v0.12.0", false}, {"v0.12.1", "v0.13.0", false}, {"v1.0.0", "dev", false}, {"v0.10.0", "v0.9.9", true}} {
		if got := newerVersion(c.a, c.b); got != c.want {
			t.Errorf("newer(%s, %s) = %v", c.a, c.b, got)
		}
	}
}

func TestSetFlagsKeepsOthers(t *testing.T) {
	got := setFlags([]string{"serve", "-data", "/d", "-detect-objects=false", "-min-free-gb", "5", "-log", "/d/x.log"},
		map[string]string{"min-free-gb": "", "listen": ":9443"})
	want := []string{"serve", "-data", "/d", "-detect-objects=false", "-listen", ":9443"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q", got)
	}
}

func TestAdminResetPassword(t *testing.T) {
	store.SetBcryptCostForTests(4)
	ctx := context.Background()
	dataDir := t.TempDir()
	svc := &fakeService{exe: "/opt/amaxvms/amaxvms", args: []string{"serve", "-data", dataDir}}
	tool := newAdminTool(svc, "127.0.0.1:5000")
	call := adminClient(t, tool)

	// A data folder without a database lists no accounts and makes none.
	w := call("GET", "/api/accounts", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"accounts":[]`) {
		t.Fatalf("no database: %d %s", w.Code, w.Body)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "amaxvms.db")); err == nil {
		t.Fatal("listing accounts made a database")
	}

	s, err := store.Open(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddUser(ctx, "john", "forgotten password", store.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	s.Close()

	w = call("GET", "/api/accounts", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"username":"john"`) {
		t.Fatalf("accounts: %d %s", w.Code, w.Body)
	}
	if w = call("POST", "/api/reset-password", map[string]any{"username": "nobody"}); w.Code != 404 {
		t.Errorf("unknown account: %d %s", w.Code, w.Body)
	}
	w = call("POST", "/api/reset-password", map[string]any{"username": "john"})
	var got struct{ Username, Password string }
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != 200 || got.Username != "john" || len(got.Password) != 14 {
		t.Fatalf("reset: %d %s", w.Code, w.Body)
	}
	if len(svc.owned) == 0 {
		t.Error("database files not given back to the service")
	}
	s, err = store.Open(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.CheckPassword(ctx, "john", got.Password); err != nil {
		t.Errorf("new password doesn't work: %v", err)
	}
}

func TestNewPassword(t *testing.T) {
	a, b := newPassword(), newPassword()
	if a == b || len(a) != 14 || strings.Count(a, "-") != 2 || strings.ContainsAny(a, "01ilo") {
		t.Errorf("passwords %q %q", a, b)
	}
}

// The Admin Tool's Recording disks table: the list, Add and Give access
// (section 14.3), and Save dropping -recordings once its folder is a
// listed disk.
func TestAdminRecordingDisks(t *testing.T) {
	ds := newDiskSetup(t)
	svc := ds.svc
	svc.exe, svc.args = "/opt/amaxvms/amaxvms", []string{"serve", "-data", ds.data}
	tool := newAdminTool(svc, "127.0.0.1:5000")
	call := adminClient(t, tool)
	type answer struct {
		Disks   []toolDisk
		InUse   string `json:"in_use"`
		Fixed   bool
		ID      int64
		Given   bool
		Message string
		Code    string
		Server  string
		Grant   media.Grant
	}
	read := func(w *httptest.ResponseRecorder) answer {
		t.Helper()
		var a answer
		if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil {
			t.Fatalf("%d %s: %v", w.Code, w.Body, err)
		}
		return a
	}

	w := call("GET", "/api/disks", nil)
	if a := read(w); w.Code != 200 || len(a.Disks) != 1 || a.InUse != ds.first.Path || a.Fixed || a.Disks[0].State != "ok" {
		t.Errorf("list %d %s", w.Code, w.Body)
	}

	dir := filepath.Join(t.TempDir(), "video")
	w = call("POST", "/api/disks", map[string]any{"path": dir, "label": "Video 2"})
	added := read(w)
	if w.Code != 200 || added.ID == 0 || added.Given || !strings.HasPrefix(added.Message, "Added Video 2.") {
		t.Errorf("add %d %s", w.Code, w.Body)
	}
	// Give access to a listed disk: only to the folder the administrator
	// was shown.
	svc.given = nil
	grant := "/api/disks/" + strconv.FormatInt(added.ID, 10) + "/grant"
	for _, body := range []any{nil, map[string]any{"path": filepath.Join(t.TempDir(), "other")}} {
		if w := call("POST", grant, body); w.Code != 409 || len(svc.given) != 0 {
			t.Errorf("grant without the folder shown (%v): %d %s given %q", body, w.Code, w.Body, svc.given)
		}
	}
	w = call("POST", grant, map[string]any{"path": dir})
	if a := read(w); w.Code != 200 || !a.Given || a.ID != added.ID || !strings.Contains(a.Message, "is the server's now") || !slices.Equal(svc.given, []string{dir}) {
		t.Errorf("grant %d %s given %q", w.Code, w.Body, svc.given)
	}
	for _, p := range []string{"/api/disks/999/grant", "/api/disks/x/grant"} {
		if w := call("POST", p, map[string]any{"path": dir}); w.Code != 404 {
			t.Errorf("%s: %d", p, w.Code)
		}
	}

	full := t.TempDir()
	os.WriteFile(filepath.Join(full, "photo.jpg"), []byte("x"), 0o600)
	foreign := t.TempDir()
	media.WriteMarker(foreign, media.Marker{Server: "otherserver0000000000000000000000"})
	nas := t.TempDir()
	ds.vols[nas] = media.VolumeInfo{IDs: []string{"vol:nas"}, FSType: "nfs4", Network: true}
	refusals := []struct {
		path   string
		status int
		code   string
	}{
		{"relative/video", 400, media.FolderBadPath},
		{full, 409, media.FolderNotEmpty},
		{foreign, 409, media.FolderForeign},
		{filepath.Join(ds.data, "more"), 409, media.FolderSameDisk},
		{filepath.Join(t.TempDir(), "missing", "video"), 422, media.FolderNotConnected},
	}
	if runtime.GOOS == "linux" {
		refusals = append(refusals, struct {
			path   string
			status int
			code   string
		}{filepath.Join(nas, "video"), 422, "grant"})
	}
	for _, c := range refusals {
		w := call("POST", "/api/disks", map[string]any{"path": c.path})
		a := read(w)
		if w.Code != c.status || a.Code != c.code {
			t.Errorf("%s: %d %s", c.path, w.Code, w.Body)
		}
		if c.code == "grant" && a.Grant.Kind != media.GrantShare {
			t.Errorf("grant %+v", a.Grant)
		}
	}
	// Taking another server's recordings over is asked for.
	w = call("POST", "/api/disks", map[string]any{"path": foreign, "adopt": true})
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"adopted":"otherserver0000000000000000000000"`) {
		t.Errorf("adopt %d %s", w.Code, w.Body)
	}
	if a := read(call("GET", "/api/disks", nil)); len(a.Disks) != 3 || a.Disks[1].State != "waiting" || a.Disks[1].Grant == nil {
		t.Errorf("list %+v", a.Disks)
	}

	// Save drops -recordings once its folder is a listed disk: the
	// recordings-folder file names it instead, so it stays in use.
	file := filepath.Join(ds.data, media.RecordingsFolderFile)
	svc.args = []string{"serve", "-data", ds.data, "-recordings", dir}
	if a := read(call("GET", "/api/disks", nil)); a.InUse != dir || !a.Fixed || !a.Disks[1].Fixed {
		t.Errorf("fixed %+v", a)
	}
	svc.owned = nil
	w = call("PUT", "/api/settings", map[string]any{"retention_days": 30})
	if b, _ := os.ReadFile(file); w.Code != 200 || slices.Contains(svc.applied, "-recordings") || svc.appliedR != dir || string(b) != dir+"\n" || !slices.Contains(svc.owned, file) {
		t.Errorf("settings %d %s: applied %q %q, file %q, owned %q", w.Code, w.Body, svc.applied, svc.appliedR, b, svc.owned)
	}
	// A folder the server has not listed yet stays fixed.
	other := filepath.Join(t.TempDir(), "video")
	svc.args = []string{"serve", "-data", ds.data, "-recordings", other}
	w = call("PUT", "/api/settings", map[string]any{"retention_days": 30})
	if w.Code != 200 || !slices.Contains(svc.applied, other) || svc.appliedR != other {
		t.Errorf("unlisted: applied %q %q", svc.applied, svc.appliedR)
	}
	// The data folder's own recordings need no file.
	svc.args = []string{"serve", "-data", ds.data, "-recordings", ds.first.Path}
	w = call("PUT", "/api/settings", map[string]any{"retention_days": 30})
	if _, err := os.Stat(file); w.Code != 200 || slices.Contains(svc.applied, "-recordings") || !errors.Is(err, os.ErrNotExist) {
		t.Errorf("data folder's: applied %q, file %v", svc.applied, err)
	}

	// A data folder the server has not started in has no disks yet.
	svc.args = []string{"serve", "-data", t.TempDir()}
	if w := call("GET", "/api/disks", nil); w.Code != 200 || len(read(w).Disks) != 0 {
		t.Errorf("no database: %d %s", w.Code, w.Body)
	}
	if w := call("POST", "/api/disks", map[string]any{"path": t.TempDir()}); w.Code != 409 {
		t.Errorf("add without a database: %d %s", w.Code, w.Body)
	}
}
