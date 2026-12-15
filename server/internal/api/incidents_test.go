package api

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

func decodeIncident(t *testing.T, body []byte) incidentView {
	t.Helper()
	var v incidentView
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	return v
}

func decodeItem(t *testing.T, body []byte) store.IncidentItem {
	t.Helper()
	var it store.IncidentItem
	if err := json.Unmarshal(body, &it); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	return it
}

// incident creates an incident as tok and returns it.
func (at *alarmTest) incident(t *testing.T, tok string, body map[string]any) incidentView {
	t.Helper()
	res, b := doAs(t, at.ts, tok, "POST", "/api/v1/incidents", body)
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("create incident: %d %s", res.StatusCode, b)
	}
	return decodeIncident(t, b)
}

func TestCreateIncidentAPI(t *testing.T) {
	at := newAlarmTest(t)
	ts := at.ts
	fence := at.start(t, "Fence", at.camA, "intruder")
	fire := at.start(t, "Gate", at.camB, "fire")

	if res, _ := doAs(t, ts, at.guard, "POST", "/api/v1/incidents", map[string]any{"title": "x"}); res.StatusCode != http.StatusForbidden {
		t.Fatalf("viewer create: %d", res.StatusCode)
	}
	for name, c := range map[string]struct {
		tok  string
		body any
		want string
	}{
		"no title":     {at.op, map[string]any{"title": " "}, "title of 1 to 200"},
		"two lines":    {at.op, map[string]any{"title": "a\nb"}, "on one line"},
		"priority":     {at.op, map[string]any{"title": "x", "priority": 5}, "1 (low) to 4"},
		"bad alarm id": {at.op, map[string]any{"title": "x", "alarm_ids": []int64{0}}, "invalid alarm id"},
		"no alarm":     {at.op, map[string]any{"title": "x", "alarm_ids": []int64{999}}, "no such alarm: 999"},
		"hidden alarm": {at.limited, map[string]any{"title": "x", "alarm_ids": []int64{fence}}, fmt.Sprintf("no such alarm: %d", fence)},
		"too many":     {at.op, map[string]any{"title": "x", "alarm_ids": make([]int64, MaxIncidentAlarms+1)}, "up to 200 alarms"},
		"not JSON":     {at.op, "x", "invalid JSON"},
	} {
		if res, b := doAs(t, ts, c.tok, "POST", "/api/v1/incidents", c.body); res.StatusCode != http.StatusBadRequest || !strings.Contains(string(b), c.want) {
			t.Errorf("%s: %d %s", name, res.StatusCode, b)
		}
	}

	// Left out, the priority is the most urgent alarm's.
	v := at.incident(t, at.op, map[string]any{"title": "Break-in at the yard", "summary": "Two people", "alarm_ids": []int64{fence, fire, fence}})
	if v.ID == 0 || v.Status != store.IncidentOpen || v.Owner != "sam" || v.CreatedBy != "sam" || v.Priority != store.PriorityCritical ||
		v.ItemCount != 2 || len(v.Items) != 2 || v.Summary != "Two people" {
		t.Fatalf("created: %+v", v)
	}
	for _, it := range v.Items {
		if it.Type != store.IncidentAlarm || it.Alarm == nil || it.BookmarkID == 0 || it.AddedBy != "sam" || it.CameraName == "" {
			t.Fatalf("alarm item: %+v", it)
		}
	}
	if e := at.event(t, BookmarkAdded); e.Data["note"] != fmt.Sprintf("Incident #%d: Break-in at the yard", v.ID) {
		t.Fatalf("bookmark event: %+v", e)
	}
	e := at.event(t, IncidentCreated)
	if e.Data["incident_id"] != v.ID || e.Data["by"] != "sam" || e.Data["priority"] != store.PriorityCritical ||
		!slices.Equal(e.Data["cameras"].([]int64), []int64{at.camA, at.camB}) || e.CameraID != 0 {
		t.Fatalf("created event: %+v", e)
	}
	if v := at.incident(t, at.op2, map[string]any{"title": "Lost keys"}); v.Priority != store.PriorityNormal || len(v.Items) != 0 || v.Items == nil {
		t.Fatalf("no alarms: %+v", v)
	}
	_, b := doAs(t, ts, token, "GET", "/api/v1/audit", nil)
	if !strings.Contains(string(b), fmt.Sprintf(`"action":"incident.create","target":"%d: Break-in at the yard (2 alarms)"`, v.ID)) {
		t.Fatalf("audit: %s", b)
	}
}

func TestListAndScopeIncidentsAPI(t *testing.T) {
	at := newAlarmTest(t)
	ts := at.ts
	yard := at.incident(t, at.op, map[string]any{"title": "Fence cut", "alarm_ids": []int64{at.start(t, "Fence", at.camA, "intruder")}})
	keys := at.incident(t, at.op, map[string]any{"title": "Lost keys"})
	gate := at.incident(t, at.op, map[string]any{"title": "Fire at the gate", "alarm_ids": []int64{at.start(t, "Gate", at.camB, "fire")}})
	if res, b := doAs(t, ts, at.op, "POST", fmt.Sprintf("/api/v1/incidents/%d/items", gate.ID),
		map[string]any{"type": "clip", "camera_id": at.camA, "at": time.Now().Add(-time.Hour), "end_at": time.Now().Add(-50 * time.Minute)}); res.StatusCode != http.StatusCreated {
		t.Fatalf("clip: %d %s", res.StatusCode, b)
	}

	list := func(tok, query string) []store.Incident {
		t.Helper()
		res, b := doAs(t, ts, tok, "GET", "/api/v1/incidents"+query, nil)
		var got struct{ Incidents []store.Incident }
		if err := json.Unmarshal(b, &got); err != nil || res.StatusCode != http.StatusOK || got.Incidents == nil {
			t.Fatalf("list %s: %d %s", query, res.StatusCode, b)
		}
		return got.Incidents
	}
	ids := func(l []store.Incident) []int64 {
		var out []int64
		for _, in := range l {
			out = append(out, in.ID)
		}
		return out
	}
	// Viewers read them, the most recently changed first.
	if got := ids(list(at.guard, "")); !slices.Equal(got, []int64{gate.ID, keys.ID, yard.ID}) {
		t.Errorf("all: %v", got)
	}
	if got := ids(list(at.guard, "?q=FIRE&status=open")); !slices.Equal(got, []int64{gate.ID}) {
		t.Errorf("search: %v", got)
	}
	if got := list(at.guard, "?status=closed"); len(got) != 0 {
		t.Errorf("closed: %v", got)
	}
	for _, q := range []string{"?status=pending", "?q=" + strings.Repeat("x", 201)} {
		if res, _ := doAs(t, ts, at.guard, "GET", "/api/v1/incidents"+q, nil); res.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: %d", q[:12], res.StatusCode)
		}
	}

	// Kim sees only Site B: incidents about it, with only its items, and
	// ones with nothing about a camera.
	got := list(at.limited, "")
	if !slices.Equal(ids(got), []int64{gate.ID, keys.ID}) || got[0].ItemCount != 1 {
		t.Fatalf("limited list: %+v", got)
	}
	res, b := doAs(t, ts, at.limited, "GET", fmt.Sprintf("/api/v1/incidents/%d", gate.ID), nil)
	if v := decodeIncident(t, b); res.StatusCode != http.StatusOK || len(v.Items) != 1 || v.Items[0].CameraID != at.camB || v.ItemCount != 1 {
		t.Fatalf("limited view: %d %s", res.StatusCode, b)
	}
	for _, path := range []string{fmt.Sprintf("/api/v1/incidents/%d", yard.ID), "/api/v1/incidents/999"} {
		if res, b := doAs(t, ts, at.limited, "GET", path, nil); res.StatusCode != http.StatusNotFound || !strings.Contains(string(b), "no such incident") {
			t.Errorf("hidden %s: %d %s", path, res.StatusCode, b)
		}
	}
	if res, _ := doAs(t, ts, at.limited, "GET", "/api/v1/incidents/x", nil); res.StatusCode != http.StatusBadRequest {
		t.Errorf("bad id: %d", res.StatusCode)
	}
	if res, _ := doAs(t, ts, at.limited, "POST", fmt.Sprintf("/api/v1/incidents/%d/items", yard.ID), map[string]any{"type": "note", "text": "x"}); res.StatusCode != http.StatusNotFound {
		t.Errorf("note on a hidden incident: %d", res.StatusCode)
	}
}

func TestIncidentEventsFollowCameras(t *testing.T) {
	at := newAlarmTest(t)
	kim := openStream(t, at.ts, at.limited)
	guard := openStream(t, at.ts, at.guard)
	at.incident(t, at.op, map[string]any{"title": "Fence cut", "alarm_ids": []int64{at.start(t, "Fence", at.camA, "intruder")}})
	keys := at.incident(t, at.op, map[string]any{"title": "Lost keys"})
	fire := at.incident(t, at.op, map[string]any{"title": "Fire", "alarm_ids": []int64{at.start(t, "Gate", at.camB, "fire")}})
	add := func(id int64, body map[string]any) {
		t.Helper()
		if res, b := doAs(t, at.ts, at.op, "POST", fmt.Sprintf("/api/v1/incidents/%d/items", id), body); res.StatusCode != http.StatusCreated {
			t.Fatalf("add: %d %s", res.StatusCode, b)
		}
	}
	from := time.Now().Add(-time.Hour)
	// Kim could see the incident before the camera A clip, so she hears
	// of it; once it is about camera A only, she doesn't.
	add(keys.ID, map[string]any{"type": "clip", "camera_id": at.camA, "at": from, "end_at": from.Add(time.Minute)})
	add(keys.ID, map[string]any{"type": "note", "text": "Keys were in the van"})
	add(fire.ID, map[string]any{"type": "clip", "camera_id": at.camB, "at": from, "end_at": from.Add(time.Minute)})
	if got := readEvents(t, kim, 6); !slices.Equal(got, []string{IncidentCreated, BookmarkAdded, IncidentCreated, IncidentChanged, BookmarkAdded, IncidentChanged}) {
		t.Errorf("kim: %v", got)
	}
	if got := readEvents(t, guard, 10); !slices.Equal(got, []string{BookmarkAdded, IncidentCreated, IncidentCreated, BookmarkAdded, IncidentCreated,
		BookmarkAdded, IncidentChanged, IncidentChanged, BookmarkAdded, IncidentChanged}) {
		t.Errorf("guard: %v", got)
	}
}

// readIncidentEvents returns the next n incident events on an SSE
// stream, as sent.
func readIncidentEvents(t *testing.T, res *http.Response, n int) []map[string]any {
	t.Helper()
	got := make(chan map[string]any)
	go func() {
		sc := bufio.NewScanner(res.Body)
		for sc.Scan() {
			if b, ok := strings.CutPrefix(sc.Text(), "data: "); ok && strings.Contains(b, `"type":"incident.`) {
				var e map[string]any
				json.Unmarshal([]byte(b), &e)
				got <- e
			}
		}
		close(got)
	}()
	var out []map[string]any
	timeout := time.After(2 * time.Second)
	for len(out) < n {
		select {
		case e, ok := <-got:
			if !ok {
				return out
			}
			out = append(out, e)
		case <-timeout:
			return out
		}
	}
	return out
}

// Someone limited to some cameras hears of the incidents they can see,
// but nothing of the cameras they can't (review F7).
func TestIncidentEventsHideOtherCameras(t *testing.T) {
	at := newAlarmTest(t)
	kim := openStream(t, at.ts, at.limited)
	fire := at.incident(t, at.op, map[string]any{"title": "Fire", "alarm_ids": []int64{at.start(t, "Gate", at.camB, "fire")}})
	from := time.Now().Add(-time.Hour)
	for _, cam := range []int64{at.camA, at.camB} {
		body := map[string]any{"type": "clip", "camera_id": cam, "at": from, "end_at": from.Add(time.Minute)}
		if res, b := doAs(t, at.ts, at.op, "POST", fmt.Sprintf("/api/v1/incidents/%d/items", fire.ID), body); res.StatusCode != http.StatusCreated {
			t.Fatalf("add: %d %s", res.StatusCode, b)
		}
	}
	// An incident about an alarm with no camera is for her too.
	panic := at.incident(t, at.op, map[string]any{"title": "Panic", "alarm_ids": []int64{at.start(t, "Panel", 0, "panic")}})
	got := readIncidentEvents(t, kim, 4)
	if len(got) != 4 {
		t.Fatalf("events: %v", got)
	}
	data := func(i int) map[string]any { d, _ := got[i]["data"].(map[string]any); return d }
	cams := func(i int) string { return fmt.Sprint(data(i)["cameras"]) }
	camB := fmt.Sprintf("[%d]", at.camB)
	if got[0]["type"] != IncidentCreated || cams(0) != camB {
		t.Errorf("created: %v", got[0])
	}
	// The clip on camera A is only a change to the incident.
	if d := data(1); got[1]["type"] != IncidentChanged || d["change"] != changeEdited || d["item_id"] != nil || d["item_type"] != nil || d["item_camera_id"] != nil || cams(1) != camB {
		t.Errorf("clip on camera A: %v", got[1])
	}
	if d := data(2); d["change"] != changeItemAdded || d["item_type"] != "clip" || d["item_camera_id"] != float64(at.camB) || cams(2) != camB {
		t.Errorf("clip on camera B: %v", got[2])
	}
	if d := data(3); got[3]["type"] != IncidentCreated || d["incident_id"] != float64(panic.ID) || cams(3) != "[0]" {
		t.Errorf("incident about an alarm with no camera: %v", got[3])
	}
	// Someone who sees every camera gets them all.
	v := at.incident(t, at.op, map[string]any{"title": "Both", "alarm_ids": []int64{at.start(t, "Fence", at.camA, "intruder"), at.start(t, "Yard", at.camB, "intruder")}})
	e := at.event(t, IncidentCreated)
	for e.Data["incident_id"] != v.ID {
		e = at.event(t, IncidentCreated)
	}
	if fmt.Sprint(e.Data["cameras"]) != fmt.Sprintf("[%d %d]", at.camA, at.camB) {
		t.Errorf("unlimited: %v", e.Data)
	}
}

func TestIncidentItemsAPI(t *testing.T) {
	at := newAlarmTest(t)
	ts := at.ts
	ctx := context.Background()
	fence := at.start(t, "Fence", at.camA, "intruder")
	fire := at.start(t, "Gate", at.camB, "fire")
	v := at.incident(t, at.op, map[string]any{"title": "Break-in", "alarm_ids": []int64{fire}})
	path := fmt.Sprintf("/api/v1/incidents/%d/items", v.ID)
	add := func(tok string, body any) (int, []byte) {
		t.Helper()
		res, b := doAs(t, ts, tok, "POST", path, body)
		return res.StatusCode, b
	}
	if code, _ := add(at.guard, map[string]any{"type": "note", "text": "x"}); code != http.StatusForbidden {
		t.Fatalf("viewer add: %d", code)
	}

	code, b := add(at.op2, map[string]any{"type": "alarm", "ref_id": fence, "text": "Same people?"})
	it := decodeItem(t, b)
	if code != http.StatusCreated || it.RefID != fence || it.CameraID != at.camA || it.Alarm == nil || it.Alarm.Kind != "intruder" ||
		it.BookmarkID == 0 || it.Text != "Same people?" || it.AddedBy != "alex" {
		t.Fatalf("alarm: %d %s", code, b)
	}
	if e := at.event(t, IncidentChanged); e.Data["change"] != changeItemAdded || e.Data["item_id"] != it.ID || e.Data["item_type"] != "alarm" {
		t.Fatalf("changed event: %+v", e)
	}
	res, b := doAs(t, ts, at.op, "POST", "/api/v1/bookmarks", map[string]any{"camera_id": at.camB, "start": time.Now().Add(-time.Hour), "note": "Van at the gate"})
	var mark store.Bookmark
	json.Unmarshal(b, &mark)
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("bookmark: %d %s", res.StatusCode, b)
	}
	if code, b := add(at.op, map[string]any{"type": "bookmark", "ref_id": mark.ID}); code != http.StatusCreated || decodeItem(t, b).Bookmark == nil {
		t.Fatalf("bookmark item: %d %s", code, b)
	}
	sha := strings.Repeat("0f", 32)
	exp := store.Export{CameraID: at.camB, CameraName: "cam Site B", Start: time.Now().Add(-2 * time.Hour), End: time.Now().Add(-110 * time.Minute), Stream: "hi", Bytes: 2048, SHA256: sha, By: "sam", At: time.Now()}
	if err := at.api.Store.AddExport(ctx, &exp); err != nil {
		t.Fatal(err)
	}
	if code, b := add(at.op, map[string]any{"type": "export", "sha256": strings.ToUpper(sha)}); code != http.StatusCreated || decodeItem(t, b).Export == nil || decodeItem(t, b).Export.SHA256 != sha {
		t.Fatalf("export item: %d %s", code, b)
	}
	from := time.Now().Add(-3 * time.Hour).Truncate(time.Second)
	code, b = add(at.op, map[string]any{"type": "clip", "camera_id": at.camB, "at": from, "end_at": from.Add(10 * time.Minute)})
	if clip := decodeItem(t, b); code != http.StatusCreated || clip.BookmarkID == 0 || !clip.At.Equal(from) || clip.CameraName != "cam Site B" {
		t.Fatalf("clip: %d %s", code, b)
	}
	if code, b := add(at.op2, map[string]any{"type": "note", "text": "Police on the way"}); code != http.StatusCreated || decodeItem(t, b).Text != "Police on the way" {
		t.Fatalf("note: %d %s", code, b)
	}

	for name, c := range map[string]struct {
		tok   string
		body  any
		code  int
		error string
	}{
		"same alarm":      {at.op, map[string]any{"type": "alarm", "ref_id": fire}, http.StatusConflict, "that alarm is already in the incident"},
		"same bookmark":   {at.op, map[string]any{"type": "bookmark", "ref_id": mark.ID}, http.StatusConflict, "that bookmark is already"},
		"same export":     {at.op, map[string]any{"type": "export", "sha256": sha}, http.StatusConflict, "that export is already"},
		"no alarm":        {at.op, map[string]any{"type": "alarm"}, http.StatusBadRequest, "choose an alarm"},
		"missing alarm":   {at.op, map[string]any{"type": "alarm", "ref_id": 999}, http.StatusBadRequest, "no such alarm"},
		"hidden alarm":    {at.limited, map[string]any{"type": "alarm", "ref_id": fence}, http.StatusBadRequest, "no such alarm"},
		"missing mark":    {at.op, map[string]any{"type": "bookmark", "ref_id": 999}, http.StatusBadRequest, "no such bookmark"},
		"bad hash":        {at.op, map[string]any{"type": "export", "sha256": "abc"}, http.StatusBadRequest, "64 hexadecimal"},
		"unknown hash":    {at.op, map[string]any{"type": "export", "sha256": strings.Repeat("1a", 32)}, http.StatusBadRequest, "no export with that SHA-256"},
		"clip no times":   {at.op, map[string]any{"type": "clip", "camera_id": at.camB}, http.StatusBadRequest, "needs a camera_id"},
		"clip camera":     {at.limited, map[string]any{"type": "clip", "camera_id": at.camA, "at": from, "end_at": from.Add(time.Minute)}, http.StatusBadRequest, "camera not found"},
		"clip backwards":  {at.op, map[string]any{"type": "clip", "camera_id": at.camB, "at": from, "end_at": from.Add(-time.Minute)}, http.StatusBadRequest, "1 second to 24 hours"},
		"clip too long":   {at.op, map[string]any{"type": "clip", "camera_id": at.camB, "at": from.Add(-25 * time.Hour), "end_at": from}, http.StatusBadRequest, "1 second to 24 hours"},
		"clip in future":  {at.op, map[string]any{"type": "clip", "camera_id": at.camB, "at": time.Now(), "end_at": time.Now().Add(time.Hour)}, http.StatusBadRequest, "in the future"},
		"empty note":      {at.op, map[string]any{"type": "note", "text": " "}, http.StatusBadRequest, "a note is 1 to 2000"},
		"long comment":    {at.op, map[string]any{"type": "alarm", "ref_id": fence, "text": strings.Repeat("x", 2001)}, http.StatusBadRequest, "a note is 1 to 2000"},
		"unknown type":    {at.op, map[string]any{"type": "file"}, http.StatusBadRequest, "type must be alarm, bookmark, export, clip or note"},
		"not JSON":        {at.op, "x", http.StatusBadRequest, "invalid JSON"},
		"missing inciden": {at.op, map[string]any{"type": "note", "text": "x"}, http.StatusNotFound, "no such incident"},
	} {
		p := path
		if name == "missing inciden" {
			p = "/api/v1/incidents/999/items"
		}
		res, b := doAs(t, ts, c.tok, "POST", p, c.body)
		if res.StatusCode != c.code || !strings.Contains(string(b), c.error) {
			t.Errorf("%s: %d %s", name, res.StatusCode, b)
		}
	}
	// Kim may add a note to an incident she can see.
	code, b = add(at.limited, map[string]any{"type": "note", "text": "Seen from the gate"})
	kimNote := decodeItem(t, b)
	if code != http.StatusCreated {
		t.Fatalf("kim's note: %d %s", code, b)
	}

	// A bookmark an incident holds can't be removed, even by an admin.
	res, b = doAs(t, ts, token, "DELETE", fmt.Sprintf("/api/v1/bookmarks/%d", mark.ID), nil)
	if res.StatusCode != http.StatusConflict || !strings.Contains(string(b), fmt.Sprintf("part of incident #%d", v.ID)) {
		t.Fatalf("delete held bookmark: %d %s", res.StatusCode, b)
	}

	_, b = doAs(t, ts, at.op, "GET", fmt.Sprintf("/api/v1/incidents/%d", v.ID), nil)
	full := decodeIncident(t, b)
	if full.ItemCount != 7 || len(full.Items) != 7 {
		t.Fatalf("full: %s", b)
	}
	var alexNote, fenceItem store.IncidentItem
	for _, it := range full.Items {
		if it.Type == store.IncidentNote && it.AddedBy == "alex" {
			alexNote = it
		}
		if it.RefID == fence {
			fenceItem = it
		}
	}
	del := func(tok string, id int64) (int, []byte) {
		res, b := doAs(t, ts, tok, "DELETE", fmt.Sprintf("%s/%d", path, id), nil)
		return res.StatusCode, b
	}
	if code, b := del(at.op, alexNote.ID); code != http.StatusForbidden || !strings.Contains(string(b), "someone else's note") {
		t.Fatalf("someone else's note: %d %s", code, b)
	}
	if code, _ := del(at.op2, alexNote.ID); code != http.StatusNoContent {
		t.Fatalf("own note: %d", code)
	}
	if code, _ := del(token, kimNote.ID); code != http.StatusNoContent {
		t.Fatalf("admin removes a note: %d", code)
	}
	if code, _ := del(at.limited, fenceItem.ID); code != http.StatusNotFound {
		t.Fatalf("kim removes a hidden item: %d", code)
	}
	if code, _ := del(at.op, 999); code != http.StatusNotFound {
		t.Fatalf("missing item: %d", code)
	}
	if code, _ := del(at.guard, fenceItem.ID); code != http.StatusForbidden {
		t.Fatalf("viewer removes: %d", code)
	}
	// Only whoever added an item, or an admin, takes it out: it can hold
	// the bookmark that keeps its video (INC-1).
	if code, b := del(at.op, fenceItem.ID); code != http.StatusForbidden || !strings.Contains(string(b), "only alex or an admin can remove this alarm") {
		t.Fatalf("someone else's alarm: %d %s", code, b)
	}
	if code, _ := del(at.op2, fenceItem.ID); code != http.StatusNoContent {
		t.Fatalf("remove alarm: %d", code)
	}
	// Its bookmark goes with it.
	if e := at.event(t, BookmarkRemoved); e.Data["id"] != fenceItem.BookmarkID || e.CameraID != at.camA {
		t.Fatalf("bookmark removed: %+v", e)
	}
	if e := at.event(t, IncidentChanged); e.Data["change"] != changeItemRemoved {
		t.Fatalf("changed: %+v", e)
	}
	if _, err := at.api.Store.Bookmark(ctx, fenceItem.BookmarkID); err == nil {
		t.Fatal("the alarm's bookmark is still there")
	}
	_, b = doAs(t, ts, token, "GET", "/api/v1/audit", nil)
	for _, want := range []string{
		fmt.Sprintf(`"action":"incident.item.add","target":"%d: alarm %d, kept by bookmark %d"`, v.ID, fence, fenceItem.BookmarkID),
		fmt.Sprintf(`"action":"incident.item.add","target":"%d: export %d (sha256 %s)"`, v.ID, exp.ID, sha),
		fmt.Sprintf(`"action":"incident.item.remove","target":"%d: alarm %d"`, v.ID, fence),
		fmt.Sprintf(`"action":"incident.item.remove","target":"%d: note %d"`, v.ID, alexNote.ID),
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("audit has no %s", want)
		}
	}
}

func TestUpdateIncidentAPI(t *testing.T) {
	at := newAlarmTest(t)
	ts := at.ts
	v := at.incident(t, at.op, map[string]any{"title": "Fire", "alarm_ids": []int64{at.start(t, "Gate", at.camB, "fire")}})
	yard := at.incident(t, at.op, map[string]any{"title": "Yard", "alarm_ids": []int64{at.start(t, "Fence", at.camA, "intruder")}})
	path := fmt.Sprintf("/api/v1/incidents/%d", v.ID)
	patch := func(tok, p string, body any) (int, []byte) {
		t.Helper()
		res, b := doAs(t, ts, tok, "PATCH", p, body)
		return res.StatusCode, b
	}
	if code, _ := patch(at.guard, path, map[string]any{"title": "x"}); code != http.StatusForbidden {
		t.Fatalf("viewer: %d", code)
	}
	for name, c := range map[string]struct {
		body any
		want string
	}{
		"nothing":     {map[string]any{}, "nothing to change"},
		"no title":    {map[string]any{"title": ""}, "title of 1 to 200"},
		"priority":    {map[string]any{"priority": 0}, "1 (low) to 4"},
		"status":      {map[string]any{"status": "done"}, "open or closed"},
		"no outcome":  {map[string]any{"status": "closed"}, "an outcome of 1 to 2000"},
		"no owner":    {map[string]any{"owner": " "}, "choose who owns"},
		"nobody":      {map[string]any{"owner": "bob"}, `there is no user called \"bob\"`},
		"viewer":      {map[string]any{"owner": "guard"}, "guard is a viewer and can't handle incidents"},
		"disabled":    {map[string]any{"owner": "old"}, "old's account is disabled"},
		"long report": {map[string]any{"summary": strings.Repeat("x", store.MaxIncidentSummary+1)}, "at most 5000"},
	} {
		if code, b := patch(at.op, path, c.body); code != http.StatusBadRequest || !strings.Contains(string(b), c.want) {
			t.Errorf("%s: %d %s", name, code, b)
		}
	}
	if code, b := patch(at.op, fmt.Sprintf("/api/v1/incidents/%d", yard.ID), map[string]any{"owner": "KIM"}); code != http.StatusBadRequest || !strings.Contains(string(b), "kim can't see this incident") {
		t.Fatalf("owner who can't see it: %d %s", code, b)
	}

	code, b := patch(at.op2, path, map[string]any{"title": "Fire at the gate", "priority": 3, "summary": "Smoke from the bins", "owner": "KIM"})
	got := decodeIncident(t, b)
	if code != http.StatusOK || got.Title != "Fire at the gate" || got.Priority != 3 || got.Owner != "kim" || got.Summary != "Smoke from the bins" || len(got.Items) != 1 {
		t.Fatalf("edit: %d %s", code, b)
	}
	if e := at.event(t, IncidentChanged); e.Data["change"] != changeEdited || e.Data["owner"] != "kim" || e.Data["previous_owner"] != "sam" || e.Data["by"] != "alex" {
		t.Fatalf("edit event: %+v", e)
	}
	// The bookmark it made has the new title.
	if b, _ := at.api.Store.Bookmark(context.Background(), got.Items[0].BookmarkID); b.Note != fmt.Sprintf("Incident #%d: Fire at the gate", v.ID) {
		t.Errorf("bookmark note: %q", b.Note)
	}

	code, b = patch(at.limited, path, map[string]any{"status": "closed", "outcome": "Fire brigade put it out"})
	got = decodeIncident(t, b)
	if code != http.StatusOK || got.Status != store.IncidentClosed || got.ClosedBy != "kim" || got.ClosedAt == nil || got.Outcome != "Fire brigade put it out" {
		t.Fatalf("close: %d %s", code, b)
	}
	if e := at.event(t, IncidentClosed); e.Data["incident_id"] != v.ID || e.Data["status"] != "closed" {
		t.Fatalf("closed event: %+v", e)
	}
	// Closed, it can only be opened again.
	if code, b := patch(at.op, path, map[string]any{"title": "x"}); code != http.StatusConflict || !strings.Contains(string(b), "open it again") {
		t.Fatalf("edit closed: %d %s", code, b)
	}
	if res, _ := doAs(t, ts, at.op, "POST", path+"/items", map[string]any{"type": "note", "text": "x"}); res.StatusCode != http.StatusConflict {
		t.Fatalf("add to closed: %d", res.StatusCode)
	}
	if res, _ := doAs(t, ts, at.op, "DELETE", fmt.Sprintf("%s/items/%d", path, got.Items[0].ID), nil); res.StatusCode != http.StatusConflict {
		t.Fatalf("remove from closed: %d", res.StatusCode)
	}
	if list, _ := doAs(t, ts, at.guard, "GET", "/api/v1/incidents?status=closed", nil); list.StatusCode != http.StatusOK {
		t.Fatal(list.StatusCode)
	}
	// Only its owner, or an admin, opens it again (INC-1).
	if code, b := patch(at.op, path, map[string]any{"status": "open"}); code != http.StatusForbidden || !strings.Contains(string(b), "only kim or an admin") {
		t.Fatalf("reopen someone else's: %d %s", code, b)
	}
	code, b = patch(at.limited, path, map[string]any{"status": "open"})
	got = decodeIncident(t, b)
	if code != http.StatusOK || got.Status != store.IncidentOpen || got.ClosedAt != nil || got.ClosedBy != "" || got.Outcome != "Fire brigade put it out" {
		t.Fatalf("reopen: %d %s", code, b)
	}
	if e := at.event(t, IncidentChanged); e.Data["change"] != changeReopened {
		t.Fatalf("reopen event: %+v", e)
	}
	_, b = doAs(t, ts, token, "GET", "/api/v1/audit", nil)
	for _, want := range []string{
		fmt.Sprintf(`"action":"incident.update","target":"%d: title, priority, summary, owner kim"`, v.ID),
		fmt.Sprintf(`"action":"incident.close","target":"%d"`, v.ID),
		fmt.Sprintf(`"action":"incident.reopen","target":"%d"`, v.ID),
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("audit has no %s", want)
		}
	}
}

func TestIncidentReportAndDelete(t *testing.T) {
	at := newAlarmTest(t)
	ts := at.ts
	ctx := context.Background()
	fence := at.start(t, "Fence", at.camA, "intruder")
	fire := at.start(t, "Gate", at.camB, "fire")
	doAs(t, ts, at.op, "POST", fmt.Sprintf("/api/v1/alarms/%d/resolve", fire), map[string]string{"disposition": "false_equipment", "note": "Detector fault"})
	v := at.incident(t, at.op, map[string]any{"title": `Break-in <script>alert("x")</script>`, "summary": "Two people & a van", "alarm_ids": []int64{fence, fire}})
	sha := strings.Repeat("c3", 32)
	exp := store.Export{CameraID: at.camA, CameraName: "cam Site A", Start: time.Now().Add(-time.Hour), End: time.Now().Add(-59 * time.Minute), Stream: "hi", Bytes: 4096, SHA256: sha, By: "sam", At: time.Now()}
	at.api.Store.AddExport(ctx, &exp)
	for _, body := range []map[string]any{{"type": "export", "sha256": sha}, {"type": "note", "text": "<b>Police</b> called"}} {
		if res, b := doAs(t, ts, at.op, "POST", fmt.Sprintf("/api/v1/incidents/%d/items", v.ID), body); res.StatusCode != http.StatusCreated {
			t.Fatalf("add: %d %s", res.StatusCode, b)
		}
	}
	path := fmt.Sprintf("/api/v1/incidents/%d/report", v.ID)
	if res, _ := doAs(t, ts, at.guard, "GET", path, nil); res.StatusCode != http.StatusForbidden {
		t.Fatalf("viewer report: %d", res.StatusCode)
	}
	if res, _ := doAs(t, ts, at.op, "GET", "/api/v1/incidents/999/report", nil); res.StatusCode != http.StatusNotFound {
		t.Fatalf("missing report: %d", res.StatusCode)
	}
	res, b := doAs(t, ts, at.op, "GET", path, nil)
	page := string(b)
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "text/html; charset=utf-8" ||
		!strings.Contains(res.Header.Get("Content-Disposition"), fmt.Sprintf(`filename="incident-%d.html"`, v.ID)) ||
		!strings.Contains(res.Header.Get("Content-Security-Policy"), "default-src 'none'") {
		t.Fatalf("report: %d %v", res.StatusCode, res.Header)
	}
	// Self-contained, every value escaped.
	for _, bad := range []string{"<script", "<b>", "src=", "href=", "@import", "url("} {
		if strings.Contains(page, bad) {
			t.Errorf("report has %q", bad)
		}
	}
	for _, want := range []string{
		"&lt;script&gt;", "Two people &amp; a van", "&lt;b&gt;Police&lt;/b&gt; called", "<style>",
		"Open", "Critical priority", "Alarm: intruder", "Alarm: fire", "False alarm: equipment fault", "Detector fault",
		"cam Site A", "cam Site B", "SHA-256: " + sha, "Exported clip", "Generated by Amax VMS " + Version, "for sam.",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("report has no %q", want)
		}
	}
	if strings.Contains(page, "left out") {
		t.Error("a full report says items are left out")
	}
	// Kim's report keeps to Site B and says so.
	res, b = doAs(t, ts, at.limited, "GET", path, nil)
	if page := string(b); res.StatusCode != http.StatusOK || strings.Contains(page, "cam Site A") || strings.Contains(page, sha) ||
		!strings.Contains(page, "cam Site B") || !strings.Contains(page, "Items about cameras kim can't see are left out.") {
		t.Fatalf("kim's report: %d %s", res.StatusCode, b)
	}
	_, b = doAs(t, ts, token, "GET", "/api/v1/audit", nil)
	if !strings.Contains(string(b), fmt.Sprintf(`"action":"incident.report","target":"%d"`, v.ID)) {
		t.Fatalf("audit: %s", b)
	}

	// Only an admin deletes, and the bookmarks it made go too.
	ipath := fmt.Sprintf("/api/v1/incidents/%d", v.ID)
	if res, _ := doAs(t, ts, at.op, "DELETE", ipath, nil); res.StatusCode != http.StatusForbidden {
		t.Fatalf("operator delete: %d", res.StatusCode)
	}
	if res, b := doAs(t, ts, token, "DELETE", ipath, nil); res.StatusCode != http.StatusNoContent {
		t.Fatalf("delete: %d %s", res.StatusCode, b)
	}
	at.event(t, IncidentChanged) // the export
	at.event(t, IncidentChanged) // the note
	if e := at.event(t, IncidentChanged); e.Data["change"] != changeDeleted || e.Data["incident_id"] != v.ID ||
		!slices.Equal(e.Data["cameras"].([]int64), []int64{at.camA, at.camB}) {
		t.Fatalf("deleted event: %+v", e)
	}
	if marks, _ := at.api.Store.Bookmarks(ctx, store.BookmarkFilter{}); len(marks) != 0 {
		t.Fatalf("bookmarks left: %+v", marks)
	}
	if res, _ := doAs(t, ts, token, "GET", ipath, nil); res.StatusCode != http.StatusNotFound {
		t.Fatalf("deleted incident: %d", res.StatusCode)
	}
	if res, _ := doAs(t, ts, token, "DELETE", ipath, nil); res.StatusCode != http.StatusNotFound {
		t.Fatalf("delete twice: %d", res.StatusCode)
	}
	_, b = doAs(t, ts, token, "GET", "/api/v1/audit", nil)
	if !strings.Contains(string(b), `"action":"incident.delete"`) {
		t.Fatalf("delete audit: %s", b)
	}
}
