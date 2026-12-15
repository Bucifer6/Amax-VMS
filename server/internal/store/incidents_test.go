package store

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

// incidentStore is a store with two cameras, an alarm on each and one
// with no camera.
type incidentStore struct {
	st                     *Store
	camA, camB             int64
	alarmA, alarmB, alarm0 Alarm
	t0                     time.Time
}

func newIncidentStore(t *testing.T) *incidentStore {
	t.Helper()
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	ctx := context.Background()
	is := &incidentStore{st: st, t0: time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)}
	for i, name := range []string{"Yard", "Gate"} {
		c := Camera{Name: name, DeviceURL: "http://10.0.0." + string(rune('1'+i)) + "/onvif/device_service"}
		if err := st.AddCamera(ctx, &c); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			is.camA = c.ID
		} else {
			is.camB = c.ID
		}
	}
	start := func(cam int64, kind string, at time.Time) Alarm {
		a, _, err := st.StartAlarm(ctx, cam, kind, "", at)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	start(is.camA, "intruder", is.t0)
	is.alarmA, _, err = st.EndAlarm(ctx, is.camA, "intruder", "", is.t0.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	is.alarmB = start(is.camB, "fire", is.t0.Add(time.Minute))
	is.alarm0 = start(0, "panic", is.t0.Add(3*time.Minute))
	return is
}

// alarmItem is an item for an alarm, as the API fills it in.
func alarmItem(a Alarm) IncidentItem {
	return IncidentItem{Type: IncidentAlarm, RefID: a.ID, CameraID: a.CameraID, At: a.Started, EndAt: a.Ended}
}

func (is *incidentStore) create(t *testing.T, title string, items ...IncidentItem) Incident {
	t.Helper()
	in := Incident{Title: title, Priority: PriorityHigh, CreatedBy: "sam", Summary: "  Seen on the yard camera  "}
	if _, err := is.st.CreateIncident(context.Background(), &in, items, is.t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	return in
}

func TestCreateIncident(t *testing.T) {
	is := newIncidentStore(t)
	ctx := context.Background()
	for name, in := range map[string]Incident{
		"no title":    {Title: "  ", Priority: 2},
		"long title":  {Title: strings.Repeat("x", MaxIncidentTitle+1), Priority: 2},
		"two lines":   {Title: "Break-in\nat the yard", Priority: 2},
		"priority 0":  {Title: "x", Priority: 0},
		"priority 5":  {Title: "x", Priority: 5},
		"long report": {Title: "x", Priority: 2, Summary: strings.Repeat("x", MaxIncidentSummary+1)},
	} {
		if _, err := is.st.CreateIncident(ctx, &in, nil, is.t0); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if all, _ := is.st.Incidents(ctx, IncidentFilter{}); len(all) != 0 {
		t.Fatalf("bad incidents were saved: %+v", all)
	}

	in := Incident{Title: " Break-in at the yard ", Priority: PriorityHigh, CreatedBy: "sam", Summary: " Two people "}
	items, err := is.st.CreateIncident(ctx, &in, []IncidentItem{alarmItem(is.alarmA), alarmItem(is.alarm0)}, is.t0.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if in.ID == 0 || in.Title != "Break-in at the yard" || in.Status != IncidentOpen || in.Owner != "sam" || in.Summary != "Two people" ||
		!in.CreatedAt.Equal(is.t0.Add(time.Hour)) || !in.UpdatedAt.Equal(in.CreatedAt) || in.ClosedAt != nil {
		t.Fatalf("created: %+v", in)
	}
	// An alarm with a camera gets a bookmark keeping its video; one with
	// no camera has no video to keep.
	if len(items) != 2 || items[0].BookmarkID == 0 || items[0].AddedBy != "sam" || items[1].BookmarkID != 0 {
		t.Fatalf("items: %+v", items)
	}
	b, err := is.st.Bookmark(ctx, items[0].BookmarkID)
	if err != nil || b.Note != "Incident #1: Break-in at the yard" || b.CameraID != is.camA || !b.Start.Equal(is.t0) ||
		b.End == nil || !b.End.Equal(is.t0.Add(2*time.Minute)) || b.By != "sam" {
		t.Fatalf("bookmark: %+v %v", b, err)
	}
}

func TestIncidentListAndScoping(t *testing.T) {
	is := newIncidentStore(t)
	ctx := context.Background()
	notes := is.create(t, "Lost keys")
	yard := is.create(t, "Fence cut at the yard", alarmItem(is.alarmA))
	both := is.create(t, "Fire at the gate", alarmItem(is.alarmB))
	panic := is.create(t, "Panic button", alarmItem(is.alarm0))
	if _, err := is.st.AddIncidentItem(ctx, both.ID, IncidentItem{Type: IncidentClip, CameraID: is.camA, At: is.t0, EndAt: ptr(is.t0.Add(time.Minute)), AddedBy: "sam"}, is.t0.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := is.st.AddIncidentItem(ctx, notes.ID, IncidentItem{Type: IncidentNote, Text: "Keys found in the office", AddedBy: "alex"}, is.t0.Add(150*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := is.st.UpdateIncident(ctx, yard.ID, IncidentChange{Status: ptr(IncidentClosed), Outcome: ptr("Police called")}, "sam", is.t0.Add(3*time.Hour)); err != nil {
		t.Fatal(err)
	}

	ids := func(f IncidentFilter) []int64 {
		t.Helper()
		list, err := is.st.Incidents(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		var out []int64
		for _, in := range list {
			out = append(out, in.ID)
		}
		return out
	}
	// The most recently changed first.
	if got := ids(IncidentFilter{}); !slices.Equal(got, []int64{yard.ID, notes.ID, both.ID, panic.ID}) {
		t.Errorf("all: %v", got)
	}
	if got := ids(IncidentFilter{Status: IncidentOpen}); !slices.Equal(got, []int64{notes.ID, both.ID, panic.ID}) {
		t.Errorf("open: %v", got)
	}
	if got := ids(IncidentFilter{Status: IncidentClosed}); !slices.Equal(got, []int64{yard.ID}) {
		t.Errorf("closed: %v", got)
	}
	if _, err := is.st.Incidents(ctx, IncidentFilter{Status: "pending"}); !errors.Is(err, ErrBadIncidentStatus) {
		t.Errorf("bad status: %v", err)
	}
	for q, want := range map[string][]int64{
		"FENCE": {yard.ID}, "police": {yard.ID}, "yard camera": {yard.ID, notes.ID, both.ID, panic.ID},
		"#3": {both.ID}, "4": {panic.ID}, "100%": nil,
	} {
		if got := ids(IncidentFilter{Text: q}); !slices.Equal(got, want) {
			t.Errorf("search %q: %v, want %v", q, got, want)
		}
	}

	// Someone limited to camera B sees incidents about it and ones about
	// no camera (notes, alarms with no camera, which are in their alarm
	// queue too), and counts only the items they may see.
	limited := Restriction{is.camB}
	list, _ := is.st.Incidents(ctx, IncidentFilter{Only: limited})
	if len(list) != 3 || list[0].ID != notes.ID || list[0].ItemCount != 1 || list[1].ID != both.ID || list[1].ItemCount != 1 ||
		list[2].ID != panic.ID || list[2].ItemCount != 1 {
		t.Fatalf("limited: %+v", list)
	}
	if list, _ := is.st.Incidents(ctx, IncidentFilter{}); list[2].ItemCount != 2 {
		t.Fatalf("unlimited count: %+v", list[2])
	}
	if got := ids(IncidentFilter{Only: Restriction{}}); !slices.Equal(got, []int64{notes.ID, panic.ID}) {
		t.Errorf("no cameras: %v", got)
	}
	if _, _, err := is.st.Incident(ctx, yard.ID, limited); !errors.Is(err, ErrNotFound) {
		t.Errorf("hidden incident %d: %v", yard.ID, err)
	}
	if _, items, err := is.st.Incident(ctx, panic.ID, limited); err != nil || len(items) != 1 || items[0].RefID != is.alarm0.ID {
		t.Errorf("incident about an alarm with no camera: %+v %v", items, err)
	}
	in, items, err := is.st.Incident(ctx, both.ID, limited)
	if err != nil || in.ItemCount != 1 || len(items) != 1 || items[0].Type != IncidentAlarm || items[0].CameraID != is.camB {
		t.Fatalf("limited view: %+v %+v %v", in, items, err)
	}
	if _, items, _ := is.st.Incident(ctx, both.ID, nil); len(items) != 2 || items[0].Type != IncidentClip || items[1].Type != IncidentAlarm {
		t.Fatalf("full view, oldest first: %+v", items)
	}
	if cams, _ := is.st.IncidentCameras(ctx, both.ID); !slices.Equal(cams, []int64{is.camA, is.camB}) {
		t.Errorf("cameras: %v", cams)
	}
	if cams, _ := is.st.IncidentCameras(ctx, notes.ID); len(cams) != 0 {
		t.Errorf("notes only: %v", cams)
	}
}

func ptr[T any](v T) *T { return &v }

func TestIncidentItems(t *testing.T) {
	is := newIncidentStore(t)
	ctx := context.Background()
	in := is.create(t, "Break-in")
	at := is.t0.Add(2 * time.Hour)
	add := func(it IncidentItem) (IncidentItem, error) {
		it.AddedBy = "sam"
		return is.st.AddIncidentItem(ctx, in.ID, it, at)
	}
	if _, err := is.st.AddAlarmNote(ctx, is.alarmA.ID, "alex", "Two people on the fence", is.t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := is.st.ResolveAlarm(ctx, is.alarmA.ID, "alex", "genuine", "", is.t0.Add(4*time.Minute)); err != nil {
		t.Fatal(err)
	}
	alarm, err := add(alarmItem(is.alarmA))
	if err != nil || alarm.BookmarkID == 0 {
		t.Fatalf("alarm: %+v %v", alarm, err)
	}
	mark := Bookmark{CameraID: is.camB, Start: is.t0.Add(30 * time.Minute), Note: "Van at the gate", By: "alex"}
	if err := is.st.AddBookmark(ctx, &mark); err != nil {
		t.Fatal(err)
	}
	if _, err := add(IncidentItem{Type: IncidentBookmark, RefID: mark.ID, CameraID: mark.CameraID, At: mark.Start, Text: "The van again"}); err != nil {
		t.Fatal(err)
	}
	exp := Export{CameraID: is.camB, CameraName: "Gate", Start: is.t0, End: is.t0.Add(time.Minute), Stream: "hi", Bytes: 1000, SHA256: strings.Repeat("ab", 32), By: "sam", At: is.t0.Add(time.Hour)}
	if err := is.st.AddExport(ctx, &exp); err != nil {
		t.Fatal(err)
	}
	if _, err := add(IncidentItem{Type: IncidentExport, RefID: exp.ID, CameraID: exp.CameraID, CameraName: exp.CameraName, At: exp.Start, EndAt: &exp.End}); err != nil {
		t.Fatal(err)
	}
	clip, err := add(IncidentItem{Type: IncidentClip, RefID: 99, CameraID: is.camB, CameraName: "Gate", At: is.t0.Add(-time.Hour), EndAt: ptr(is.t0.Add(-50 * time.Minute))})
	if err != nil || clip.BookmarkID == 0 || clip.RefID != 0 {
		t.Fatalf("clip: %+v %v", clip, err)
	}
	// A note is at the time it was written, whatever was asked.
	note, err := add(IncidentItem{Type: IncidentNote, Text: " Called the police ", CameraID: is.camA, At: is.t0})
	if err != nil || note.Text != "Called the police" || note.CameraID != 0 || !note.At.Equal(at) {
		t.Fatalf("note: %+v %v", note, err)
	}

	for name, c := range map[string]struct {
		it   IncidentItem
		want error
	}{
		"same alarm":       {alarmItem(is.alarmA), ErrIncidentItemExists},
		"same bookmark":    {IncidentItem{Type: IncidentBookmark, RefID: mark.ID, CameraID: is.camB, At: mark.Start}, ErrIncidentItemExists},
		"its own bookmark": {IncidentItem{Type: IncidentBookmark, RefID: alarm.BookmarkID, CameraID: is.camA, At: is.t0}, ErrIncidentItemExists},
		"same export":      {IncidentItem{Type: IncidentExport, RefID: exp.ID, CameraID: is.camB, At: exp.Start}, ErrIncidentItemExists},
		"empty note":       {IncidentItem{Type: IncidentNote, Text: "  "}, ErrBadIncidentText},
		"long note":        {IncidentItem{Type: IncidentNote, Text: strings.Repeat("x", MaxIncidentText+1)}, ErrBadIncidentText},
		"long comment":     {IncidentItem{Type: IncidentAlarm, RefID: is.alarmB.ID, CameraID: is.camB, At: is.alarmB.Started, Text: strings.Repeat("x", MaxIncidentText+1)}, ErrBadIncidentText},
	} {
		if _, err := add(c.it); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	if _, err := is.st.AddIncidentItem(ctx, 999, IncidentItem{Type: IncidentNote, Text: "x"}, at); !errors.Is(err, ErrNotFound) {
		t.Errorf("no incident: %v", err)
	}

	// The camera's name now, or the one it had if it has gone.
	if _, err := is.st.UpdateCamera(ctx, is.camB, CameraUpdate{Name: ptr("Main gate")}); err != nil {
		t.Fatal(err)
	}
	if err := is.st.DeleteCamera(ctx, is.camA); err != nil {
		t.Fatal(err)
	}
	got, items, err := is.st.Incident(ctx, in.ID, nil)
	if err != nil || got.ItemCount != 5 || !got.UpdatedAt.Equal(at) {
		t.Fatalf("incident: %+v %v", got, err)
	}
	types := []string{}
	for _, it := range items {
		types = append(types, it.Type)
	}
	if !slices.Equal(types, []string{IncidentClip, IncidentAlarm, IncidentExport, IncidentBookmark, IncidentNote}) {
		t.Fatalf("timeline: %v", types)
	}
	if it := items[0]; it.CameraName != "Main gate" || it.EndAt == nil || it.Alarm != nil {
		t.Errorf("clip: %+v", it)
	}
	if it := items[1]; it.Alarm == nil || it.Alarm.Disposition != "genuine" || it.Alarm.Kind != "intruder" || len(it.Alarm.Notes) != 1 ||
		it.Alarm.Notes[0].Text != "Two people on the fence" || it.EndAt == nil || it.CameraName != "" {
		t.Errorf("alarm: %+v %+v", it, it.Alarm)
	}
	if it := items[2]; it.Export == nil || it.Export.SHA256 != exp.SHA256 || it.CameraName != "Main gate" {
		t.Errorf("export: %+v", it)
	}
	if it := items[3]; it.Bookmark == nil || it.Bookmark.Note != "Van at the gate" || it.Text != "The van again" {
		t.Errorf("bookmark: %+v", it)
	}
	one, err := is.st.IncidentItem(ctx, in.ID, note.ID)
	if err != nil || one.AddedBy != "sam" || one.Type != IncidentNote {
		t.Errorf("one item: %+v %v", one, err)
	}
	if _, err := is.st.IncidentItem(ctx, in.ID+1, note.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("item of another incident: %v", err)
	}
}

func TestIncidentFull(t *testing.T) {
	is := newIncidentStore(t)
	ctx := context.Background()
	in := is.create(t, "Busy night")
	if _, err := is.st.db.ExecContext(ctx, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?)
		INSERT INTO incident_items (incident_id, type, at, text, added_by, added_at) SELECT ?, 'note', i, 'x', 'sam', i FROM n`, MaxIncidentItems, in.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := is.st.AddIncidentItem(ctx, in.ID, IncidentItem{Type: IncidentNote, Text: "one more"}, is.t0); !errors.Is(err, ErrIncidentFull) {
		t.Fatalf("full: %v", err)
	}
}

func TestUpdateIncident(t *testing.T) {
	is := newIncidentStore(t)
	ctx := context.Background()
	in := is.create(t, "Break-in", alarmItem(is.alarmA))
	at := is.t0.Add(5 * time.Hour)
	update := func(c IncidentChange) (Incident, error) {
		_, after, err := is.st.UpdateIncident(ctx, in.ID, c, "alex", at)
		return after, err
	}
	for name, c := range map[string]struct {
		change IncidentChange
		want   error
	}{
		"nothing":      {IncidentChange{}, ErrNothingToChange},
		"no title":     {IncidentChange{Title: ptr(" ")}, ErrBadIncidentTitle},
		"priority 9":   {IncidentChange{Priority: ptr(9)}, ErrBadIncidentPriority},
		"long summary": {IncidentChange{Summary: ptr(strings.Repeat("x", MaxIncidentSummary+1))}, ErrBadIncidentSummary},
		"long outcome": {IncidentChange{Outcome: ptr(strings.Repeat("x", MaxIncidentOutcome+1))}, ErrBadIncidentOutcome},
		"bad status":   {IncidentChange{Status: ptr("done")}, ErrBadIncidentStatus},
		"no outcome":   {IncidentChange{Status: ptr(IncidentClosed)}, ErrNeedIncidentOutcome},
		"empty one":    {IncidentChange{Status: ptr(IncidentClosed), Outcome: ptr("  ")}, ErrNeedIncidentOutcome},
	} {
		if _, err := update(c.change); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	if _, _, err := is.st.UpdateIncident(ctx, 999, IncidentChange{Title: ptr("x")}, "alex", at); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing: %v", err)
	}

	// A new title renames the bookmarks the incident made.
	got, err := update(IncidentChange{Title: ptr("Break-in at the yard"), Priority: ptr(PriorityCritical), Owner: ptr("alex"), Summary: ptr("")})
	if err != nil || got.Title != "Break-in at the yard" || got.Priority != PriorityCritical || got.Owner != "alex" || got.Summary != "" || !got.UpdatedAt.Equal(at) {
		t.Fatalf("edit: %+v %v", got, err)
	}
	_, items, _ := is.st.Incident(ctx, in.ID, nil)
	if b, _ := is.st.Bookmark(ctx, items[0].BookmarkID); b.Note != "Incident #1: Break-in at the yard" {
		t.Errorf("bookmark note: %q", b.Note)
	}

	got, err = update(IncidentChange{Status: ptr(IncidentClosed), Outcome: ptr(" Police caught them ")})
	if err != nil || got.Status != IncidentClosed || got.Outcome != "Police caught them" || got.ClosedBy != "alex" || got.ClosedAt == nil || !got.ClosedAt.Equal(at) {
		t.Fatalf("close: %+v %v", got, err)
	}
	// Closed, it can only be opened again.
	for _, c := range []IncidentChange{{Title: ptr("x")}, {Status: ptr(IncidentClosed), Outcome: ptr("x")}} {
		if _, err := update(c); !errors.Is(err, ErrIncidentClosed) {
			t.Errorf("change a closed incident %+v: %v", c, err)
		}
	}
	if _, err := is.st.AddIncidentItem(ctx, in.ID, IncidentItem{Type: IncidentNote, Text: "x"}, at); !errors.Is(err, ErrIncidentClosed) {
		t.Errorf("add to a closed incident: %v", err)
	}
	if _, err := is.st.DeleteIncidentItem(ctx, in.ID, items[0].ID, at); !errors.Is(err, ErrIncidentClosed) {
		t.Errorf("remove from a closed incident: %v", err)
	}
	got, err = update(IncidentChange{Status: ptr(IncidentOpen), Summary: ptr("More to do")})
	if err != nil || got.Status != IncidentOpen || got.ClosedAt != nil || got.ClosedBy != "" || got.Outcome != "Police caught them" || got.Summary != "More to do" {
		t.Fatalf("reopen: %+v %v", got, err)
	}
	// The outcome written before is enough to close it again.
	if got, err = update(IncidentChange{Status: ptr(IncidentClosed)}); err != nil || got.Status != IncidentClosed {
		t.Fatalf("close again: %+v %v", got, err)
	}
	// An admin's list shows it with the rest.
	if list, _ := is.st.Incidents(ctx, IncidentFilter{Status: IncidentClosed}); len(list) != 1 || list[0].Outcome != "Police caught them" {
		t.Fatalf("closed list: %+v", list)
	}
}

func TestIncidentBookmarksAndRetention(t *testing.T) {
	is := newIncidentStore(t)
	ctx := context.Background()
	a := is.create(t, "First", alarmItem(is.alarmA))
	_, items, _ := is.st.Incident(ctx, a.ID, nil)
	auto := items[0].BookmarkID
	// Another incident takes the first one's bookmark as an item.
	b := is.create(t, "Second", IncidentItem{Type: IncidentBookmark, RefID: auto, CameraID: is.camA, At: is.t0})

	// A bookmark an incident holds can't be removed.
	var held BookmarkInIncidentError
	if err := is.st.DeleteBookmark(ctx, auto); !errors.As(err, &held) || held.Incident != a.ID {
		t.Fatalf("delete held bookmark: %v", err)
	}
	// Taking the alarm out keeps the bookmark while the second holds it.
	removed, err := is.st.DeleteIncidentItem(ctx, a.ID, items[0].ID, is.t0.Add(9*time.Hour))
	if err != nil || len(removed) != 0 {
		t.Fatalf("remove alarm: %v %v", removed, err)
	}
	if _, err := is.st.Bookmark(ctx, auto); err != nil {
		t.Fatalf("bookmark gone too early: %v", err)
	}
	if err := is.st.DeleteBookmark(ctx, auto); !errors.As(err, &held) || held.Incident != b.ID {
		t.Fatalf("still held by the second: %v", err)
	}
	if _, err := is.st.DeleteIncidentItem(ctx, a.ID, items[0].ID, is.t0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("remove twice: %v", err)
	}
	// Deleting the second lets it go; its own bookmark item is not one it
	// made, so it stays until nobody holds it.
	if removed, err := is.st.DeleteIncident(ctx, b.ID); err != nil || len(removed) != 0 {
		t.Fatalf("delete second: %v %v", removed, err)
	}
	if err := is.st.DeleteBookmark(ctx, auto); err != nil {
		t.Fatalf("free bookmark: %v", err)
	}
	if _, err := is.st.DeleteIncident(ctx, b.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete twice: %v", err)
	}

	// Deleting an incident removes the bookmarks it made, and its items.
	c := is.create(t, "Third", alarmItem(is.alarmB), IncidentItem{Type: IncidentNote, Text: "x"})
	_, items, _ = is.st.Incident(ctx, c.ID, nil)
	removed, err = is.st.DeleteIncident(ctx, c.ID)
	if err != nil || len(removed) != 1 || removed[0].ID != items[0].BookmarkID || removed[0].CameraID != is.camB {
		t.Fatalf("delete third: %+v %v", removed, err)
	}
	var n int
	is.st.db.QueryRow(`SELECT COUNT(*) FROM incident_items WHERE incident_id = ?`, c.ID).Scan(&n)
	if n != 0 {
		t.Fatalf("%d items left", n)
	}

	// Alarms in an incident outlive alarm history pruning.
	d := is.create(t, "Fourth", alarmItem(is.alarmB))
	if n, err := is.st.PruneAlarms(ctx, is.t0.Add(time.Hour)); err != nil || n != 2 {
		t.Fatalf("prune: %d %v", n, err)
	}
	if _, err := is.st.Alarm(ctx, is.alarmB.ID); err != nil {
		t.Fatalf("incident alarm pruned: %v", err)
	}
	if _, err := is.st.Alarm(ctx, is.alarmA.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("other alarm kept: %v", err)
	}
	// It was still going when taken, so its bookmark runs on to its end.
	_, items, _ = is.st.Incident(ctx, d.ID, nil)
	if items[0].EndAt != nil {
		t.Fatalf("going alarm has an end: %+v", items[0])
	}
	end := is.t0.Add(3 * time.Hour)
	if _, _, err := is.st.EndAlarm(ctx, is.camB, "fire", "", end); err != nil {
		t.Fatal(err)
	}
	_, items, _ = is.st.Incident(ctx, d.ID, nil)
	mark, _ := is.st.Bookmark(ctx, items[0].BookmarkID)
	if items[0].EndAt == nil || !items[0].EndAt.Equal(end) || mark.End == nil || !mark.End.Equal(end) {
		t.Fatalf("ended alarm: %+v bookmark %+v", items[0], mark)
	}
}

// An alarm still going when the server stops is closed at the next start,
// and an incident that took it keeps its video to then (review F3).
func TestClosingOpenAlarmsKeepsIncidentVideo(t *testing.T) {
	is := newIncidentStore(t)
	ctx := context.Background()
	in := is.create(t, "Fire", alarmItem(is.alarmB))
	end := is.t0.Add(2 * time.Hour)
	if err := is.st.CloseOpenAlarms(ctx, end); err != nil {
		t.Fatal(err)
	}
	_, items, _ := is.st.Incident(ctx, in.ID, nil)
	mark, err := is.st.Bookmark(ctx, items[0].BookmarkID)
	if err != nil || mark.End == nil || !mark.End.Equal(end) {
		t.Fatalf("bookmark: %+v %v", mark, err)
	}
	ranges, err := is.st.BookmarkedRanges(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var kept bool
	for _, r := range ranges[is.camB] {
		if !r[0].After(is.alarmB.Started) && !r[1].Before(end) {
			kept = true
		}
	}
	if !kept {
		t.Fatalf("the alarm's video is not all kept: %v", ranges[is.camB])
	}
}
