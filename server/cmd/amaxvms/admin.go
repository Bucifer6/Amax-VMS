package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/api"
	"github.com/Bucifer6/amax-vms/server/internal/config"
	"github.com/Bucifer6/amax-vms/server/internal/media"
	"github.com/Bucifer6/amax-vms/server/internal/relay"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// The Amax Server Admin Tool runs on the server computer: a page on
// 127.0.0.1 that shows whether the service runs and lets an
// administrator start, stop and restart it, change its port and
// retention, add recording disks and give the server access to them,
// read its log, check its certificate, make and
// restore settings backups and look for updates. It is a separate
// process from the service, so it works while the server is stopped.

//go:embed admin.html
var adminPage []byte

// adminIcon is the window and taskbar icon of the Admin Tool.
//
//go:embed admin-icon.png
var adminIcon []byte

// latestReleaseURL is where the Admin Tool looks for a newer version.
var latestReleaseURL = "https://api.github.com/repos/Bucifer6/Amax-VMS/releases/latest"

// adminService is what the Admin Tool needs from the system's service
// manager, so tests can stand in for it.
type adminService interface {
	// State says whether the service is installed and running.
	State() (svcState, error)
	// Control starts, stops or restarts the service.
	Control(action string) error
	// Definition returns the program and arguments the service runs.
	Definition() (exe string, args []string, err error)
	// Apply rewrites the service with new arguments and starts it.
	Apply(exe, dataDir, recDir string, args []string) error
	// Logs returns the end of the service's log.
	Logs(dataDir string, lines int) (string, error)
	// Own gives a path to the service's account, for files the tool
	// writes that the server reads.
	Own(path string) error
	// GiveFolder gives a recording disk's folder, and everything in it,
	// to the service's account.
	GiveFolder(dir string) error
	// Account is the account the service runs as.
	Account() media.ServiceAccount
}

type svcState struct {
	Installed bool   `json:"installed"`
	Running   bool   `json:"running"`
	Detail    string `json:"detail"`
}

func admin(args []string) error {
	fs := flag.NewFlagSet("admin", flag.ExitOnError)
	port := fs.Int("port", 0, "port of the Admin Tool page on 127.0.0.1 (default: any free port)")
	noBrowser := fs.Bool("no-browser", false, "print the page's address instead of opening it")
	fs.Parse(args)
	if err := checkAdmin(); err != nil {
		if elevated, eerr := elevate(args); elevated {
			return eerr
		}
		return fmt.Errorf("the Admin Tool %s", strings.TrimPrefix(err.Error(), "installing a service "))
	}
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(*port)))
	if err != nil {
		return err
	}
	t := newAdminTool(systemService{}, ln.Addr().String())
	url := fmt.Sprintf("http://%s/?t=%s", ln.Addr(), t.token)
	fmt.Println("Amax Server Admin Tool:", url)
	fmt.Println("Only this computer can open it. Press Ctrl+C or close this window to quit.")
	srv := &http.Server{Handler: t, ReadHeaderTimeout: 10 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if !*noBrowser {
		// The tool opens in a window of its own, and quits when that
		// window closes; the console it was started from is not needed.
		if !openAppWindow(url) {
			fmt.Println("No Admin Tool window could open, so the page is opening in the default browser. If nothing opens, copy the address above into a browser on this computer.")
			openBrowser(url)
		}
		hideConsole()
		go t.quitWhenClosed(ctx, stop)
	}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		srv.Shutdown(sctx)
	}()
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func openBrowser(url string) {
	var c *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		c = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		c = exec.Command("open", url)
	default:
		c = exec.Command("xdg-open", url)
	}
	if c.Start() == nil {
		go c.Wait()
	}
}

type adminTool struct {
	svc  adminService
	host string // 127.0.0.1:port, the only Host the page answers
	// token is the key in the printed link. It works once: it is
	// swapped for session, the page's cookie, which never leaves the
	// browser. Other users of the computer can read the link from the
	// browser's command line, but it is spent by then.
	token   string
	session string
	spent   atomic.Bool
	mux     *http.ServeMux
	http    *http.Client
	// seen is when the page last asked for anything and bye when it said
	// it was closing, in Unix milliseconds, so the tool quits with its
	// window.
	seen, bye atomic.Int64
}

// Closing the window ends the tool: the page says goodbye as it closes
// (a reload asks again within moments, which keeps the tool), and a page
// that stops asking for a few minutes is taken as gone too.
const (
	adminByeGrace   = 8 * time.Second
	adminSilence    = 3 * time.Minute
	adminFirstVisit = 10 * time.Minute
)

func (t *adminTool) quitWhenClosed(ctx context.Context, quit func()) {
	start := time.Now()
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			if t.closed(start, now) {
				fmt.Println("The Admin Tool window was closed.")
				quit()
				return
			}
		}
	}
}

func (t *adminTool) closed(start, now time.Time) bool {
	seen, bye := t.seen.Load(), t.bye.Load()
	if seen == 0 {
		return now.Sub(start) > adminFirstVisit
	}
	if bye >= seen && now.UnixMilli()-bye > adminByeGrace.Milliseconds() {
		return true
	}
	return now.UnixMilli()-seen > adminSilence.Milliseconds()
}

const adminCookie = "amax_admin"

func newAdminTool(svc adminService, host string) *adminTool {
	b := make([]byte, 16)
	rand.Read(b)
	c := make([]byte, 32)
	rand.Read(c)
	t := &adminTool{svc: svc, host: host, token: hex.EncodeToString(b), session: hex.EncodeToString(c), mux: http.NewServeMux(),
		http: &http.Client{Timeout: 10 * time.Second}}
	t.mux.HandleFunc("GET /{$}", t.page)
	t.mux.HandleFunc("GET /api/status", t.status)
	t.mux.HandleFunc("POST /api/service/{action}", t.control)
	t.mux.HandleFunc("PUT /api/settings", t.settings)
	t.mux.HandleFunc("GET /api/logs", t.logs)
	t.mux.HandleFunc("POST /api/backup", t.backup)
	t.mux.HandleFunc("POST /api/restore", t.restore)
	t.mux.HandleFunc("GET /api/update", t.update)
	t.mux.HandleFunc("GET /api/accounts", t.accounts)
	t.mux.HandleFunc("POST /api/reset-password", t.resetPassword)
	t.mux.HandleFunc("GET /api/disks", t.disks)
	t.mux.HandleFunc("POST /api/disks", t.addDisk)
	t.mux.HandleFunc("POST /api/disks/{id}/grant", t.grantDisk)
	t.mux.HandleFunc("POST /api/bye", func(w http.ResponseWriter, _ *http.Request) {
		t.bye.Store(time.Now().UnixMilli())
		w.WriteHeader(http.StatusNoContent)
	})
	t.mux.HandleFunc("GET /icon.png", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Write(adminIcon)
	})
	return t
}

// ServeHTTP lets in only this computer's browser that opened the
// printed link first: the link's one-time key is swapped for a cookie,
// and changes need a header no other site's page can send, so a web page
// can't drive the tool.
func (t *adminTool) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Host != t.host {
		http.Error(w, "wrong address", http.StatusMisdirectedRequest)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Frame-Options", "DENY")
	if r.URL.Path == "/" && r.URL.Query().Has("t") {
		if !t.goodToken(r.URL.Query().Get("t")) || !t.spent.CompareAndSwap(false, true) {
			http.Error(w, "this link has been used or has expired: start the Admin Tool again", http.StatusForbidden)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: adminCookie, Value: t.session, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	c, err := r.Cookie(adminCookie)
	if err != nil || subtle.ConstantTimeCompare([]byte(c.Value), []byte(t.session)) != 1 {
		http.Error(w, "open the Admin Tool from the link it printed", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodGet && r.Header.Get("X-Amax-Admin") != "1" {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.URL.Path != "/api/bye" {
		t.seen.Store(time.Now().UnixMilli())
	}
	t.mux.ServeHTTP(w, r)
}

func (t *adminTool) goodToken(s string) bool {
	return subtle.ConstantTimeCompare([]byte(s), []byte(t.token)) == 1
}

// page serves the admin tool's page.
func (t *adminTool) page(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'unsafe-inline'; script-src 'unsafe-inline'")
	w.Write(adminPage)
}

// adminJSON answers with code and v as JSON.
func adminJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

// adminError answers with code and {"error": err}.
func adminError(w http.ResponseWriter, code int, err error) {
	adminJSON(w, code, map[string]string{"error": err.Error()})
}

// serviceConfig is the service's settings, read from its arguments.
type serviceConfig struct {
	Exe           string   `json:"program"`
	DataDir       string   `json:"data_dir"`
	RecordingsDir string   `json:"recordings_dir"` // empty: in the data folder
	Listen        string   `json:"listen"`
	RetentionDays int      `json:"retention_days"`
	MinFreeGB     float64  `json:"min_free_gb"`
	args          []string // as the service runs them, from "serve" on
}

// parseServiceArgs reads the settings from the service's arguments.
func parseServiceArgs(exe string, args []string) serviceConfig {
	c := serviceConfig{Exe: exe, DataDir: defaultServiceDataDir(), Listen: ":7443", RetentionDays: 30, args: args}
	for name, v := range flagValues(args) {
		switch name {
		case "data":
			c.DataDir = v
		case "recordings":
			c.RecordingsDir = v
		case "listen":
			c.Listen = v
		case "retention-days":
			c.RetentionDays, _ = strconv.Atoi(v)
		case "min-free-gb":
			c.MinFreeGB, _ = strconv.ParseFloat(v, 64)
		}
	}
	return c
}

// flagValues maps each "-name value" or "-name=value" argument to its
// value. Every flag the service is given takes a value.
func flagValues(args []string) map[string]string {
	m := map[string]string{}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") {
			continue
		}
		name := strings.TrimLeft(a, "-")
		if k, v, ok := strings.Cut(name, "="); ok {
			m[k] = v
		} else if i+1 < len(args) {
			m[name] = args[i+1]
			i++
		}
	}
	return m
}

// setFlags returns args with each flag in set given its new value: an
// empty value removes it, and a flag not there is added. The log flag is
// left out, as installing the service adds it again.
func setFlags(args []string, set map[string]string) []string {
	var out []string
	done := map[string]bool{}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") {
			out = append(out, a)
			continue
		}
		name, val, hasEq := strings.Cut(strings.TrimLeft(a, "-"), "=")
		if !hasEq && i+1 < len(args) {
			val = args[i+1]
			i++
		}
		if name == "log" {
			continue
		}
		if nv, ok := set[name]; ok {
			done[name] = true
			if nv == "" {
				continue
			}
			val = nv
		}
		if hasEq {
			// Kept in one word: a true/false flag takes its value only so.
			out = append(out, "-"+name+"="+val)
		} else {
			out = append(out, "-"+name, val)
		}
	}
	for _, name := range []string{"data", "listen", "retention-days", "min-free-gb", "recordings", "allow-local-calls"} {
		if v, ok := set[name]; ok && !done[name] && v != "" {
			if name == "allow-local-calls" {
				// A true/false flag takes its value only in one word.
				out = append(out, "-"+name+"="+v)
			} else {
				out = append(out, "-"+name, v)
			}
		}
	}
	return out
}

func (t *adminTool) config() (serviceConfig, error) {
	exe, args, err := t.svc.Definition()
	if err != nil {
		return serviceConfig{}, err
	}
	return serviceSettings(exe, args), nil
}

// serviceSettings reads the service's settings from its arguments, as
// parseServiceArgs does, with the recordings folder picked at first-run
// setup when the service wasn't given one: the service needs rights to
// it too.
func serviceSettings(exe string, args []string) serviceConfig {
	c := parseServiceArgs(exe, args)
	if c.RecordingsDir == "" {
		c.RecordingsDir = media.ChosenRecordingsDir(c.DataDir)
	}
	return c
}

type diskInfo struct {
	Path  string `json:"path"`
	Total uint64 `json:"total"`
	Free  uint64 `json:"free"`
	Error string `json:"error,omitempty"`
}

func disk(path string) diskInfo {
	d := diskInfo{Path: path}
	// A recordings folder the server hasn't made yet is on its parent's disk.
	at := path
	for {
		if _, err := os.Stat(at); err == nil || filepath.Dir(at) == at {
			break
		}
		at = filepath.Dir(at)
	}
	s, err := media.DiskSpace(at)
	if err != nil {
		d.Error = err.Error()
		return d
	}
	d.Total, d.Free = s.Total, s.Free
	return d
}

type certInfo struct {
	SHA256  string    `json:"sha256"`
	SiteID  string    `json:"site_id"`
	Expires time.Time `json:"expires"`
	Names   []string  `json:"names"`
	Error   string    `json:"error,omitempty"`
}

func readCert(dataDir string) (*x509.Certificate, certInfo) {
	var ci certInfo
	b, err := os.ReadFile(filepath.Join(dataDir, "server.crt"))
	if err != nil {
		ci.Error = "no certificate yet: the server makes one when it first starts"
		return nil, ci
	}
	blk, _ := pem.Decode(b)
	if blk == nil {
		ci.Error = "the certificate file can't be read"
		return nil, ci
	}
	c, err := x509.ParseCertificate(blk.Bytes)
	if err != nil {
		ci.Error = err.Error()
		return nil, ci
	}
	sum := sha256.Sum256(c.Raw)
	ci.SHA256, ci.SiteID, ci.Expires = hex.EncodeToString(sum[:]), relay.SiteID(c.Raw), c.NotAfter
	ci.Names = append(ci.Names, c.DNSNames...)
	for _, ip := range c.IPAddresses {
		ci.Names = append(ci.Names, ip.String())
	}
	return c, ci
}

type adminStatus struct {
	Version string        `json:"version"`
	OS      string        `json:"os"`
	Host    string        `json:"host"`
	Service svcState      `json:"service"`
	Config  serviceConfig `json:"config"`
	Answers bool          `json:"answers"`
	Running string        `json:"running_version,omitempty"`
	Data    diskInfo      `json:"data_disk"`
	Cert    certInfo      `json:"certificate"`
	Ports   []portInfo    `json:"ports"`
	// SetupCode is shown until the first account exists, for setting the
	// server up from an app on another computer.
	SetupCode string       `json:"setup_code,omitempty"`
	Backups   []backupFile `json:"backups"`
	ConfigOK  string       `json:"config_error,omitempty"`
}

type portInfo struct {
	Port  string `json:"port"`
	Proto string `json:"proto"`
	Use   string `json:"use"`
}

type backupFile struct {
	Name    string    `json:"name"`
	Size    int64     `json:"size"`
	Created time.Time `json:"created"`
}

func backupsDir(dataDir string) string { return filepath.Join(dataDir, "backups") }

// status says how the service is: whether it is installed and running, its
// settings, its disks, certificate and ports, the setup code, the saved
// backups, and whether the server answers.
func (t *adminTool) status(w http.ResponseWriter, r *http.Request) {
	host, _ := os.Hostname()
	st := adminStatus{Version: api.Version, OS: runtime.GOOS + "/" + runtime.GOARCH, Host: host}
	var err error
	if st.Service, err = t.svc.State(); err != nil {
		st.Service.Detail = err.Error()
	}
	if st.Config, err = t.config(); err != nil {
		st.ConfigOK = err.Error()
		st.Config = parseServiceArgs("", nil)
	}
	c := st.Config
	st.Data = disk(c.DataDir)
	var cert *x509.Certificate
	cert, st.Cert = readCert(c.DataDir)
	st.Ports = []portInfo{
		{strings.TrimPrefix(listenPort(c.Listen), ":"), "TCP", "Apps and the API (HTTPS)"},
		{"8889", "TCP", "Live video (WebRTC)"},
		{"8189", "UDP", "Live video (WebRTC)"},
		{"8888", "TCP", "Live video (HLS)"},
		{"8322", "TCP", "Live video in desktop apps, and streams to other systems (RTSPS)"},
		{"9996", "TCP", "Recorded video"},
		{"123", "UDP", "Time for cameras (NTP), from the cameras' network"},
	}
	st.SetupCode = config.ReadSetupCode(c.DataDir)
	st.Backups = listBackups(c.DataDir)
	if st.Service.Running && cert != nil {
		st.Running, st.Answers = t.health(r.Context(), c.Listen, cert)
	}
	adminJSON(w, http.StatusOK, st)
}

func listBackups(dataDir string) []backupFile {
	out := []backupFile{}
	ents, _ := os.ReadDir(backupsDir(dataDir))
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".amaxbackup") {
			continue
		}
		if info, err := e.Info(); err == nil {
			out = append(out, backupFile{e.Name(), info.Size(), info.ModTime()})
		}
	}
	return out
}

// health asks the local server its version, trusting only its own
// certificate.
func (t *adminTool) health(ctx context.Context, listen string, cert *x509.Certificate) (string, bool) {
	tr := &http.Transport{TLSClientConfig: &tls.Config{
		InsecureSkipVerify: true, // checked against the server's own certificate below
		VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
			if len(raw) == 0 || string(raw[0]) != string(cert.Raw) {
				return errors.New("not this server's certificate")
			}
			return nil
		},
	}}
	defer tr.CloseIdleConnections()
	c := &http.Client{Transport: tr, Timeout: 3 * time.Second}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://127.0.0.1"+listenPort(listen)+"/api/v1/health", nil)
	resp, err := c.Do(req)
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()
	var h struct{ Version string }
	json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&h)
	return h.Version, resp.StatusCode == http.StatusOK
}

// control starts, stops or restarts the service (POST
// /api/service/{action}).
func (t *adminTool) control(w http.ResponseWriter, r *http.Request) {
	a := r.PathValue("action")
	if a != "start" && a != "stop" && a != "restart" {
		adminError(w, http.StatusNotFound, errors.New("unknown action"))
		return
	}
	if err := t.svc.Control(a); err != nil {
		adminError(w, http.StatusBadGateway, err)
		return
	}
	adminJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type settingsRequest struct {
	Listen        string  `json:"listen"`
	RetentionDays int     `json:"retention_days"`
	MinFreeGB     float64 `json:"min_free_gb"`
}

// settings changes the service's port, how long recordings are kept or
// the free space to keep on each recording disk. Settings left out are
// kept, and the service starts again with the new ones. Recording disks
// are added in the Recording disks table, or in the app: when the
// service's -recordings argument names a folder, it is dropped once that
// folder is a listed recording disk, which the recordings-folder file
// then names, so it stays the folder in use but is no longer fixed (the
// app can stop or remove it like any other).
func (t *adminTool) settings(w http.ResponseWriter, r *http.Request) {
	var req settingsRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req); err != nil {
		adminError(w, http.StatusBadRequest, err)
		return
	}
	c, err := t.config()
	if err != nil {
		adminError(w, http.StatusConflict, fmt.Errorf("the service is not installed: %w", err))
		return
	}
	set := map[string]string{}
	if req.Listen != "" {
		port, err := strconv.Atoi(strings.TrimPrefix(listenPort(req.Listen), ":"))
		if err != nil || port < 1 || port > 65535 {
			adminError(w, http.StatusBadRequest, errors.New("the port is a number from 1 to 65535"))
			return
		}
		// Keep the address it listened on, if one was set.
		host, _, _ := net.SplitHostPort(c.Listen)
		set["listen"] = net.JoinHostPort(host, strconv.Itoa(port))
	}
	if req.RetentionDays != 0 {
		if req.RetentionDays < 1 || req.RetentionDays > 3650 {
			adminError(w, http.StatusBadRequest, errors.New("keep recordings for 1 to 3650 days"))
			return
		}
		set["retention-days"] = strconv.Itoa(req.RetentionDays)
	}
	if req.MinFreeGB < 0 || req.MinFreeGB > 50 {
		adminError(w, http.StatusBadRequest, errors.New("free space to keep is 0 (automatic) to 50 GB"))
		return
	}
	set["min-free-gb"] = ""
	if req.MinFreeGB > 0 {
		set["min-free-gb"] = strconv.FormatFloat(req.MinFreeGB, 'f', -1, 64)
	}
	recDir := c.RecordingsDir
	if flagRec := parseServiceArgs(c.Exe, c.args).RecordingsDir; flagRec == "" {
		// Only the recordings-folder file names it, which the service's
		// account may have written: given only as install would.
		_, recDir = chosenRecordings(c.DataDir, io.Discard)
	} else if err := t.unfix(r.Context(), c, filepath.Clean(flagRec)); err == nil {
		set["recordings"] = ""
	}
	args := setFlags(c.args, set)
	if err := t.svc.Apply(c.Exe, c.DataDir, recDir, args); err != nil {
		adminError(w, http.StatusBadGateway, err)
		return
	}
	adminJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// unfix lets the -recordings folder dir go from the service's arguments:
// it checks that dir is a listed recording disk, and names it in the
// recordings-folder file, so the server records into it after the
// restart as before. An error keeps the argument: a folder the server
// has not listed yet (it lists it when it starts) stays fixed until the
// next Save.
func (t *adminTool) unfix(ctx context.Context, c serviceConfig, dir string) error {
	tool := newDiskTool(t.svc, c)
	db, done, err := tool.open(false)
	if err != nil {
		return err
	}
	rows, err := db.RecordingDisks(ctx)
	done()
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(rows, func(r store.RecordingDisk) bool { return store.SameDiskPath(r.Path, dir) }) {
		return fmt.Errorf("%s is not a listed recording disk yet", dir)
	}
	file := filepath.Join(c.DataDir, media.RecordingsFolderFile)
	if store.SameDiskPath(dir, filepath.Join(c.DataDir, "recordings")) {
		if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	// The data folder is the service's account's: a file of a fixed
	// name there may be a link it planted, which writing as an
	// administrator would follow. A new file of a random name can't be
	// (O_EXCL), and the rename replaces a link rather than follow it.
	f, err := os.CreateTemp(c.DataDir, ".recordings-folder-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.WriteString(dir + "\n")
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, file)
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	// The server rewrites it when the disk in use is removed.
	return t.svc.Own(file)
}

// disks lists the recording disks (GET /api/disks), with what the tool
// finds at each folder now.
func (t *adminTool) disks(w http.ResponseWriter, r *http.Request) {
	c, err := t.config()
	if err != nil {
		adminError(w, http.StatusConflict, err)
		return
	}
	tool := newDiskTool(t.svc, c)
	list, err := tool.list(r.Context())
	if errors.Is(err, errNoDatabase) {
		list, err = []toolDisk{}, nil
	}
	if err != nil {
		adminError(w, http.StatusInternalServerError, err)
		return
	}
	adminJSON(w, http.StatusOK, map[string]any{"disks": list, "in_use": tool.inUse, "fixed": tool.fixed})
}

// addDisk adds a folder as a recording disk (POST /api/disks, with path,
// label and adopt), as "amaxvms add-disk" does: it makes the folder,
// marks it and gives it to the server's account. A refusal is 400
// (bad_path), 409 (nested, same_disk, not_empty, foreign, already_added)
// or 422 (not_connected; grant, with the advice, for a folder the tool
// can't give), with the error's code.
func (t *adminTool) addDisk(w http.ResponseWriter, r *http.Request) {
	var req toolAdd
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<14)).Decode(&req); err != nil {
		adminError(w, http.StatusBadRequest, err)
		return
	}
	t.runAdd(w, r, req)
}

// grantDisk gives a listed disk's folder to the server's account (POST
// /api/disks/{id}/grant, with path): the Give access button of a disk
// waiting for access. The database, which the server's account can
// write, names the folder, so it is given only when it is the path the
// administrator was shown and agreed to (409 otherwise), and after the
// rules on a folder's path (section 14.1).
func (t *adminTool) grantDisk(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		adminError(w, http.StatusNotFound, errors.New("no such disk"))
		return
	}
	var req struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<14)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		adminError(w, http.StatusBadRequest, err)
		return
	}
	c, err := t.config()
	if err != nil {
		adminError(w, http.StatusConflict, err)
		return
	}
	db, done, err := newDiskTool(t.svc, c).open(false)
	if err != nil {
		adminError(w, http.StatusConflict, err)
		return
	}
	row, err := db.RecordingDisk(r.Context(), id)
	done()
	if errors.Is(err, store.ErrNotFound) {
		adminError(w, http.StatusNotFound, errors.New("no such disk"))
		return
	}
	if err != nil {
		adminError(w, http.StatusInternalServerError, err)
		return
	}
	if req.Path == "" || req.Path != row.Path {
		adminError(w, http.StatusConflict, fmt.Errorf("%s's folder is not the one shown; look at the list again", row.Label))
		return
	}
	t.runAdd(w, r, toolAdd{Path: row.Path})
}

// runAdd runs the disk tool's add and answers with what it did.
func (t *adminTool) runAdd(w http.ResponseWriter, r *http.Request, req toolAdd) {
	c, err := t.config()
	if err != nil {
		adminError(w, http.StatusConflict, fmt.Errorf("the service is not installed: %w", err))
		return
	}
	got, err := newDiskTool(t.svc, c).add(r.Context(), req)
	var fe *media.FolderError
	var g *grantNeeded
	switch {
	case errors.As(err, &g):
		adminJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": g.Grant.Text, "code": "grant", "grant": g.Grant})
		return
	case errors.As(err, &fe):
		code := http.StatusConflict
		switch fe.Code {
		case media.FolderBadPath:
			code = http.StatusBadRequest
		case media.FolderNotConnected:
			code = http.StatusUnprocessableEntity
		}
		adminJSON(w, code, map[string]any{"error": fe.Msg, "code": fe.Code, "why": fe.Why, "disk_id": fe.DiskID, "server": fe.Server})
		return
	case errors.Is(err, errNoDatabase):
		adminError(w, http.StatusConflict, errors.New("the server has not started in this data folder yet: start it first"))
		return
	case errors.Is(err, errNotStarted), errors.Is(err, errNotSetUp):
		adminError(w, http.StatusConflict, err)
		return
	case err != nil:
		adminError(w, http.StatusInternalServerError, err)
		return
	}
	msg := fmt.Sprintf("Added %s. The server records onto it within a minute.", got.Disk.Label)
	if got.Given {
		msg = fmt.Sprintf("%s is the server's now. The server records onto it within a minute.", got.Disk.Label)
	}
	adminJSON(w, http.StatusOK, map[string]any{"id": got.Disk.ID, "label": got.Disk.Label, "path": got.Disk.Path,
		"given": got.Given, "adopted": got.Adopted, "message": msg})
}

// logs returns the end of the server's log: 300 lines, or as many as ?lines=
// asks for, up to 5000.
func (t *adminTool) logs(w http.ResponseWriter, r *http.Request) {
	c, err := t.config()
	if err != nil {
		adminError(w, http.StatusConflict, err)
		return
	}
	n, _ := strconv.Atoi(r.URL.Query().Get("lines"))
	if n <= 0 || n > 5000 {
		n = 300
	}
	text, err := t.svc.Logs(c.DataDir, n)
	if err != nil {
		adminError(w, http.StatusBadGateway, err)
		return
	}
	adminJSON(w, http.StatusOK, map[string]string{"log": text})
}

// backup saves the server's settings, sealed with the passphrase, to a new
// file in the backups folder and says where it is.
func (t *adminTool) backup(w http.ResponseWriter, r *http.Request) {
	var req struct{ Passphrase string }
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<12)).Decode(&req); err != nil {
		adminError(w, http.StatusBadRequest, err)
		return
	}
	c, err := t.config()
	if err != nil {
		adminError(w, http.StatusConflict, err)
		return
	}
	data, m, err := store.BackupFolder(r.Context(), c.DataDir, req.Passphrase, api.Version)
	if errors.Is(err, store.ErrShortPhrase) {
		adminError(w, http.StatusBadRequest, err)
		return
	}
	if errors.Is(err, store.ErrBackupTooBig) {
		adminError(w, http.StatusConflict, err)
		return
	}
	if err != nil {
		adminError(w, http.StatusInternalServerError, err)
		return
	}
	dir := backupsDir(c.DataDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		adminError(w, http.StatusInternalServerError, err)
		return
	}
	name := "amax-vms-settings-" + time.Now().Format("2006-01-02-150405") + ".amaxbackup"
	if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
		adminError(w, http.StatusInternalServerError, err)
		return
	}
	adminJSON(w, http.StatusOK, map[string]any{"name": name, "path": filepath.Join(dir, name), "manifest": m})
}

// restore stages a backup, from the upload or the backups folder, and
// restarts the service, which finishes restoring it as it starts.
func (t *adminTool) restore(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		adminError(w, http.StatusBadRequest, err)
		return
	}
	c, err := t.config()
	if err != nil {
		adminError(w, http.StatusConflict, err)
		return
	}
	var data []byte
	if name := r.FormValue("name"); name != "" {
		if name != filepath.Base(name) || !strings.HasSuffix(name, ".amaxbackup") {
			adminError(w, http.StatusBadRequest, errors.New("unknown backup"))
			return
		}
		data, err = os.ReadFile(filepath.Join(backupsDir(c.DataDir), name))
	} else {
		f, _, ferr := r.FormFile("file")
		if ferr != nil {
			adminError(w, http.StatusBadRequest, errors.New("choose a backup file"))
			return
		}
		defer f.Close()
		data, err = io.ReadAll(io.LimitReader(f, store.MaxBackupSize+1))
		if err == nil && len(data) > store.MaxBackupSize {
			err = store.ErrBadBackup
		}
	}
	if err != nil {
		adminError(w, http.StatusBadRequest, err)
		return
	}
	// The Admin Tool acts as the server computer, as reset-password does.
	m, err := store.StageRestore(r.Context(), c.DataDir, data, r.FormValue("passphrase"), store.RestoredBy{Actor: "server computer", IP: "local"})
	if err != nil {
		adminError(w, http.StatusBadRequest, err)
		return
	}
	if err := t.svc.Own(filepath.Join(c.DataDir, "restore-pending")); err != nil {
		adminError(w, http.StatusInternalServerError, err)
		return
	}
	if err := t.svc.Control("restart"); err != nil {
		adminError(w, http.StatusBadGateway, fmt.Errorf("the backup is ready and is restored when the server next starts, but it could not be restarted: %w", err))
		return
	}
	adminJSON(w, http.StatusOK, map[string]any{"manifest": m})
}

// update looks up the newest release. It is only asked when the admin
// presses the button, so the tool makes no calls out by itself.
func (t *adminTool) update(w http.ResponseWriter, r *http.Request) {
	req, _ := http.NewRequestWithContext(r.Context(), http.MethodGet, latestReleaseURL, nil)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := t.http.Do(req)
	if err != nil {
		adminError(w, http.StatusBadGateway, fmt.Errorf("can't reach the release site: %w", err))
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		adminError(w, http.StatusBadGateway, fmt.Errorf("the release site answered %s", resp.Status))
		return
	}
	var rel struct {
		Tag  string `json:"tag_name"`
		URL  string `json:"html_url"`
		Date string `json:"published_at"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&rel); err != nil {
		adminError(w, http.StatusBadGateway, err)
		return
	}
	adminJSON(w, http.StatusOK, map[string]any{
		"latest": rel.Tag, "url": rel.URL, "published": rel.Date,
		"newer": newerVersion(rel.Tag, api.Version),
	})
}

// newerVersion says whether release tag a (v1.2.3) is newer than b. A
// development build is never older.
func newerVersion(a, b string) bool {
	pa, pb := versionParts(a), versionParts(b)
	if pa == nil || pb == nil {
		return false
	}
	for i := range 3 {
		if pa[i] != pb[i] {
			return pa[i] > pb[i]
		}
	}
	return false
}

func versionParts(v string) []int {
	v = strings.TrimPrefix(v, "v")
	v, _, _ = strings.Cut(v, "-")
	f := strings.Split(v, ".")
	if len(f) != 3 {
		return nil
	}
	out := make([]int, 3)
	for i, s := range f {
		n, err := strconv.Atoi(s)
		if err != nil {
			return nil
		}
		out[i] = n
	}
	return out
}

// tailFile returns the last lines of a log file, and of the one before
// it when the log has just started again.
func tailFile(path string, lines int) (string, error) {
	const maxRead = 2 << 20
	read := func(p string) ([]byte, error) {
		f, err := os.Open(p)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			return nil, err
		}
		if off := info.Size() - maxRead; off > 0 {
			f.Seek(off, io.SeekStart)
		}
		return io.ReadAll(f)
	}
	b, err := read(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("no log yet at %s", path)
	}
	if err != nil {
		return "", err
	}
	if strings.Count(string(b), "\n") < lines {
		if old, err := read(path + ".old"); err == nil {
			b = append(old, b...)
		}
	}
	all := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	if len(all) > lines {
		all = all[len(all)-lines:]
	}
	return strings.Join(all, "\n"), nil
}

// accounts lists the server's user accounts, for the password reset.
func (t *adminTool) accounts(w http.ResponseWriter, r *http.Request) {
	c, err := t.config()
	if err != nil {
		adminError(w, http.StatusConflict, err)
		return
	}
	list, err := listAccounts(r.Context(), c.DataDir)
	if errors.Is(err, errNoDatabase) {
		adminJSON(w, http.StatusOK, map[string]any{"accounts": []accountInfo{}})
		return
	}
	if err != nil {
		adminError(w, http.StatusInternalServerError, err)
		return
	}
	adminJSON(w, http.StatusOK, map[string]any{"accounts": list})
}

// resetPassword gives an account a new password and shows it once.
func (t *adminTool) resetPassword(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username      string `json:"username"`
		KeepTwoFactor bool   `json:"keep_two_factor"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<12)).Decode(&req); err != nil {
		adminError(w, http.StatusBadRequest, err)
		return
	}
	c, err := t.config()
	if err != nil {
		adminError(w, http.StatusConflict, err)
		return
	}
	password, u, err := resetAccount(r.Context(), c.DataDir, req.Username, req.KeepTwoFactor, t.svc.Own)
	if errors.Is(err, store.ErrNotFound) {
		adminError(w, http.StatusNotFound, fmt.Errorf("there is no account called %q", req.Username))
		return
	}
	if err != nil {
		adminError(w, http.StatusInternalServerError, err)
		return
	}
	adminJSON(w, http.StatusOK, map[string]any{"username": u.Username, "password": password, "two_factor": u.TwoFactor})
}
