// Adapted from MediaMTX v1.22.1 (MIT licence, Copyright (c) 2019 aler9). See LICENSE.mediamtx.
// Source: internal/playback/server.go and the handler chain of
// internal/protocols/httpp (server.go, handler_origin.go,
// handler_server_header.go, handler_filter_requests.go,
// handler_write_timeout.go).
//
// Changes: net/http instead of gin; Folders instead of path
// configurations; an Authorizer hook instead of MediaMTX's auth manager;
// "Server: amaxvms"; no trailing-slash redirect; a panic in a handler is
// left to net/http instead of ending the process.

package recordings

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Errors. Messages are MediaMTX's where it has one; returned errors wrap
// these, so use errors.Is.
var (
	ErrNotFound      = errors.New("no recording segments found")
	ErrBadPath       = errors.New("invalid path name")      // "invalid path name: <why> (<path>)"
	ErrNotConfigured = errors.New("path is not configured") // "path '<path>' is not configured"
	ErrBadFormat     = errors.New("invalid format")         // "invalid format: <format>"
)

type notConfiguredError struct{ path string }

func (e *notConfiguredError) Error() string {
	return fmt.Sprintf("path '%s' is not configured", e.path)
}

func (e *notConfiguredError) Is(target error) bool { return target == ErrNotConfigured }

func badPathError(path string, why error) error {
	return fmt.Errorf("%w: %w (%s)", ErrBadPath, why, path)
}

// Root is one recording folder. Segments are <Dir>/<path>/<name>.mp4.
type Root struct {
	ID  int64  // recording_disks.id; 0 when there is no disk list yet
	Dir string // absolute folder
}

// Unavailable is a disk that may hold some of a path's video in the asked
// range but cannot be read now.
type Unavailable struct {
	DiskID   int64
	From, To time.Time // known span of the path's video there; zero when not known
}

// Lookup is where to look for one path in one time range.
type Lookup struct {
	Roots       []Root        // in order; earlier roots win exact ties
	Unavailable []Unavailable // reported, never read
}

// Folders says which folders may hold path's segments between from and to
// (zero means open). ok is false when the path is unknown. It is called
// once per request, after authorisation. It must not touch the disks, and
// must be safe for concurrent use.
type Folders func(ctx context.Context, path string, from, to time.Time) (l Lookup, ok bool)

// FixedRoots serves every path that IsStreamPath accepts from the same
// roots, with nothing unavailable. Used by tests and by build step 3a.
func FixedRoots(roots ...Root) Folders {
	roots = slices.Clone(roots)
	return func(_ context.Context, path string, _, _ time.Time) (Lookup, bool) {
		if !IsStreamPath(path) {
			return Lookup{}, false
		}
		return Lookup{Roots: slices.Clone(roots)}, true
	}
}

// Skipped is a segment the reader left out.
type Skipped struct {
	RootID int64
	File   string // absolute path
	Reason string // "open", "header", "version" or "stalled"
	Err    error
}

// Config configures a Server.
type Config struct {
	Folders      Folders       // required
	Authorize    Authorizer    // required; used by the HTTP handler only
	Log          *slog.Logger  // nil: slog.Default()
	OnSkipped    func(Skipped) // optional; at most once per file and reason per 10 minutes; may run concurrently
	AllowOrigins []string      // nil: []string{"*"}
	ReadTimeout  time.Duration // 0: 10 s
	WriteTimeout time.Duration // 0: 10 s, per write
	RootStall    time.Duration // 0: 5 s
	ReadsPerRoot int           // 0: 8, file operations at once per root folder, across requests
}

// Defaults.
const (
	defaultReadTimeout  = 10 * time.Second
	defaultWriteTimeout = 10 * time.Second
	defaultRootStall    = 5 * time.Second
	defaultReadsPerRoot = 8

	idleTimeout     = 30 * time.Second
	shutdownTimeout = 2 * time.Second
	portRetry       = 5 * time.Second
	skipQuiet       = 10 * time.Minute
)

// maxParallelSegmentReads is the most segments one /list reads at once.
// Each read blocks an OS thread while the file is opened, therefore an
// unbounded number of reads can exhaust OS threads when storage is slow.
const maxParallelSegmentReads = 16

// Server is the recorded-video reader and its HTTP server. It is safe for
// concurrent use.
type Server struct {
	folders      Folders
	authorize    Authorizer
	log          *slog.Logger
	onSkipped    func(Skipped)
	allowOrigins []string
	readTimeout  time.Duration
	writeTimeout time.Duration
	rootStall    time.Duration
	readsPerRoot int

	// Seams for tests.
	fs         fsys
	authDelay  func() time.Duration
	retryEvery time.Duration
	now        func() time.Time

	gatesMu sync.Mutex
	gates   map[string]*rootGate

	quietMu sync.Mutex
	quiet   map[string]time.Time

	listenMu sync.Mutex
	serving  int // Serve calls running
	listen   Listening
}

// New checks c and returns a Server. It fails when Folders or Authorize
// is nil, or a duration or count is negative.
func New(c Config) (*Server, error) {
	if c.Folders == nil {
		return nil, errors.New("recordings: Folders is required")
	}
	if c.Authorize == nil {
		return nil, errors.New("recordings: Authorize is required")
	}
	if c.ReadTimeout < 0 || c.WriteTimeout < 0 || c.RootStall < 0 || c.ReadsPerRoot < 0 {
		return nil, errors.New("recordings: durations and counts cannot be negative")
	}

	s := &Server{
		folders:      c.Folders,
		authorize:    c.Authorize,
		log:          c.Log,
		onSkipped:    c.OnSkipped,
		allowOrigins: slices.Clone(c.AllowOrigins),
		readTimeout:  c.ReadTimeout,
		writeTimeout: c.WriteTimeout,
		rootStall:    c.RootStall,
		readsPerRoot: c.ReadsPerRoot,
		fs:           osFS{},
		authDelay:    randomAuthDelay,
		retryEvery:   portRetry,
		now:          time.Now,
		gates:        map[string]*rootGate{},
		quiet:        map[string]time.Time{},
	}
	if s.log == nil {
		s.log = slog.Default()
	}
	if s.allowOrigins == nil {
		s.allowOrigins = []string{"*"}
	}
	if s.readTimeout == 0 {
		s.readTimeout = defaultReadTimeout
	}
	if s.writeTimeout == 0 {
		s.writeTimeout = defaultWriteTimeout
	}
	if s.rootStall == 0 {
		s.rootStall = defaultRootStall
	}
	if s.readsPerRoot == 0 {
		s.readsPerRoot = defaultReadsPerRoot
	}
	return s, nil
}

// Handler serves GET /list, GET /get and CORS preflight, as MediaMTX's
// playback server does.
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(s.serveHTTP)
}

func (s *Server) serveHTTP(w http.ResponseWriter, r *http.Request) {
	// apply a write deadline before every write, as MediaMTX does, so a
	// long answer can be written in chunks without timing out.
	w = &writeTimeoutWriter{w: w, rc: http.NewResponseController(w), timeout: s.writeTimeout}

	// reject requests with empty paths.
	if r.URL.Path == "" || r.URL.Path[0] != '/' {
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	w.Header().Set("Server", "amaxvms")

	// Protect from unauthorized cross-origin requests.
	origin := r.Header.Get("Origin")
	if origin != "" && isOriginAllowed(origin, s.allowOrigins) {
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Vary", "Origin")
		w.Header().Set("Access-Control-Expose-Headers", headerUnavailable+", "+headerSkipped)
	}
	if r.Method == http.MethodPost {
		secFetchSite := r.Header.Get("Sec-Fetch-Site")
		if secFetchSite == "same-site" || secFetchSite == "cross-site" {
			if !isOriginAllowed(origin, s.allowOrigins) {
				w.WriteHeader(http.StatusForbidden)
				return
			}
		}
	}

	// preflight requests, on any path.
	if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
		w.Header().Set("Access-Control-Allow-Methods", "OPTIONS, GET")
		w.Header().Set("Access-Control-Allow-Headers", "Authorization")
		w.WriteHeader(http.StatusNoContent)
		return
	}

	if r.Method == http.MethodGet {
		switch r.URL.Path {
		case "/list":
			s.onList(w, r)
			return
		case "/get":
			s.onGet(w, r)
			return
		}
	}

	// gin's answer for a route it does not have.
	w.Header()["Content-Type"] = []string{"text/plain"}
	w.WriteHeader(http.StatusNotFound)
	w.Write([]byte("404 page not found")) //nolint:errcheck
}

// Serve serves on ln until ctx ends, then shuts down within 2 seconds
// and returns nil. With tlsConfig nil it serves plain HTTP (tests only);
// otherwise it uses a clone with NextProtos h2 and http/1.1.
func (s *Server) Serve(ctx context.Context, ln net.Listener, tlsConfig *tls.Config) error {
	srv := &http.Server{
		Handler:     s.Handler(),
		ReadTimeout: s.readTimeout, // applied before reading any request
		IdleTimeout: idleTimeout,   // applied after a handler has returned
		ErrorLog:    log.New(io.Discard, "", 0),
		BaseContext: func(net.Listener) context.Context { return ctx },
	}

	if tlsConfig != nil {
		cfg := tlsConfig.Clone()
		cfg.NextProtos = []string{"h2", "http/1.1"}
		srv.TLSConfig = cfg

		protocols := new(http.Protocols)
		protocols.SetHTTP1(true)
		protocols.SetHTTP2(true)
		srv.Protocols = protocols
	}

	s.noteListening(1, nil)
	var failed error
	defer func() { s.noteListening(-1, failed) }()

	errc := make(chan error, 1)
	go func() {
		if tlsConfig != nil {
			errc <- srv.ServeTLS(ln, "", "")
		} else {
			errc <- srv.Serve(ln)
		}
	}()

	select {
	case err := <-errc:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		failed = err
		return err
	case <-ctx.Done():
	}

	sctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(sctx); err != nil {
		srv.Close() //nolint:errcheck
	}
	<-errc
	return nil
}

// ListenAndServe listens on addr, retrying every 5 seconds while the port
// is taken (logged at most once a minute), then calls Serve.
func (s *Server) ListenAndServe(ctx context.Context, addr string, tlsConfig *tls.Config) error {
	s.listenMu.Lock()
	s.listen.Addr = addr
	s.listenMu.Unlock()
	var logged time.Time
	for {
		var lc net.ListenConfig
		ln, err := lc.Listen(ctx, "tcp", addr)
		if err == nil {
			s.log.Info("Recorded video server started", "address", addr, "tls", tlsConfig != nil)
			return s.Serve(ctx, ln, tlsConfig)
		}
		if ctx.Err() != nil {
			s.noteListening(0, nil)
			return nil
		}
		s.noteListening(0, err)
		if !isAddrInUse(err) {
			return err
		}
		if logged.IsZero() || s.now().Sub(logged) >= time.Minute {
			s.log.Warn("The recorded video port is in use. Trying again every few seconds.",
				"address", addr, "error", err)
			logged = s.now()
		}
		select {
		case <-ctx.Done():
			s.noteListening(0, nil)
			return nil
		case <-time.After(s.retryEvery):
		}
	}
}

// Listening is how the server's own listener is getting on, that is,
// whether recorded video can be reached (see Server.Listening).
type Listening struct {
	// Up is true while Serve serves on a listener.
	Up bool
	// Addr is the address ListenAndServe was last given.
	Addr string
	// Since is when Up last changed, or, while it is false, when the
	// server first failed to listen or serve; zero before either.
	Since time.Time
	// Err is why the server does not serve, while Up is false: the last
	// error listening on Addr (such as the port being in use, while
	// ListenAndServe waits for it) or serving. It is nil before
	// ListenAndServe has tried, and once its context has ended.
	Err error
}

// Listening reports whether the server serves recorded video on a
// listener now, and if not, why not. It is safe for concurrent use.
func (s *Server) Listening() Listening {
	s.listenMu.Lock()
	defer s.listenMu.Unlock()
	return s.listen
}

// noteListening records that a Serve call started (serving 1) or ended
// (-1, with the error it ended with), or that listening failed (0).
func (s *Server) noteListening(serving int, err error) {
	s.listenMu.Lock()
	defer s.listenMu.Unlock()
	was := s.serving > 0
	s.serving += serving
	up := s.serving > 0
	if up != was || (!up && err != nil && s.listen.Err == nil) {
		s.listen.Since = s.now()
	}
	s.listen.Up = up
	s.listen.Err = nil
	if !up {
		s.listen.Err = err
	}
}

// writeTimeoutWriter applies a write deadline before every write.
type writeTimeoutWriter struct {
	w       http.ResponseWriter
	rc      *http.ResponseController
	timeout time.Duration
}

func (w *writeTimeoutWriter) Header() http.Header {
	return w.w.Header()
}

func (w *writeTimeoutWriter) Write(p []byte) (int, error) {
	w.rc.SetWriteDeadline(time.Now().Add(w.timeout)) //nolint:errcheck
	return w.w.Write(p)
}

func (w *writeTimeoutWriter) WriteHeader(statusCode int) {
	w.rc.SetWriteDeadline(time.Now().Add(w.timeout)) //nolint:errcheck
	w.w.WriteHeader(statusCode)
}

// Flush passes a flush on to the wrapped writer.
func (w *writeTimeoutWriter) Flush() {
	if f, ok := w.w.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap lets http.ResponseController reach the wrapped writer.
func (w *writeTimeoutWriter) Unwrap() http.ResponseWriter {
	return w.w
}

// isOriginAllowed is MediaMTX's, unchanged.
func isOriginAllowed(origin string, allowOrigins []string) bool {
	// '*' allows every origin, including a missing or opaque ("null") one.
	if slices.Contains(allowOrigins, "*") {
		return true
	}

	if len(allowOrigins) == 0 {
		return false
	}

	originURL, err := url.Parse(origin)
	if err != nil || originURL.Scheme == "" {
		return false
	}

	if originURL.Port() == "" && originURL.Scheme != "" {
		switch originURL.Scheme {
		case "http":
			originURL.Host = net.JoinHostPort(originURL.Host, "80")
		case "https":
			originURL.Host = net.JoinHostPort(originURL.Host, "443")
		}
	}

	for _, o := range allowOrigins {
		allowedURL, errAllowed := url.Parse(o)
		if errAllowed != nil {
			continue
		}

		if allowedURL.Port() == "" {
			switch allowedURL.Scheme {
			case "http":
				allowedURL.Host = net.JoinHostPort(allowedURL.Host, "80")
			case "https":
				allowedURL.Host = net.JoinHostPort(allowedURL.Host, "443")
			}
		}

		if allowedURL.Scheme == originURL.Scheme &&
			allowedURL.Host == originURL.Host {
			return true
		}

		if allowedURL.Scheme == originURL.Scheme &&
			strings.Contains(allowedURL.Host, "*") {
			pattern := regexp.QuoteMeta(allowedURL.Host)
			pattern = strings.ReplaceAll(pattern, `\*\.`, `(.*\.)?`)
			pattern = strings.ReplaceAll(pattern, `\*`, `.*`)
			matched, errMatched := regexp.MatchString("^"+pattern+"$", originURL.Host)
			if errMatched == nil && matched {
				return true
			}
		}
	}

	return false
}

// apiError is MediaMTX's defs.APIError.
type apiError struct {
	Status string `json:"status"`
	Error  string `json:"error"`
}

// writeJSON writes v as gin's c.JSON does: json.Marshal (which escapes
// <, > and &), "application/json; charset=utf-8", no trailing newline.
func writeJSON(w http.ResponseWriter, status int, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	if len(w.Header()["Content-Type"]) == 0 {
		w.Header()["Content-Type"] = []string{"application/json; charset=utf-8"}
	}
	w.WriteHeader(status)
	w.Write(b) //nolint:errcheck
}

func (s *Server) writeError(w http.ResponseWriter, status int, err error) {
	s.log.Debug("Recorded video request refused", "status", status, "error", err)
	writeJSON(w, status, &apiError{Status: "error", Error: err.Error()})
}

// Headers added to MediaMTX's answers.
const (
	headerUnavailable = "Amax-Unavailable"
	headerSkipped     = "Amax-Skipped"
)

// formatUnavailable writes the Amax-Unavailable header value:
// "<disk id>" or "<disk id>;from=<RFC 3339>;to=<RFC 3339>", comma-separated.
func formatUnavailable(us []Unavailable) string {
	parts := make([]string, 0, len(us))
	for _, u := range us {
		p := strconv.FormatInt(u.DiskID, 10)
		if !u.From.IsZero() {
			p += ";from=" + u.From.UTC().Format(time.RFC3339Nano)
		}
		if !u.To.IsZero() {
			p += ";to=" + u.To.UTC().Format(time.RFC3339Nano)
		}
		parts = append(parts, p)
	}
	return strings.Join(parts, ", ")
}

func setAmaxHeaders(h http.Header, unavailable []Unavailable, skipped int) {
	if len(unavailable) != 0 {
		h.Set(headerUnavailable, formatUnavailable(unavailable))
	}
	if skipped > 0 {
		h.Set(headerSkipped, strconv.Itoa(skipped))
	}
}

// request is the state of one List, WriteClip, /list or /get.
type request struct {
	s     *Server
	roots []*rootUse

	mu          sync.Mutex
	unavailable []Unavailable
	skipped     int
}

func (s *Server) newRequest(l Lookup) *request {
	rq := &request{s: s}
	for _, u := range l.Unavailable {
		rq.addUnavailable(u)
	}

	seen := map[string]bool{}
	for _, root := range l.Roots {
		if root.Dir == "" {
			continue
		}
		dir := filepath.Clean(root.Dir)
		if seen[dir] {
			continue
		}
		seen[dir] = true
		rq.roots = append(rq.roots, &rootUse{
			rq:    rq,
			index: len(rq.roots),
			root:  root,
			dir:   dir,
			gate:  s.gate(dir),
		})
	}
	return rq
}

func (rq *request) addUnavailable(u Unavailable) {
	rq.mu.Lock()
	defer rq.mu.Unlock()
	for _, o := range rq.unavailable {
		if o.DiskID == u.DiskID && o.From.Equal(u.From) && o.To.Equal(u.To) {
			return
		}
	}
	rq.unavailable = append(rq.unavailable, u)
}

// state returns what the request found missing so far.
func (rq *request) state() ([]Unavailable, int) {
	rq.mu.Lock()
	defer rq.mu.Unlock()
	return slices.Clone(rq.unavailable), rq.skipped
}

// skip leaves a segment out and reports it.
func (rq *request) skip(seg *segment, err error) {
	reason := skipReason(err)
	if reason != "stalled" {
		rq.mu.Lock()
		rq.skipped++
		rq.mu.Unlock()
	}
	rq.s.reportSkipped(Skipped{RootID: seg.ru.root.ID, File: seg.path, Reason: reason, Err: err})
}

func skipReason(err error) string {
	var ioe *ioError
	switch {
	case errors.Is(err, errStalled):
		return "stalled"
	case errors.As(err, &ioe):
		return "open"
	case isVersionError(err):
		return "version"
	default:
		return "header"
	}
}

// reportSkipped logs a skipped segment and calls OnSkipped, at most once
// per file and reason per 10 minutes.
func (s *Server) reportSkipped(sk Skipped) {
	if !s.firstInQuiet("skip:" + sk.Reason + ":" + sk.File) {
		return
	}
	s.log.Warn("Recording segment skipped, because it cannot be read",
		"file", sk.File, "disk_id", sk.RootID, "reason", sk.Reason, "error", sk.Err)
	if s.onSkipped != nil {
		s.onSkipped(sk)
	}
}

// logRateLimited logs a warning at most once per key per 10 minutes.
func (s *Server) logRateLimited(key, msg string, args ...any) {
	if s.firstInQuiet(key) {
		s.log.Warn(msg, args...)
	}
}

func (s *Server) firstInQuiet(key string) bool {
	now := s.now()

	s.quietMu.Lock()
	defer s.quietMu.Unlock()

	if last, ok := s.quiet[key]; ok && now.Sub(last) < skipQuiet {
		return false
	}
	if len(s.quiet) >= 4096 {
		for k, t := range s.quiet {
			if now.Sub(t) >= skipQuiet {
				delete(s.quiet, k)
			}
		}
	}
	s.quiet[key] = now
	return true
}

// lookup calls Folders with the range, zero for an open end.
func (s *Server) lookup(ctx context.Context, path string, start, end *time.Time) (Lookup, bool) {
	var from, to time.Time
	if start != nil {
		from = *start
	}
	if end != nil {
		to = *end
	}
	return s.folders(ctx, path, from, to)
}
