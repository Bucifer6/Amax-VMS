package api

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

type auditPage struct {
	Entries      []store.AuditEntry `json:"entries"`
	NextBeforeID *int64             `json:"next_before_id"`
}

func getAudit(t *testing.T, ts *httptest.Server, tok string, q url.Values) (int, auditPage, []byte) {
	t.Helper()
	res, body := doAs(t, ts, tok, "GET", "/api/v1/audit?"+q.Encode(), nil)
	var page auditPage
	if res.StatusCode == http.StatusOK {
		if err := json.Unmarshal(body, &page); err != nil {
			t.Fatalf("%v: %s", err, body)
		}
	}
	return res.StatusCode, page, body
}

func actions(entries []store.AuditEntry) string {
	var out []string
	for _, e := range entries {
		out = append(out, e.Action)
	}
	return strings.Join(out, " ")
}

func TestAuditLogAPI(t *testing.T) {
	at := newAlarmTest(t)
	ts, ctx := at.ts, context.Background()
	db := at.api.Store
	for _, e := range [][3]string{
		{"sam", "alarm.acknowledge", "alarm 4 on camera 1 (Front gate)"},
		{"sam", "export", "camera 1 (Front gate) from 10:00 to 10:05"},
		{"kim", "video.live", "camera 2 (Yard), stream hi"},
	} {
		if err := db.Audit(ctx, e[0], e[1], e[2], "10.0.0.7"); err != nil {
			t.Fatal(err)
		}
	}

	// Only admins read it.
	for _, path := range []string{"/api/v1/audit", "/api/v1/audit.csv", "/api/v1/audit/settings"} {
		for _, tok := range []string{at.guard, at.op} {
			if res, _ := doAs(t, ts, tok, "GET", path, nil); res.StatusCode != http.StatusForbidden {
				t.Errorf("%s as non-admin: %d", path, res.StatusCode)
			}
		}
	}

	for name, c := range map[string]struct {
		q    url.Values
		want string
	}{
		"a user":          {url.Values{"actor": {" SAM "}}, "export alarm.acknowledge login"},
		"an action":       {url.Values{"action": {"Alarm."}}, "alarm.acknowledge"},
		"video":           {url.Values{"action": {"video."}}, "video.live"},
		"text":            {url.Values{"q": {"front GATE"}}, "export alarm.acknowledge"},
		"together":        {url.Values{"actor": {"sam"}, "q": {"gate"}, "action": {"exp"}}, "export"},
		"after now":       {url.Values{"after": {time.Now().Add(time.Hour).Format(time.RFC3339)}}, ""},
		"before a minute": {url.Values{"before": {time.Now().Add(-time.Minute).Format(time.RFC3339)}}, ""},
	} {
		code, page, body := getAudit(t, ts, token, c.q)
		if code != http.StatusOK || actions(page.Entries) != c.want || page.NextBeforeID != nil {
			t.Errorf("%s: %d %s, want %q", name, code, body, c.want)
		}
	}

	// Paging: each page says where the next starts, the last says nothing.
	_, all, _ := getAudit(t, ts, token, nil)
	if len(all.Entries) < 8 || all.NextBeforeID != nil {
		t.Fatalf("all: %+v", all)
	}
	var paged []store.AuditEntry
	q := url.Values{"limit": {"3"}}
	for pages := 0; ; pages++ {
		code, page, body := getAudit(t, ts, token, q)
		if code != http.StatusOK || len(page.Entries) == 0 || len(page.Entries) > 3 || pages > 10 {
			t.Fatalf("page %d: %d %s", pages, code, body)
		}
		paged = append(paged, page.Entries...)
		if page.NextBeforeID == nil {
			break
		}
		if *page.NextBeforeID != page.Entries[len(page.Entries)-1].ID {
			t.Fatalf("next_before_id %d, last entry %d", *page.NextBeforeID, page.Entries[len(page.Entries)-1].ID)
		}
		q.Set("before_id", fmt.Sprint(*page.NextBeforeID))
	}
	if actions(paged) != actions(all.Entries) {
		t.Errorf("paged %q\n  all %q", actions(paged), actions(all.Entries))
	}

	// A large limit gives as many as there can be, not the default.
	for i := 0; i < 250; i++ {
		db.Audit(ctx, "sam", "ptz.move", "camera 1", "10.0.0.7")
	}
	if _, page, _ := getAudit(t, ts, token, url.Values{"limit": {"5000"}}); len(page.Entries) < 250+8 || page.NextBeforeID != nil {
		t.Errorf("limit 5000: %d entries", len(page.Entries))
	}
	if _, page, _ := getAudit(t, ts, token, nil); len(page.Entries) != 200 || page.NextBeforeID == nil {
		t.Errorf("default: %d entries", len(page.Entries))
	}

	for name, c := range map[string]struct {
		q    url.Values
		want string
	}{
		"action with a space": {url.Values{"action": {"user add"}}, `such as \"user.\"`},
		"long action":         {url.Values{"action": {strings.Repeat("a", 65)}}, "start of an action"},
		"long text":           {url.Values{"q": {strings.Repeat("é", 201)}}, "at most 200 characters"},
		"long actor":          {url.Values{"actor": {strings.Repeat("a", 201)}}, "actor is at most 200"},
		"bad after":           {url.Values{"after": {"last week"}}, "after must be an RFC 3339 time"},
		"bad before":          {url.Values{"before": {"2026-12-01"}}, "before must be an RFC 3339 time"},
		"backwards":           {url.Values{"after": {"2026-12-02T00:00:00Z"}, "before": {"2026-12-01T00:00:00Z"}}, "before its end"},
		"bad before_id":       {url.Values{"before_id": {"-4"}}, "before_id must be"},
		"limit 0":             {url.Values{"limit": {"0"}}, "limit must be 1 to 1000"},
		"limit not a number":  {url.Values{"limit": {"all"}}, "limit must be 1 to 1000"},
	} {
		code, _, body := getAudit(t, ts, token, c.q)
		if code != http.StatusBadRequest || !strings.Contains(string(body), c.want) {
			t.Errorf("%s: %d %s, want %q", name, code, body, c.want)
		}
		path := "/api/v1/audit.csv?" + c.q.Encode()
		if res, body := doAs(t, ts, token, "GET", path, nil); res.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), c.want) {
			t.Errorf("%s as CSV: %d %s", name, res.StatusCode, body)
		}
	}
}

func TestAuditCSVAPI(t *testing.T) {
	at := newAlarmTest(t)
	ts, ctx := at.ts, context.Background()
	db := at.api.Store
	db.Audit(ctx, "sam", "export", "=camera 1 (Front gate)", "10.0.0.7")
	db.Audit(ctx, "sam", "alarm.note", "alarm 4", "10.0.0.7")

	res, body := doAs(t, ts, token, "GET", "/api/v1/audit.csv?actor=sam", nil)
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "text/csv; charset=utf-8" ||
		!strings.HasPrefix(res.Header.Get("Content-Disposition"), `attachment; filename="audit-`) || res.Header.Get("X-Truncated") != "" {
		t.Fatalf("csv: %d %v %s", res.StatusCode, res.Header, body)
	}
	rows, err := csv.NewReader(bytes.NewReader(body)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	// sam signed in, then the two entries, newest first.
	if len(rows) != 4 || strings.Join(rows[0], ",") != "id,at,actor,action,target,ip" ||
		rows[1][3] != "alarm.note" || rows[2][3] != "export" || rows[2][4] != "'=camera 1 (Front gate)" || rows[2][5] != "10.0.0.7" || rows[3][3] != "login" {
		t.Fatalf("rows: %q", rows)
	}
	if _, err := time.Parse(time.RFC3339, rows[1][1]); err != nil {
		t.Errorf("at: %v", err)
	}

	// The download is in the log, with what it held.
	log, _ := db.AuditLog(ctx, 1)
	if len(log) != 1 || log[0].Action != "audit.export" || log[0].Actor != "system" || log[0].Target != `3 entries: actor "sam"` {
		t.Errorf("audit: %+v", log)
	}
	doAs(t, ts, token, "GET", "/api/v1/audit.csv", nil)
	if log, _ := db.AuditLog(ctx, 1); len(log) != 1 || !strings.HasSuffix(log[0].Target, " entries: everything") {
		t.Errorf("audit of everything: %+v", log)
	}
}

func TestAuditSettingsAPI(t *testing.T) {
	at := newAlarmTest(t)
	ts := at.ts
	doAs(t, ts, token, "POST", "/api/v1/users", map[string]string{"username": "john", "password": "admin password 1", "role": "admin"})
	admin := loginAs(t, ts, "john", "admin password 1")

	res, body := doAs(t, ts, admin, "GET", "/api/v1/audit/settings", nil)
	if res.StatusCode != http.StatusOK || string(body) != `{"retention_days":365,"default_retention_days":365,"min_retention_days":30,"max_retention_days":3660}`+"\n" {
		t.Fatalf("get: %d %s", res.StatusCode, body)
	}
	for _, tok := range []string{at.guard, at.op} {
		if res, _ := doAs(t, ts, tok, "PUT", "/api/v1/audit/settings", map[string]int{"retention_days": 400}); res.StatusCode != http.StatusForbidden {
			t.Errorf("non-admin put: %d", res.StatusCode)
		}
	}
	for name, body := range map[string]any{
		"29 days":     map[string]int{"retention_days": 29},
		"negative":    map[string]int{"retention_days": -1},
		"ten years +": map[string]int{"retention_days": 3661},
		"missing":     map[string]int{},
		"not a count": map[string]string{"retention_days": "a year"},
	} {
		if res, b := doAs(t, ts, admin, "PUT", "/api/v1/audit/settings", body); res.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, res.StatusCode, b)
		}
	}

	defer func(d time.Duration) { stepUpWindow = d }(stepUpWindow)
	stepUpWindow = 0 // as if signed in long ago
	// Keeping it longer, or forever, needs nothing more.
	for _, days := range []int{730, 0} {
		res, body := doAs(t, ts, admin, "PUT", "/api/v1/audit/settings", map[string]int{"retention_days": days})
		if res.StatusCode != http.StatusOK || !strings.Contains(string(body), fmt.Sprintf(`"retention_days":%d,`, days)) {
			t.Fatalf("%d days: %d %s", days, res.StatusCode, body)
		}
		if e := at.event(t, AuditSettingsChanged); e.Data["retention_days"] != float64(days) && e.Data["retention_days"] != days {
			t.Errorf("event: %+v", e)
		}
	}
	// Keeping it for less time needs the password again.
	res, body = doAs(t, ts, admin, "PUT", "/api/v1/audit/settings", map[string]int{"retention_days": 90})
	if res.StatusCode != http.StatusForbidden || !strings.Contains(string(body), `"password_required":true`) {
		t.Fatalf("shorter without password: %d %s", res.StatusCode, body)
	}
	res, body = doAs(t, ts, admin, "PUT", "/api/v1/audit/settings", map[string]any{"retention_days": 90, "password": "admin password 1"})
	if res.StatusCode != http.StatusOK || !strings.HasPrefix(string(body), `{"retention_days":90,`) {
		t.Fatalf("shorter with password: %d %s", res.StatusCode, body)
	}
	if set, _ := at.api.Store.AuditSettings(context.Background()); set.RetentionDays != 90 {
		t.Errorf("saved: %+v", set)
	}
	log, _ := at.api.Store.AuditLog(context.Background(), 1)
	if len(log) != 1 || log[0].Action != "settings.audit" || log[0].Actor != "john" || log[0].Target != "keep the audit log 90 days, was forever" {
		t.Errorf("audit: %+v", log)
	}
}

func TestVideoAccessIsAudited(t *testing.T) {
	at := newAlarmTest(t)
	s := at.api
	auth := httptest.NewServer(s.MediaAuthHandler())
	defer auth.Close()
	ask := func(tok, action, path, query string) int {
		t.Helper()
		b, _ := json.Marshal(map[string]string{"ip": "10.0.0.9", "token": tok, "action": action, "path": path, "protocol": "hls", "query": query})
		res, err := http.Post(auth.URL, "application/json", bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	video := func() []store.AuditEntry {
		t.Helper()
		entries, _, err := s.Store.AuditEntries(context.Background(), store.AuditFilter{Action: "video."})
		if err != nil {
			t.Fatal(err)
		}
		return entries
	}
	hi, lo, yard := fmt.Sprintf("cam%d_hi", at.camA), fmt.Sprintf("cam%d_lo", at.camA), fmt.Sprintf("cam%d_hi", at.camB)

	// Watching live: one entry, however often the player asks, and for
	// either stream of the camera.
	for _, path := range []string{hi, hi, lo, hi} {
		if code := ask(at.guard, "read", path, ""); code != http.StatusOK {
			t.Fatalf("read %s: %d", path, code)
		}
	}
	got := video()
	if len(got) != 1 || got[0].Action != VideoLive || got[0].Actor != "guard" || got[0].IP != "10.0.0.9" ||
		got[0].Target != fmt.Sprintf("camera %d (cam Site A), stream hi", at.camA) {
		t.Fatalf("live: %+v", got)
	}

	// Recordings are a separate entry, with the time asked for.
	if code := ask(at.guard, "playback", hi, "path="+hi+"&start=2026-12-01T10%3A00%3A00%2B01%3A00&duration=90.5&format=fmp4"); code != http.StatusOK {
		t.Fatalf("playback: %d", code)
	}
	ask(at.guard, "playback", hi, "path="+hi)
	got = video()
	if len(got) != 2 || got[0].Action != VideoPlayback || got[0].Target != fmt.Sprintf("camera %d (cam Site A), stream hi, from 2026-12-01T09:00:00Z for 90.5 s", at.camA) {
		t.Fatalf("playback: %+v", got)
	}

	// Each user and camera is counted on its own; refused video isn't
	// recorded as watched.
	ask(at.op, "read", hi, "")
	ask(at.guard, "read", yard, "")
	if code := ask(at.limited, "read", hi, ""); code != http.StatusUnauthorized {
		t.Fatalf("limited user on another camera: %d", code)
	}
	ask("not-a-token", "read", hi, "")
	got = video()
	if len(got) != 4 || got[1].Actor != "sam" || got[0].Target != fmt.Sprintf("camera %d (cam Site B), stream hi", at.camB) {
		t.Fatalf("others: %+v", got)
	}

	// After the quiet time, watching again is recorded again.
	defer func(d time.Duration) { videoAuditEvery = d }(videoAuditEvery)
	videoAuditEvery = 0
	ask(at.guard, "read", hi, "")
	if got = video(); len(got) != 5 || got[0].Actor != "guard" || got[0].Action != VideoLive {
		t.Fatalf("again: %+v", got)
	}
}

func TestVideoAuditMemory(t *testing.T) {
	var v videoAudit
	now := time.Now()
	key := videoKey("Guard", VideoLive, "cam3_hi")
	if key != videoKey("guard", VideoLive, "cam3_lo") || key == videoKey("guard", VideoPlayback, "cam3_hi") || key == videoKey("guard", VideoLive, "cam33_hi") {
		t.Fatal("keys")
	}
	if !v.due(key, now) || v.due(key, now.Add(9*time.Minute)) || !v.due(key, now.Add(10*time.Minute)) {
		t.Error("due once every 10 minutes")
	}
	// A clock set back doesn't silence it.
	if !v.due(key, now.Add(-time.Hour)) {
		t.Error("clock set back")
	}
	// An export marks its video as seen.
	other := videoKey("sam", VideoPlayback, "cam3_hi")
	v.mark(other, now)
	if v.due(other, now.Add(time.Minute)) {
		t.Error("marked")
	}
	// Old keys are forgotten once there are many.
	for i := range maxVideoAuditKeys {
		v.due(fmt.Sprintf("k%d", i), now.Add(-time.Hour))
	}
	v.due("new", now)
	if len(v.last) > 3 {
		t.Errorf("remembers %d keys", len(v.last))
	}
}
