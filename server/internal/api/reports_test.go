package api

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

func decodeReport(t *testing.T, body []byte) store.AlarmReport {
	t.Helper()
	var rep store.AlarmReport
	if err := json.Unmarshal(body, &rep); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	return rep
}

func TestAlarmReportAPI(t *testing.T) {
	at := newAlarmTest(t)
	ts := at.ts
	a := at.start(t, "gate", at.camA, "motion")
	at.start(t, "yard", at.camB, "tamper")
	if res, body := doAs(t, ts, at.op, "POST", fmt.Sprintf("/api/v1/alarms/%d/resolve", a), map[string]string{"disposition": "false_equipment"}); res.StatusCode != http.StatusOK {
		t.Fatalf("resolve: %d %s", res.StatusCode, body)
	}

	// Viewers can't see reports.
	for _, path := range []string{"/api/v1/reports/alarms", "/api/v1/reports/alarms.csv"} {
		if res, _ := doAs(t, ts, at.guard, "GET", path, nil); res.StatusCode != http.StatusForbidden {
			t.Errorf("viewer %s: %d", path, res.StatusCode)
		}
	}

	// The last 7 days by default: one bar a day, today's included.
	res, body := doAs(t, ts, at.op, "GET", "/api/v1/reports/alarms", nil)
	rep := decodeReport(t, body)
	if res.StatusCode != http.StatusOK || rep.Totals.Alarms != 2 || rep.Totals.Resolved != 1 || rep.Totals.Waiting != 1 ||
		rep.FalseAlarmRate == nil || *rep.FalseAlarmRate != 1 || len(rep.ByDay) != 8 || len(rep.ByHour) != 24 ||
		rep.Before.Sub(rep.After) != 7*24*time.Hour || len(rep.Operators) != 1 || rep.Operators[0].Username != "sam" ||
		rep.TimeToResolve.Count != 1 || rep.TimeZone == "" {
		t.Fatalf("default report: %d %s", res.StatusCode, body)
	}

	// Each filter keeps to its cameras; a limited user only ever gets theirs.
	q := func(v url.Values) string { return "/api/v1/reports/alarms?" + v.Encode() }
	for name, c := range map[string]struct {
		tok    string
		query  url.Values
		alarms int
		camera int64
	}{
		"limited user":              {at.limited, nil, 1, at.camB},
		"limited user, their group": {at.limited, url.Values{"group": {"Site B"}}, 1, at.camB},
		"limited user, other group": {at.limited, url.Values{"group": {"Site A"}}, 0, 0},
		"one camera":                {at.op, url.Values{"camera": {fmt.Sprint(at.camA)}}, 1, at.camA},
		"a group":                   {at.op, url.Values{"group": {" Site  A "}}, 1, at.camA},
		"part of a group's name":    {at.op, url.Values{"group": {"Site"}}, 0, 0},
		"camera outside the group":  {at.op, url.Values{"camera": {fmt.Sprint(at.camA)}, "group": {"Site B"}}, 0, 0},
		"a range before the alarms": {at.op, url.Values{"before": {time.Now().Add(-time.Hour).Format(time.RFC3339)}}, 0, 0},
		"a range from an hour ago":  {at.op, url.Values{"after": {time.Now().Add(-time.Hour).Format(time.RFC3339)}}, 2, 0},
		"a range in another zone":   {at.op, url.Values{"after": {time.Now().Add(-time.Hour).In(time.FixedZone("X", 3600)).Format(time.RFC3339)}}, 2, 0},
		"a full year (366 days)":    {at.op, url.Values{"after": {time.Now().AddDate(0, 0, -366).Format(time.RFC3339)}, "before": {time.Now().Format(time.RFC3339)}}, 2, 0},
		"an empty range of one day": {at.op, url.Values{"after": {"2020-01-01T00:00:00Z"}, "before": {"2020-01-02T00:00:00Z"}}, 0, 0},
	} {
		res, body := doAs(t, ts, c.tok, "GET", q(c.query), nil)
		rep := decodeReport(t, body)
		if res.StatusCode != http.StatusOK || rep.Totals.Alarms != c.alarms {
			t.Errorf("%s: %d %s", name, res.StatusCode, body)
			continue
		}
		if c.camera != 0 && (len(rep.TopCameras) != 1 || rep.TopCameras[0].CameraID != c.camera) {
			t.Errorf("%s: top cameras %+v", name, rep.TopCameras)
		}
		if c.alarms == 0 && (len(rep.TopCameras) != 0 || rep.ByKind == nil || len(rep.ByHour) != 24 || len(rep.ByDay) == 0) {
			t.Errorf("%s: empty report %s", name, body)
		}
	}
	if _, body := doAs(t, ts, at.op, "GET", q(url.Values{"camera": {fmt.Sprint(at.camA)}, "group": {"Site A"}}), nil); !strings.Contains(string(body), `"camera_id":1,"group":"Site A"`) {
		t.Errorf("the report doesn't say what it covers: %s", body)
	}

	for name, c := range map[string]struct {
		tok   string
		query url.Values
		code  int
		want  string
	}{
		"bad after":         {at.op, url.Values{"after": {"yesterday"}}, 400, "after must be an RFC 3339 time"},
		"bad before":        {at.op, url.Values{"before": {"2026-13-01"}}, 400, "before must be an RFC 3339 time"},
		"backwards":         {at.op, url.Values{"after": {"2026-12-02T00:00:00Z"}, "before": {"2026-12-01T00:00:00Z"}}, 400, "before its end"},
		"no time at all":    {at.op, url.Values{"after": {"2026-12-01T00:00:00Z"}, "before": {"2026-12-01T00:00:00Z"}}, 400, "before its end"},
		"over 366 days":     {at.op, url.Values{"after": {"2025-01-01T00:00:00Z"}, "before": {"2026-01-03T00:00:00Z"}}, 400, "at most 366 days"},
		"bad camera":        {at.op, url.Values{"camera": {"gate"}}, 400, "invalid camera"},
		"camera 0":          {at.op, url.Values{"camera": {"0"}}, 400, "invalid camera"},
		"no such camera":    {at.op, url.Values{"camera": {"999"}}, 404, "camera not found"},
		"camera not theirs": {at.limited, url.Values{"camera": {fmt.Sprint(at.camA)}}, 404, "camera not found"},
		"bad group":         {at.op, url.Values{"group": {"Site A//Gate"}}, 400, "names separated by"},
		"bad range for CSV": {at.op, url.Values{"after": {"soon"}, "csv": {"1"}}, 400, "RFC 3339"},
	} {
		path := q(c.query)
		if c.query.Get("csv") != "" {
			path = strings.Replace(path, "/alarms?", "/alarms.csv?", 1)
		}
		res, body := doAs(t, ts, c.tok, "GET", path, nil)
		if res.StatusCode != c.code || !strings.Contains(string(body), c.want) {
			t.Errorf("%s: %d %s, want %d %q", name, res.StatusCode, body, c.code, c.want)
		}
	}
}

func TestAlarmReportCSV(t *testing.T) {
	at := newAlarmTest(t)
	ts := at.ts
	ctx := context.Background()
	a := at.start(t, "gate", at.camA, "motion")
	b := at.start(t, "yard", at.camB, "tamper")
	if res, body := doAs(t, ts, at.op, "POST", fmt.Sprintf("/api/v1/alarms/%d/resolve", a), map[string]string{"disposition": "genuine"}); res.StatusCode != http.StatusOK {
		t.Fatalf("resolve: %d %s", res.StatusCode, body)
	}
	// A name that a spreadsheet would run as a formula.
	name := "=HYPERLINK(\"http://x\")"
	if _, err := at.api.Store.UpdateCamera(ctx, at.camB, store.CameraUpdate{Name: &name}); err != nil {
		t.Fatal(err)
	}

	res, body := doAs(t, ts, at.op, "GET", "/api/v1/reports/alarms.csv", nil)
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "text/csv; charset=utf-8" ||
		!strings.HasPrefix(res.Header.Get("Content-Disposition"), `attachment; filename="alarms-`) || res.Header.Get("X-Truncated") != "" {
		t.Fatalf("csv: %d %v %s", res.StatusCode, res.Header, body)
	}
	rows, err := csv.NewReader(strings.NewReader(string(body))).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 || strings.Join(rows[0], ",") != "id,started,ended,camera_id,camera,kind,priority,acked_at,acked_by,resolved_at,resolved_by,disposition,escalations,seconds_to_ack,seconds_to_resolve" {
		t.Fatalf("rows: %q", rows)
	}
	// Newest first: the yard's alarm started after the gate's.
	yard, gate := rows[1], rows[2]
	if yard[0] != fmt.Sprint(b) || yard[4] != "'"+name || yard[5] != "tamper" || yard[6] != "3" || yard[7] != "" || yard[13] != "" {
		t.Errorf("yard row: %q", yard)
	}
	if gate[0] != fmt.Sprint(a) || gate[3] != fmt.Sprint(at.camA) || gate[4] != "cam Site A" || gate[8] != "sam" || gate[10] != "sam" ||
		gate[11] != "genuine" || gate[12] != "0" || gate[13] == "" || gate[14] == "" {
		t.Errorf("gate row: %q", gate)
	}
	if _, err := time.Parse(time.RFC3339, gate[1]); err != nil {
		t.Errorf("started: %v", err)
	}

	// The download is in the audit log, with what it covered.
	log, _ := at.api.Store.AuditLog(ctx, 5)
	if len(log) == 0 || log[0].Action != "report.alarms.export" || log[0].Actor != "sam" || !strings.HasPrefix(log[0].Target, "2 alarms from ") {
		t.Errorf("audit: %+v", log)
	}

	// A limited user's download holds only their cameras, and says so.
	_, body = doAs(t, ts, at.limited, "GET", "/api/v1/reports/alarms.csv", nil)
	if rows, _ := csv.NewReader(strings.NewReader(string(body))).ReadAll(); len(rows) != 2 || rows[1][0] != fmt.Sprint(b) {
		t.Errorf("limited rows: %q", rows)
	}
	if log, _ := at.api.Store.AuditLog(ctx, 1); len(log) == 0 || !strings.HasSuffix(log[0].Target, "the user's cameras") || log[0].Actor != "kim" {
		t.Errorf("limited audit: %+v", log)
	}
}

func TestCSVText(t *testing.T) {
	for in, want := range map[string]string{
		"": "", "Gate": "Gate", "=1+1": "'=1+1", "+44": "'+44", "-2": "'-2", "@SUM(A1)": "'@SUM(A1)", "\tx": "'\tx", "a=b": "a=b",
	} {
		if got := csvText(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
