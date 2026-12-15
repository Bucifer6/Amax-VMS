package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// Video access audit actions, recorded by the media server's sign-in
// check.
const (
	VideoLive     = "video.live"
	VideoPlayback = "video.playback"
)

// AuditSettingsChanged tells admins' apps the audit log's retention
// changed.
const AuditSettingsChanged = "audit_settings.changed"

// auditAction is the start of an action name to filter on.
var auditAction = regexp.MustCompile(`^[a-z0-9_.]{1,64}$`)

// auditFilter reads the audit log's filters from the query: actor (the
// whole name, any case), action (the start of the action, such as
// "user."), q (text in the action, target or address), after and before
// (RFC 3339), before_id (for the next page) and limit (default 200, at
// most 1000). It writes the error and returns false when one is wrong.
func auditFilter(w http.ResponseWriter, q url.Values) (store.AuditFilter, bool) {
	bad := func(msg string) (store.AuditFilter, bool) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": msg})
		return store.AuditFilter{}, false
	}
	var f store.AuditFilter
	f.Actor = strings.TrimSpace(q.Get("actor"))
	if utf8.RuneCountInString(f.Actor) > store.MaxAuditQuery {
		return bad(fmt.Sprintf("actor is at most %d characters", store.MaxAuditQuery))
	}
	if v := strings.ToLower(strings.TrimSpace(q.Get("action"))); v != "" {
		if !auditAction.MatchString(v) {
			return bad(`action is the start of an action's name, such as "user." or "alarm."`)
		}
		f.Action = v
	}
	f.Query = strings.TrimSpace(q.Get("q"))
	if utf8.RuneCountInString(f.Query) > store.MaxAuditQuery {
		return bad(fmt.Sprintf("search for at most %d characters", store.MaxAuditQuery))
	}
	for name, dst := range map[string]*time.Time{"after": &f.After, "before": &f.Before} {
		if v := q.Get(name); v != "" {
			t, err := time.Parse(time.RFC3339Nano, v)
			if err != nil {
				return bad(name + " must be an RFC 3339 time")
			}
			*dst = t
		}
	}
	if !f.After.IsZero() && !f.Before.IsZero() && !f.After.Before(f.Before) {
		return bad("the start of the range must be before its end")
	}
	if v := q.Get("before_id"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id <= 0 {
			return bad("before_id must be an entry's id")
		}
		f.BeforeID = id
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return bad(fmt.Sprintf("limit must be 1 to %d", store.MaxAuditPage))
		}
		f.Limit = min(n, store.MaxAuditPage)
	}
	return f, true
}

// describeAuditFilter says what an audit filter picks, for the audit log.
func describeAuditFilter(f store.AuditFilter) string {
	var parts []string
	add := func(name, v string) {
		if v != "" {
			parts = append(parts, name+" "+strconv.Quote(v))
		}
	}
	add("actor", f.Actor)
	add("action", f.Action)
	add("text", f.Query)
	if !f.After.IsZero() {
		add("from", f.After.UTC().Format(time.RFC3339))
	}
	if !f.Before.IsZero() {
		add("to", f.Before.UTC().Format(time.RFC3339))
	}
	if f.BeforeID > 0 {
		add("before entry", strconv.FormatInt(f.BeforeID, 10))
	}
	if len(parts) == 0 {
		return "everything"
	}
	return strings.Join(parts, ", ")
}

// auditLog lists audit entries, newest first, with the filters
// auditFilter reads. next_before_id, when there are older entries, is
// the before_id of the next page.
func (s *Server) auditLog(w http.ResponseWriter, r *http.Request) {
	f, ok := auditFilter(w, r.URL.Query())
	if !ok {
		return
	}
	entries, more, err := s.Store.AuditEntries(r.Context(), f)
	if err != nil {
		s.internalError(w, "read audit log", err)
		return
	}
	out := map[string]any{"entries": entries}
	if more && len(entries) > 0 {
		out["next_before_id"] = entries[len(entries)-1].ID
	}
	writeJSON(w, http.StatusOK, out)
}

// auditCSV sends the audit entries the filters pick as CSV, newest
// first, at most store.MaxAuditExport of them. The download is audited.
func (s *Server) auditCSV(w http.ResponseWriter, r *http.Request) {
	f, ok := auditFilter(w, r.URL.Query())
	if !ok {
		return
	}
	f.Limit = 0
	truncated, err := s.Store.AuditTruncated(r.Context(), f)
	if err != nil {
		s.internalError(w, "read audit log", err)
		return
	}
	name := "audit-" + time.Now().In(reportZone).Format(time.DateOnly) + ".csv"
	cw := startCSV(w, name, truncated, []string{"id", "at", "actor", "action", "target", "ip"})
	n := 0
	err = s.Store.EachAudit(r.Context(), f, func(e store.AuditEntry) error {
		n++
		_ = cw.Write([]string{strconv.FormatInt(e.ID, 10), csvTime(&e.At), csvText(e.Actor), csvText(e.Action), csvText(e.Target), csvText(e.IP)})
		return cw.Error()
	})
	cw.Flush()
	if err == nil {
		err = cw.Error()
	}
	what := fmt.Sprintf("%d entries: %s", n, describeAuditFilter(f))
	if truncated {
		what += fmt.Sprintf(", cut at %d", store.MaxAuditExport)
	}
	if err != nil {
		s.Log.Warn("audit log download stopped", "err", err)
		what += ", stopped before the end"
	}
	s.audit(r, "", "audit.export", what)
}

// auditSettingsView is the audit log's retention, with its limits.
type auditSettingsView struct {
	store.AuditSettings
	DefaultRetentionDays int `json:"default_retention_days"`
	MinRetentionDays     int `json:"min_retention_days"`
	MaxRetentionDays     int `json:"max_retention_days"`
}

func newAuditSettingsView(a store.AuditSettings) auditSettingsView {
	return auditSettingsView{AuditSettings: a, DefaultRetentionDays: store.DefaultAuditRetentionDays,
		MinRetentionDays: store.MinAuditRetentionDays, MaxRetentionDays: store.MaxAuditRetentionDays}
}

// getAuditSettings returns how many days audit entries are kept, with the
// default and the shortest and longest allowed.
func (s *Server) getAuditSettings(w http.ResponseWriter, r *http.Request) {
	set, err := s.Store.AuditSettings(r.Context())
	if err != nil {
		s.internalError(w, "read audit settings", err)
		return
	}
	writeJSON(w, http.StatusOK, newAuditSettingsView(set))
}

// keepsLess reports whether a retention keeps entries for less time
// than another; 0 is forever.
func keepsLess(days, than int) bool {
	return days != 0 && (than == 0 || days < than)
}

// putAuditSettings changes how long the audit log is kept. Keeping it
// for less time needs the admin's password again, unless they signed in
// moments ago, as entries past the new time are deleted at the next
// daily prune.
func (s *Server) putAuditSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		RetentionDays *int   `json:"retention_days"`
		Password      string `json:"password"`
		Code          string `json:"code"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	if req.RetentionDays == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "retention_days is needed"})
		return
	}
	set := store.AuditSettings{RetentionDays: *req.RetentionDays}
	if err := set.Check(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	old, err := s.Store.AuditSettings(r.Context())
	if err != nil {
		s.internalError(w, "read audit settings", err)
		return
	}
	if keepsLess(set.RetentionDays, old.RetentionDays) && !s.confirmIdentity(w, r, req.Password, req.Code, "keep the audit log for less time") {
		return
	}
	if err := s.Store.SetAuditSettings(r.Context(), set); err != nil {
		s.internalError(w, "save audit settings", err)
		return
	}
	s.audit(r, "", "settings.audit", fmt.Sprintf("keep the audit log %s, was %s", retentionWords(set.RetentionDays), retentionWords(old.RetentionDays)))
	s.publish(AuditSettingsChanged, 0, map[string]any{"retention_days": set.RetentionDays})
	writeJSON(w, http.StatusOK, newAuditSettingsView(set))
}

func retentionWords(days int) string {
	if days == 0 {
		return "forever"
	}
	return fmt.Sprintf("%d days", days)
}

// videoAuditEvery is how often one user's watching of one camera is
// recorded, for each of live and recorded video: a player asks the media
// server again for every few seconds of video.
var videoAuditEvery = 10 * time.Minute

// videoAudit remembers when each user's watching was last recorded.
type videoAudit struct {
	mu   sync.Mutex
	last map[string]time.Time
}

// maxVideoAuditKeys bounds what videoAudit remembers; past it, what is
// older than videoAuditEvery is forgotten.
const maxVideoAuditKeys = 10_000

// due reports whether key should be recorded now, and if so remembers
// that it was.
func (v *videoAudit) due(key string, now time.Time) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	if t, ok := v.last[key]; ok && now.Sub(t) < videoAuditEvery && !now.Before(t) {
		return false
	}
	v.remember(key, now)
	return true
}

// mark remembers key as recorded now, for video audited another way.
func (v *videoAudit) mark(key string, now time.Time) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.remember(key, now)
}

func (v *videoAudit) remember(key string, now time.Time) {
	if v.last == nil {
		v.last = map[string]time.Time{}
	}
	if len(v.last) >= maxVideoAuditKeys {
		for k, t := range v.last {
			if now.Sub(t) >= videoAuditEvery {
				delete(v.last, k)
			}
		}
	}
	v.last[key] = now
}

func videoKey(user, action, path string) string {
	if m := mediaPathCamera.FindStringSubmatch(path); m != nil {
		path = "cam" + m[1] // one key for all a camera's streams
	}
	return strings.ToLower(user) + "\x00" + action + "\x00" + path
}

// auditVideo records that a user opened live or recorded video, at most
// once every videoAuditEvery for each camera, with the stream and, for
// recordings, the time asked for.
func (s *Server) auditVideo(ctx context.Context, p principal, action, path, query, ip string) {
	if s.Store == nil {
		return
	}
	audit := VideoLive
	if action == "playback" {
		audit = VideoPlayback
	}
	if !s.videoAudited.due(videoKey(p.Name, audit, path), time.Now()) {
		return
	}
	var target string
	if m := mediaPathCamera.FindStringSubmatch(path); m != nil {
		id, _ := strconv.ParseInt(m[1], 10, 64)
		stream := path[strings.IndexByte(path, '_')+1:]
		target = fmt.Sprintf("camera %d, stream %s", id, stream)
		if cam, err := s.Store.Camera(ctx, id); err == nil {
			target = fmt.Sprintf("camera %d (%s), stream %s", id, cam.Name, stream)
		}
	} else {
		if len(path) > 100 {
			path = path[:100]
		}
		target = "path " + strconv.Quote(path)
	}
	if audit == VideoPlayback {
		v, _ := url.ParseQuery(query)
		if start, err := time.Parse(time.RFC3339Nano, v.Get("start")); err == nil {
			target += ", from " + start.UTC().Format(time.RFC3339)
			if secs, err := strconv.ParseFloat(v.Get("duration"), 64); err == nil && secs > 0 && secs < 1e7 {
				target += fmt.Sprintf(" for %s s", strconv.FormatFloat(secs, 'f', -1, 64))
			}
		}
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), auditTimeout)
	defer cancel()
	if err := s.Store.Audit(ctx, p.Name, audit, target, ip); err != nil {
		s.Log.Error("cannot write audit log", "err", err)
	}
}
