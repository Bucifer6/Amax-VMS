package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/integrations"
	"github.com/Bucifer6/amax-vms/server/internal/rules"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// GET /api/v1/alarms/names lists each kind and source once, with its
// cameras and count, for the cameras the user may see, over the last 30
// days unless asked otherwise.
func TestAlarmNames(t *testing.T) {
	s := newCameraAPI(t)
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	ctx := context.Background()
	var ids []int64
	for i, g := range []string{"Site A", "Site A", "Site B"} {
		c := store.Camera{Name: fmt.Sprintf("cam %d", i), DeviceURL: fmt.Sprintf("http://10.0.0.%d/onvif/device_service", i+1), Group: g}
		if err := s.Store.AddCamera(ctx, &c); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, c.ID)
	}
	a1, a2, b := ids[0], ids[1], ids[2]
	now := time.Now()
	add := func(cam int64, kind, source string, ago time.Duration) {
		t.Helper()
		at := now.Add(-ago)
		if _, _, err := s.Store.StartAlarm(ctx, cam, kind, source, at); err != nil {
			t.Fatal(err)
		}
		// Ended, so the next one with the same source is a new alarm.
		if _, _, err := s.Store.EndAlarm(ctx, cam, kind, source, at.Add(time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	add(a1, "person", "Day activity", time.Hour)
	add(a1, "person", "Day activity", 2*time.Hour)
	add(a2, "person", "Day activity", 3*time.Hour)
	add(b, "person", "Day activity", 4*time.Hour)
	add(a1, "tamper", "", 5*time.Hour)
	add(b, "input", "Gate", 6*time.Hour)
	add(a1, "motion", "Old", 40*24*time.Hour) // over 30 days ago

	get := func(tok, query string) []store.AlarmName {
		t.Helper()
		res, body := doAs(t, ts, tok, "GET", "/api/v1/alarms/names"+query, nil)
		if res.StatusCode != http.StatusOK {
			t.Fatalf("names%s: %d %s", query, res.StatusCode, body)
		}
		var got struct{ Names []store.AlarmName }
		if err := json.Unmarshal(body, &got); err != nil {
			t.Fatal(err)
		}
		return got.Names
	}
	find := func(names []store.AlarmName, kind, source string) *store.AlarmName {
		for i := range names {
			if names[i].Kind == kind && names[i].Source == source {
				return &names[i]
			}
		}
		return nil
	}

	all := get(token, "")
	if len(all) != 3 {
		t.Fatalf("names: %+v", all)
	}
	day := find(all, "person", "Day activity")
	if day == nil || day.Count != 4 || !slices.Equal(day.Cameras, []int64{a1, a2, b}) || all[0].Source != "Day activity" {
		t.Errorf("most alarms first, with every camera: %+v", all)
	}
	for _, n := range all {
		if n.Origin != "camera" {
			t.Errorf("the cameras' own events: %+v", n)
		}
	}
	if n := find(all, "tamper", ""); n == nil || n.Count != 1 || !slices.Equal(n.Cameras, []int64{a1}) {
		t.Errorf("no source: %+v", all)
	}
	if find(all, "motion", "Old") != nil {
		t.Errorf("an alarm 40 days ago is listed without after: %+v", all)
	}

	// One camera.
	one := get(token, fmt.Sprintf("?camera=%d", a1))
	if n := find(one, "person", "Day activity"); len(one) != 2 || n == nil || n.Count != 2 || !slices.Equal(n.Cameras, []int64{a1}) {
		t.Errorf("camera %d: %+v", a1, one)
	}
	// A time range.
	after := url.QueryEscape(now.Add(-50 * 24 * time.Hour).Format(time.RFC3339Nano))
	before := url.QueryEscape(now.Add(-150 * time.Minute).Format(time.RFC3339Nano))
	if got := get(token, "?after="+after+"&before="+before); len(got) != 4 || find(got, "motion", "Old") == nil || find(got, "person", "Day activity").Count != 2 {
		t.Errorf("range: %+v", got)
	}

	// A viewer limited to Site A sees nothing of Site B.
	if res, body := doAs(t, ts, token, "POST", "/api/v1/users", map[string]any{"username": "guard", "password": "viewer password 1", "role": "viewer",
		"camera_access": map[string]any{"groups": []string{"Site A"}}}); res.StatusCode != http.StatusCreated {
		t.Fatalf("add user: %d %s", res.StatusCode, body)
	}
	guard := loginAs(t, ts, "guard", "viewer password 1")
	mine := get(guard, "")
	if n := find(mine, "person", "Day activity"); len(mine) != 2 || n == nil || n.Count != 3 || slices.Contains(n.Cameras, b) || find(mine, "input", "Gate") != nil {
		t.Errorf("limited user: %+v", mine)
	}
	if got := get(guard, fmt.Sprintf("?camera=%d", b)); len(got) != 0 {
		t.Errorf("limited user asking for another site's camera: %+v", got)
	}

	// At most 90 days.
	long := url.QueryEscape(now.Add(-91 * 24 * time.Hour).Format(time.RFC3339Nano))
	limit := url.QueryEscape(now.Add(-90 * 24 * time.Hour).Format(time.RFC3339Nano))
	nowQ := url.QueryEscape(now.Format(time.RFC3339Nano))
	if got := get(token, "?after="+limit+"&before="+nowQ); find(got, "motion", "Old") == nil {
		t.Errorf("90 days: %+v", got)
	}
	for _, q := range []string{"?camera=x", "?camera=0", "?after=yesterday", "?after=" + before + "&before=" + after, "?after=" + long, "?after=" + long + "&before=" + nowQ} {
		if res, body := doAs(t, ts, token, "GET", "/api/v1/alarms/names"+q, nil); res.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: %d %s", q, res.StatusCode, body)
		}
	}
	if res, _ := doAs(t, ts, "", "GET", "/api/v1/alarms/names", nil); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("no sign-in: %d", res.StatusCode)
	}
}

// Each name says where its alarms came from, so the app can list the
// camera's own events apart from a tamper point linked to the camera, the
// server's analytics, rules, doors and operators.
func TestAlarmNamesOrigin(t *testing.T) {
	s := newCameraAPI(t)
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	ctx := context.Background()
	var ids []int64
	for i := range 2 {
		c := store.Camera{Name: fmt.Sprintf("cam %d", i), DeviceURL: fmt.Sprintf("http://10.0.1.%d/onvif/device_service", i+1)}
		if err := s.Store.AddCamera(ctx, &c); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, c.ID)
	}
	fence, yard := ids[0], ids[1]
	// A tamper point on a panel, linked to the fence camera, goes off.
	in, err := s.Store.AddIntegration(ctx, store.Integration{Type: store.IntegrationHTTP, Name: "Panel", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	p, _, err := s.Store.SetPointState(ctx, in.ID, "z1", "tamper", store.PointNormal, "", time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.UpdatePoint(ctx, p.ID, "Back fence", "tamper", []int64{fence}); err != nil {
		t.Fatal(err)
	}
	if err := s.applyPoint(ctx, in.ID, integrations.Update{Key: "z1", Kind: "tamper", State: store.PointActive, At: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	// A smoke point with no camera.
	if err := s.applyPoint(ctx, in.ID, integrations.Update{Key: "z2", Kind: "smoke", State: store.PointActive, At: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-time.Hour)
	for _, a := range []struct {
		cam          int64
		kind, source string
	}{
		{fence, "tamper", ""},                // the camera's own tamper
		{yard, "tamper", "Back fence"},       // the yard camera's, named the same
		{fence, "person", "Day activity"},    // the camera's own analytics
		{fence, "motion", "server"},          // the server's motion
		{fence, "line_crossing", "Fence"},    // the server's analytics rule
		{fence, rules.AlarmKind, "Night"},    // a rule's alarm
		{fence, ManualAlarmKind, "Operator"}, // raised by hand
		{fence, "door_forced", "Back door"},  // a door
		{fence, "custom", "Elsewhere"},       // none of these
	} {
		if _, _, err := s.Store.StartAlarm(ctx, a.cam, a.kind, a.source, at); err != nil {
			t.Fatal(err)
		}
	}
	res, body := doAs(t, ts, token, "GET", "/api/v1/alarms/names", nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("names: %d %s", res.StatusCode, body)
	}
	var got struct{ Names []store.AlarmName }
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	origin := map[string]string{}
	for _, n := range got.Names {
		k := fmt.Sprintf("%s/%s/%v", n.Kind, n.Source, n.Cameras)
		if _, dup := origin[k]; dup {
			t.Errorf("%s listed twice", k)
		}
		origin[k] = n.Origin
	}
	for k, want := range map[string]string{
		fmt.Sprintf("tamper/Back fence/[%d]", fence):         "point",
		fmt.Sprintf("tamper/Back fence/[%d]", yard):          "camera",
		fmt.Sprintf("tamper//[%d]", fence):                   "camera",
		fmt.Sprintf("person/Day activity/[%d]", fence):       "camera",
		fmt.Sprintf("motion/server/[%d]", fence):             "server",
		fmt.Sprintf("line_crossing/Fence/[%d]", fence):       "server",
		fmt.Sprintf("%s/Night/[%d]", rules.AlarmKind, fence): "rule",
		fmt.Sprintf("manual/Operator/[%d]", fence):           "manual",
		fmt.Sprintf("door_forced/Back door/[%d]", fence):     "door",
		fmt.Sprintf("custom/Elsewhere/[%d]", fence):          "other",
		"smoke/z2/[]": "point",
	} {
		if origin[k] != want {
			t.Errorf("%s: origin %q, want %q (all: %v)", k, origin[k], want, origin)
		}
	}
	// One camera: the yard camera's tamper is its own.
	res, body = doAs(t, ts, token, "GET", fmt.Sprintf("/api/v1/alarms/names?camera=%d", yard), nil)
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"origin":"camera"`) || strings.Contains(string(body), `"origin":"point"`) {
		t.Errorf("yard camera: %d %s", res.StatusCode, body)
	}
}

// A rule's source names survive a save from an app that doesn't know
// them, and one that does can change or clear them.
func TestRuleSourceNamesKeptOnSave(t *testing.T) {
	s := newCameraAPI(t)
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()
	rule := func(when map[string]any) map[string]any {
		return map[string]any{"name": "Day activity by day", "enabled": true, "when": when,
			"actions": []any{map[string]any{"type": "bookmark", "note": "seen"}}}
	}
	res, body := doAs(t, ts, token, "POST", "/api/v1/rules", rule(map[string]any{"event": "alarm.started", "kinds": []string{}, "source_names": []string{" day  activity", "Day Activity", "Gate"}}))
	var saved store.Rule
	json.Unmarshal(body, &saved)
	if res.StatusCode != http.StatusCreated || !slices.Equal(saved.When.SourceNames, []string{"day activity", "Gate"}) {
		t.Fatalf("add: %d %s", res.StatusCode, body)
	}
	p := fmt.Sprintf("/api/v1/rules/%d", saved.ID)
	// An older app sends "when" without source_names.
	res, body = doAs(t, ts, token, "PUT", p, rule(map[string]any{"event": "alarm.started", "kinds": []string{"person"}}))
	json.Unmarshal(body, &saved)
	if res.StatusCode != http.StatusOK || !slices.Equal(saved.When.SourceNames, []string{"day activity", "Gate"}) || !slices.Equal(saved.When.Kinds, []string{"person"}) {
		t.Errorf("older app's save: %d %s", res.StatusCode, body)
	}
	got, err := s.Store.Rule(context.Background(), saved.ID)
	if err != nil || len(got.When.SourceNames) != 2 {
		t.Errorf("stored: %+v %v", got.When, err)
	}
	res, body = doAs(t, ts, token, "PUT", p, rule(map[string]any{"event": "alarm.started", "source_names": []string{}}))
	saved = store.Rule{}
	json.Unmarshal(body, &saved)
	if res.StatusCode != http.StatusOK || saved.When.SourceNames != nil {
		t.Errorf("clearing: %d %s", res.StatusCode, body)
	}
	// Other events have none.
	res, body = doAs(t, ts, token, "POST", "/api/v1/rules", rule(map[string]any{"event": "camera.offline", "source_names": []string{"Gate"}}))
	saved = store.Rule{}
	if res.StatusCode != http.StatusCreated || json.Unmarshal(body, &saved) != nil || saved.When.SourceNames != nil {
		t.Errorf("camera.offline: %d %s", res.StatusCode, body)
	}
	long := make([]string, 51)
	for i := range long {
		long[i] = fmt.Sprintf("n%d", i)
	}
	for _, names := range [][]string{{""}, {string(make([]rune, 101))}, long} {
		if res, body := doAs(t, ts, token, "POST", "/api/v1/rules", rule(map[string]any{"event": "alarm.ended", "source_names": names})); res.StatusCode != http.StatusBadRequest {
			t.Errorf("%d names: %d %s", len(names), res.StatusCode, body)
		}
	}
}
