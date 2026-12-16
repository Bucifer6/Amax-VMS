package api

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Bucifer6/amax-vms/server/internal/events"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// The site logs (GET /api/v1/logs) list what happened to the server and
// its devices with what users did. SystemLog writes the first part as it
// happens, from the event bus; the second is the audit log.

// listParam reads a comma-separated list from the query: each item
// trimmed, empty ones dropped.
func listParam(q url.Values, name string) []string {
	var out []string
	for _, v := range q[name] {
		for item := range strings.SplitSeq(v, ",") {
			if item = strings.TrimSpace(item); item != "" {
				out = append(out, item)
			}
		}
	}
	return out
}

// logFilter reads the site logs' filters from the query: types (server,
// device, user, access), severities (info, warning, error), sources
// (kind or kind:id, such as camera:3, server or user:sam), from and to
// (RFC 3339), q (text), before_id (the next_before_id of the page
// before) and limit (default 200, at most 1000). It writes the error and
// returns false when one is wrong.
func logFilter(w http.ResponseWriter, q url.Values) (store.LogFilter, bool) {
	bad := func(msg string) (store.LogFilter, bool) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": msg})
		return store.LogFilter{}, false
	}
	var f store.LogFilter
	for _, t := range listParam(q, "types") {
		t = strings.ToLower(t)
		if !slices.Contains(store.LogTypes, t) {
			return bad("types are " + strings.Join(store.LogTypes, ", "))
		}
		f.Types = append(f.Types, t)
	}
	for _, s := range listParam(q, "severities") {
		s = strings.ToLower(s)
		if !slices.Contains(store.LogSeverities, s) {
			return bad("severities are " + strings.Join(store.LogSeverities, ", "))
		}
		f.Severities = append(f.Severities, s)
	}
	sources := listParam(q, "sources")
	if len(sources) > store.MaxLogSources {
		return bad(fmt.Sprintf("pick at most %d sources", store.MaxLogSources))
	}
	for _, v := range sources {
		kind, id, hasID := strings.Cut(v, ":")
		kind = strings.ToLower(kind)
		if !slices.Contains(store.LogSourceKinds, kind) {
			return bad("a source is a kind (" + strings.Join(store.LogSourceKinds, ", ") + "), or a kind and an id such as camera:3 or user:sam")
		}
		src := store.LogSource{Kind: kind}
		switch {
		case !hasID:
		case kind == store.SourceUser:
			src.Name = strings.TrimSpace(id)
			if src.Name == "" || utf8.RuneCountInString(src.Name) > store.MaxLogQuery {
				return bad("user: is followed by a user's name")
			}
		default:
			n, err := strconv.ParseInt(id, 10, 64)
			if err != nil || n <= 0 {
				return bad("a source's id is a number above 0, such as camera:3")
			}
			src.ID = n
		}
		f.Sources = append(f.Sources, src)
	}
	for name, dst := range map[string]*time.Time{"from": &f.From, "to": &f.To} {
		if v := q.Get(name); v != "" {
			t, err := time.Parse(time.RFC3339Nano, v)
			if err != nil {
				return bad(name + " must be an RFC 3339 time")
			}
			*dst = t
		}
	}
	if !f.From.IsZero() && !f.To.IsZero() && !f.From.Before(f.To) {
		return bad("the start of the range must be before its end")
	}
	f.Query = strings.TrimSpace(q.Get("q"))
	if utf8.RuneCountInString(f.Query) > store.MaxLogQuery {
		return bad(fmt.Sprintf("search for at most %d characters", store.MaxLogQuery))
	}
	if v := q.Get("before_id"); v != "" {
		c, err := store.ParseLogCursor(v)
		if err != nil {
			return bad(err.Error())
		}
		f.Before = c
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return bad(fmt.Sprintf("limit must be 1 to %d", store.MaxLogPage))
		}
		f.Limit = min(n, store.MaxLogPage)
	}
	return f, true
}

// limitLogs keeps a user who is not an admin to device events of the
// cameras they may see.
func (s *Server) limitLogs(ctx context.Context, p principal, f *store.LogFilter) error {
	if p.Role.AtLeast(store.RoleAdmin) {
		return nil
	}
	only, err := s.restriction(ctx, p)
	if err != nil {
		return err
	}
	f.CamerasOnly, f.Only = true, only
	return nil
}

// describeLogFilter says what a log filter picks, for the audit log.
func describeLogFilter(f store.LogFilter) string {
	var parts []string
	if len(f.Types) > 0 {
		parts = append(parts, "types "+strings.Join(f.Types, ","))
	}
	if len(f.Severities) > 0 {
		parts = append(parts, "severities "+strings.Join(f.Severities, ","))
	}
	if len(f.Sources) > 0 {
		var srcs []string
		for _, s := range f.Sources {
			switch {
			case s.Name != "":
				srcs = append(srcs, s.Kind+":"+s.Name)
			case s.ID != 0:
				srcs = append(srcs, s.Kind+":"+strconv.FormatInt(s.ID, 10))
			default:
				srcs = append(srcs, s.Kind)
			}
		}
		parts = append(parts, "sources "+strconv.Quote(strings.Join(srcs, ",")))
	}
	if f.Query != "" {
		parts = append(parts, "text "+strconv.Quote(f.Query))
	}
	if !f.From.IsZero() {
		parts = append(parts, "from "+f.From.UTC().Format(time.RFC3339))
	}
	if !f.To.IsZero() {
		parts = append(parts, "to "+f.To.UTC().Format(time.RFC3339))
	}
	if !f.Before.IsZero() {
		parts = append(parts, "before "+f.Before.String())
	}
	if len(parts) == 0 {
		return "everything"
	}
	return strings.Join(parts, ", ")
}

// listLogs lists site log entries, newest first, with the filters
// logFilter reads. Admins see everything; operators see the device
// events of the cameras they may see. next_before_id, when there are
// older entries, is the before_id of the next page.
func (s *Server) listLogs(w http.ResponseWriter, r *http.Request) {
	f, ok := logFilter(w, r.URL.Query())
	if !ok {
		return
	}
	if err := s.limitLogs(r.Context(), who(r), &f); err != nil {
		s.internalError(w, "read cameras", err)
		return
	}
	entries, more, err := s.Store.Logs(r.Context(), f)
	if err != nil {
		s.internalError(w, "read the logs", err)
		return
	}
	out := map[string]any{"entries": entries}
	if more && len(entries) > 0 {
		out["next_before_id"] = entries[len(entries)-1].Cursor().String()
	}
	writeJSON(w, http.StatusOK, out)
}

// logsCSV sends the site log entries the filters pick as CSV, newest
// first, at most store.MaxLogExport of them. The download is audited.
func (s *Server) logsCSV(w http.ResponseWriter, r *http.Request) {
	f, ok := logFilter(w, r.URL.Query())
	if !ok {
		return
	}
	if err := s.limitLogs(r.Context(), who(r), &f); err != nil {
		s.internalError(w, "read cameras", err)
		return
	}
	f.Limit = 0
	truncated, err := s.Store.LogsTruncated(r.Context(), f)
	if err != nil {
		s.internalError(w, "read the logs", err)
		return
	}
	name := "logs-" + time.Now().In(reportZone).Format(time.DateOnly) + ".csv"
	cw := startCSV(w, name, truncated, []string{"id", "at", "type", "severity", "source_kind", "source_id", "source_name", "code", "message"})
	n := 0
	err = s.Store.EachLog(r.Context(), f, func(e store.LogEntry) error {
		n++
		id := ""
		if e.SourceID != 0 {
			id = strconv.FormatInt(e.SourceID, 10)
		}
		_ = cw.Write([]string{e.ID, csvTime(&e.At), e.Type, e.Severity, e.SourceKind, id, csvText(e.SourceName), csvText(e.Code), csvText(e.Message)})
		return cw.Error()
	})
	cw.Flush()
	if err == nil {
		err = cw.Error()
	}
	what := fmt.Sprintf("%d entries: %s", n, describeLogFilter(f))
	if truncated {
		what += fmt.Sprintf(", cut at %d", store.MaxLogExport)
	}
	if err != nil {
		s.Log.Warn("log download stopped", "err", err)
		what += ", stopped before the end"
	}
	s.audit(r, "", "logs.export", what)
}

// SystemLog writes to the site logs what happens to the server and its
// devices, as the bus announces it (see systemEvent).
type SystemLog struct {
	s      *Server
	ch     <-chan events.Event
	cancel func()
	stop   chan struct{}
	once   sync.Once
	done   chan struct{}
	host   string
	// repeats are the sources logging the same thing again and again,
	// used only by run (see logRepeatWindow).
	repeats map[repeatKey]*repeatRun
	// seq counts the events written or held, so held ones end in the
	// order they came even when the clock gives two the same time.
	seq uint64
}

// The site logs merge repeats, so a camera that keeps dropping or a disk
// that is always full can't fill them: one source writes the same thing
// at most logRepeatRows times (a disk's pruning once) in logRepeatWindow
// from the first. The rest are counted, and when the window ends the
// last of them is written once, saying how many there were.
var (
	logRepeatWindow = time.Hour
	// logRepeatCheck is how often run ends the windows that are over.
	logRepeatCheck = time.Minute
)

const logRepeatRows = 5

// repeatKey is what counts as the same thing from the same source: the
// event, the source and, for health problems and rules, which one.
type repeatKey struct {
	code, kind, sub string
	id              int64
}

// repeatRun is one source's window of repeats.
type repeatRun struct {
	start time.Time
	// rows were written; held were not, the first at first and the last
	// being last.
	rows, held int
	first      time.Time
	last       store.SystemEvent
	// lastSeq is SystemLog.seq when last came.
	lastSeq uint64
	// files and bytes add up what the held storage.pruned deleted.
	files, bytes float64
}

// systemLogQueue is how many events can wait to be written.
const systemLogQueue = 10_000

// systemLogDrain is how long Stop waits for another queued event before
// it stops.
var systemLogDrain = 200 * time.Millisecond

// StartSystemLog starts writing the site logs. It subscribes at once, so
// nothing published after it returns is missed.
func (s *Server) StartSystemLog() *SystemLog {
	ch, cancel := s.Bus.SubscribeQueue("site logs", systemLogQueue)
	host, _ := os.Hostname()
	l := &SystemLog{s: s, ch: ch, cancel: cancel, stop: make(chan struct{}), done: make(chan struct{}), host: host,
		repeats: map[repeatKey]*repeatRun{}}
	go l.run()
	return l
}

func (l *SystemLog) run() {
	defer close(l.done)
	// The repeats counted but not written yet are written on the way out.
	defer l.endRepeats(func(*repeatRun) bool { return true })
	tick := time.NewTicker(logRepeatCheck)
	defer tick.Stop()
	for {
		select {
		case e, ok := <-l.ch:
			if !ok {
				return
			}
			l.write(e)
		case <-tick.C:
			now := time.Now()
			l.endRepeats(func(r *repeatRun) bool { return r.over(now) })
		case <-l.stop:
			// What is already queued, such as server.stopping, is written
			// first.
			idle := time.NewTimer(systemLogDrain)
			defer idle.Stop()
			for {
				select {
				case e, ok := <-l.ch:
					if !ok {
						return
					}
					l.write(e)
					idle.Reset(systemLogDrain)
				case <-idle.C:
					l.cancel()
					return
				}
			}
		}
	}
}

// Stop writes the events already published, waiting at most wait, then
// stops.
func (l *SystemLog) Stop(wait time.Duration) {
	l.once.Do(func() { close(l.stop) })
	select {
	case <-l.done:
	case <-time.After(wait):
		l.cancel()
	}
}

// write writes one event, if the site logs keep it and it is not a
// repeat past the limit (see logRepeatRows).
func (l *SystemLog) write(e events.Event) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ev, ok := l.s.systemEvent(ctx, e, l.host)
	if !ok {
		return
	}
	if ev.At.IsZero() {
		ev.At = time.Now()
	}
	l.seq++
	key := repeatKey{code: ev.Code, kind: ev.SourceKind, id: ev.SourceID, sub: repeatSub(ev)}
	r := l.repeats[key]
	if r != nil && r.over(ev.At) {
		l.save(ctx, r.summary())
		r = nil
	}
	if r == nil {
		r = &repeatRun{start: ev.At}
		l.repeats[key] = r
	}
	if r.rows < repeatRows(ev.Code) {
		r.rows++
		l.save(ctx, ev)
		return
	}
	if r.held == 0 {
		r.first = ev.At
	}
	r.held++
	r.last, r.lastSeq = ev, l.seq
	if ev.Code == StoragePruned {
		files, _ := number(ev.Data["files"])
		bytes, _ := number(ev.Data["bytes"])
		r.files += files
		r.bytes += bytes
	}
}

// save writes ev to the site logs; nothing when it is empty.
func (l *SystemLog) save(ctx context.Context, ev store.SystemEvent) {
	if ev.Code == "" {
		return
	}
	if _, err := l.s.Store.AddSystemEvent(ctx, ev); err != nil {
		l.s.Log.Warn("cannot write the site logs", "event", ev.Code, "err", err)
	}
}

// endRepeats ends the windows done picks, writing what they held.
func (l *SystemLog) endRepeats(done func(*repeatRun) bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var ended []*repeatRun
	for key, r := range l.repeats {
		if done(r) {
			ended = append(ended, r)
			delete(l.repeats, key)
		}
	}
	// In the order they happened, so that of two entries in the same
	// second the later is listed first, as it would have been. The
	// clock can give two events the same time (it is coarse on
	// Windows), so the order they came in decides.
	slices.SortFunc(ended, func(a, b *repeatRun) int {
		if c := a.last.At.Compare(b.last.At); c != 0 {
			return c
		}
		return cmp.Compare(a.lastSeq, b.lastSeq)
	})
	for _, r := range ended {
		l.save(ctx, r.summary())
	}
}

// moreTimes says "1 more time" or "n more times".
func moreTimes(n int) string {
	if n == 1 {
		return "1 more time"
	}
	return fmt.Sprintf("%d more times", n)
}

// repeatRows is how many times in a window one source logs the same
// thing.
func repeatRows(code string) int {
	if code == StoragePruned {
		// A disk's guard runs every minute: the log says when it starts
		// deleting, then at most once in the window.
		return 1
	}
	return logRepeatRows
}

// repeatSub tells apart different things with the same event: health
// problems by their key, failed emails by their rule.
func repeatSub(ev store.SystemEvent) string {
	for _, k := range []string{"key", "rule"} {
		if v, ok := ev.Data[k].(string); ok && v != "" {
			return v
		}
	}
	return ""
}

// over reports whether the window has ended at now, or the clock has
// gone back past its start.
func (r *repeatRun) over(now time.Time) bool {
	return now.Sub(r.start) >= logRepeatWindow || now.Before(r.start)
}

// summary is the entry for what the window held: nothing when it held
// nothing, the event itself when it held one, and otherwise the last,
// saying how many there were (data: repeated, first_at).
func (r *repeatRun) summary() store.SystemEvent {
	if r.held == 0 {
		return store.SystemEvent{}
	}
	ev := r.last
	if r.held == 1 {
		return ev
	}
	data := make(map[string]any, len(ev.Data)+2)
	for k, v := range ev.Data {
		data[k] = v
	}
	data["repeated"] = r.held
	data["first_at"] = r.first.UTC().Format(time.RFC3339)
	ev.Data = data
	if ev.Code == StoragePruned {
		data["files"], data["bytes"] = int64(r.files), int64(r.bytes)
		ev.Message = fmt.Sprintf("The disk was full %s within an hour. %s", moreTimes(r.held), prunedWords(int(r.files), r.bytes, ev.Severity))
		return ev
	}
	ev.Message += fmt.Sprintf(" This happened %s within an hour; this is the last.", moreTimes(r.held))
	return ev
}

// prunedWords says what the storage guard deleted: early (a warning)
// when a camera keeps video for a set time, or to make space when every
// camera keeps it until the disk is full.
func prunedWords(files int, bytes float64, severity string) string {
	how := "deleted to make space"
	if severity == store.LogWarning {
		how = "deleted early"
	}
	return fmt.Sprintf("%s %s (%s).", plural(files, "old recording"), how, plainBytes(uint64(max(bytes, 0))))
}

// keepsForSetTime reports whether a camera that records keeps its video
// for a set time, so recordings the storage guard deletes go early.
// When every camera keeps video until the disk is full, the guard
// deleting the oldest is how it works.
func (s *Server) keepsForSetTime(ctx context.Context) bool {
	def := s.RetentionDays
	if s.Media != nil {
		def = s.Media.Settings().RetentionDays
	}
	cams, err := s.Store.Cameras(ctx)
	if err != nil {
		return true
	}
	if len(cams) == 0 {
		return def > 0
	}
	for _, c := range cams {
		if c.RecordingOff {
			continue
		}
		if c.RetentionDays > 0 || def > 0 {
			return true
		}
	}
	return false
}

// systemEvent says how the site logs keep an event, and false for one
// they don't: cameras going on and off line and starting and stopping
// recording (their main stream), disks full, health problems and their
// end, the server starting and stopping, email that could not be sent,
// and access systems connecting and disconnecting.
func (s *Server) systemEvent(ctx context.Context, e events.Event, host string) (store.SystemEvent, bool) {
	ev := store.SystemEvent{At: e.At, Code: e.Type, Data: e.Data, Type: store.LogServer, Severity: store.LogInfo,
		SourceKind: store.SourceServer, SourceName: host}
	if ev.SourceName == "" {
		ev.SourceName = "Server"
	}
	text := func(key string) string { v, _ := e.Data[key].(string); return v }
	switch e.Type {
	case events.CameraOnline, events.CameraOffline, events.RecordingStart, events.RecordingStop:
		// Each camera has a main and a second stream; the logs follow
		// the main one, as rules do.
		if role := text("role"); role != "" && role != "hi" {
			return ev, false
		}
		cam := s.cameraSource(ctx, &ev, e.CameraID)
		ev.Type = store.LogDevice
		switch e.Type {
		case events.CameraOnline:
			ev.Message = "Camera online."
		case events.CameraOffline:
			ev.Severity, ev.Message = store.LogError, "Camera offline."
		case events.RecordingStart:
			ev.Message = "Recording started."
		case events.RecordingStop:
			ev.Message = "Recording stopped."
			if cam != nil && !cam.RecordingOff && cam.RecordingAt(e.At) {
				ev.Severity, ev.Message = store.LogWarning, "Recording stopped while it should be recording."
			}
		}
	case StoragePruned:
		if s.keepsForSetTime(ctx) {
			ev.Severity = store.LogWarning
		}
		files, _ := number(e.Data["files"])
		bytes, _ := number(e.Data["bytes"])
		ev.Message = "The disk was full. " + prunedWords(int(files), bytes, ev.Severity)
		if id, ok := number(e.Data["disk_id"]); ok && id > 0 {
			ev.SourceKind, ev.SourceID, ev.SourceName = store.SourceDisk, int64(id), text("disk")
			if ev.SourceName == "" {
				ev.SourceName = fmt.Sprintf("Disk %d", int64(id))
			}
		}
	case HealthProblemRaised, HealthProblemResolved:
		area := text("area")
		ev.Message = text("title")
		if e.Type == HealthProblemRaised {
			ev.Severity = store.LogWarning
			if text("severity") == SeverityCritical {
				ev.Severity = store.LogError
			}
			if d := text("detail"); d != "" {
				ev.Message += ". " + d
			}
		} else {
			ev.Message = "Resolved: " + ev.Message
		}
		switch {
		case e.CameraID != 0:
			s.cameraSource(ctx, &ev, e.CameraID)
			ev.Type = store.LogDevice
		case area == store.HealthAccess:
			ev.Type = store.LogAccess
			if id, ok := number(e.Data["access_system_id"]); ok && id > 0 {
				s.accessSource(ctx, &ev, int64(id), "")
			}
		case area == store.HealthIntegrations:
			if id, ok := number(e.Data["integration_id"]); ok && id > 0 {
				ev.SourceKind, ev.SourceID, ev.SourceName = store.SourceIntegration, int64(id), fmt.Sprintf("Integration %d", int64(id))
				if in, err := s.Store.Integration(ctx, int64(id), false); err == nil {
					ev.SourceName = in.Name
				}
			}
		case area == store.HealthStorage:
			// A recording disk's problems are keyed by the disk, as
			// "storage.full:1".
			if _, id, ok := strings.Cut(text("key"), ":"); ok {
				if n, err := strconv.ParseInt(id, 10, 64); err == nil && n > 0 {
					ev.SourceKind, ev.SourceID, ev.SourceName = store.SourceDisk, n, fmt.Sprintf("Disk %d", n)
					if d, err := s.Store.RecordingDisk(ctx, n); err == nil && d.Label != "" {
						ev.SourceName = d.Label
					}
				}
			}
		}
	case events.CameraChanged:
		// The server lost a camera after changing its network settings,
		// or found a device it can't be sure is the camera.
		what := text("what")
		if what != "network_lost" && what != "network_unconfirmed" {
			return ev, false
		}
		s.cameraSource(ctx, &ev, e.CameraID)
		ev.Type, ev.Severity, ev.Code = store.LogDevice, store.LogWarning, "camera."+what
		ev.Message = text("message")
		if ev.Message == "" {
			ev.Message = "The camera did not answer after its network settings changed."
		}
	case store.RuleServerStarted:
		ev.Message = "Server started."
		if v := text("version"); v != "" {
			ev.Message = "Server started, version " + v + "."
		}
	case store.RuleServerStopping:
		ev.Message = "Server stopping."
	case store.RuleMailFailed:
		ev.Severity = store.LogError
		ev.Message = "An email could not be sent."
		if rule := text("rule"); rule != "" {
			ev.Message = fmt.Sprintf("The email from rule %q could not be sent.", rule)
		}
		if err := text("error"); err != "" {
			ev.Message += " " + err
		}
	case AccessSystemConnected, AccessSystemDisconnected:
		ev.Type = store.LogAccess
		id, _ := number(e.Data["access_system_id"])
		s.accessSource(ctx, &ev, int64(id), text("name"))
		if e.Type == AccessSystemConnected {
			ev.Message = "Connected."
			if info := text("info"); info != "" {
				ev.Message = "Connected to " + info + "."
			}
		} else {
			ev.Severity, ev.Message = store.LogWarning, "Disconnected."
			if err := text("error"); err != "" {
				ev.Message = "Disconnected: " + err
			}
		}
	default:
		return ev, false
	}
	return ev, true
}

// cameraSource makes camera id the source of ev, with its name now, and
// returns the camera, or nil when it is gone.
func (s *Server) cameraSource(ctx context.Context, ev *store.SystemEvent, id int64) *store.Camera {
	ev.SourceKind, ev.SourceID, ev.SourceName = store.SourceCamera, id, fmt.Sprintf("Camera %d", id)
	cam, err := s.Store.Camera(ctx, id)
	if err != nil {
		return nil
	}
	ev.SourceName = cam.Name
	return &cam
}

// accessSource makes access system id the source of ev, named name or,
// when that is empty, by its name now.
func (s *Server) accessSource(ctx context.Context, ev *store.SystemEvent, id int64, name string) {
	ev.SourceKind, ev.SourceID, ev.SourceName = store.SourceAccessSystem, id, name
	if name != "" {
		return
	}
	ev.SourceName = fmt.Sprintf("Access system %d", id)
	if a, err := s.Store.AccessSystem(ctx, id); err == nil {
		ev.SourceName = a.Name
	} else if !errors.Is(err, store.ErrNotFound) {
		s.Log.Debug("site logs: access system name", "err", err)
	}
}

// number reads a number from event data, which holds Go numbers when the
// event was published in the server.
func number(v any) (float64, bool) {
	switch n := v.(type) {
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case uint64:
		return float64(n), true
	case int32:
		return float64(n), true
	case uint32:
		return float64(n), true
	case float64:
		return n, true
	case float32:
		return float64(n), true
	}
	return 0, false
}
