package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// An alarm keeps one picture, the first it is given, and says it has one
// wherever it is read. Alarms on a camera at the same moment share one
// picture, which is kept once.
func TestAlarmPictures(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	cam := Camera{Name: "Gate", DeviceURL: "http://192.0.2.1/onvif/device_service"}
	if err := s.AddCamera(ctx, &cam); err != nil {
		t.Fatal(err)
	}
	other := Camera{Name: "Yard", DeviceURL: "http://192.0.2.2/onvif/device_service"}
	if err := s.AddCamera(ctx, &other); err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 12, 15, 14, 2, 10, 0, time.UTC)
	start := func(cam int64, kind string) Alarm {
		t.Helper()
		a, _, err := s.StartAlarm(ctx, cam, kind, "", t0)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	a, b, c := start(cam.ID, "tamper"), start(cam.ID, "motion"), start(cam.ID, "person")
	elsewhere := start(other.ID, "tamper")
	if a.HasPicture {
		t.Fatal("a new alarm has a picture")
	}
	if _, _, err := s.AlarmPicture(ctx, a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no picture yet: %v", err)
	}
	taken := t0.Add(1500 * time.Millisecond)
	// Alarms of another camera, and ones that are gone, don't get it.
	id, got, err := s.SaveAlarmPicture(ctx, cam.ID, taken, []byte("first"), []int64{a.ID, b.ID, elsewhere.ID, 9999})
	if err != nil || id == 0 || !slices.Equal(got, []int64{a.ID, b.ID}) {
		t.Fatalf("save: %d %v %v", id, got, err)
	}
	// A third alarm shares it; the camera's other alarm can't.
	if ok, err := s.ShareAlarmPicture(ctx, c.ID, id); !ok || err != nil {
		t.Fatalf("share: %v %v", ok, err)
	}
	if ok, err := s.ShareAlarmPicture(ctx, elsewhere.ID, id); ok || err != nil {
		t.Fatalf("share with another camera's alarm: %v %v", ok, err)
	}
	if n, size, err := s.PictureSpace(ctx); err != nil || n != 1 || size != int64(len("first")) {
		t.Fatalf("kept once: %d pictures, %d bytes, %v", n, size, err)
	}
	// The first picture stays.
	if _, got, err := s.SaveAlarmPicture(ctx, cam.ID, taken.Add(time.Second), []byte("second"), []int64{a.ID}); got != nil || err != nil {
		t.Fatalf("save again: %v %v", got, err)
	}
	if ok, err := s.ShareAlarmPicture(ctx, a.ID, id); ok || err != nil {
		t.Fatalf("share again: %v %v", ok, err)
	}
	// Nobody got the second, so it wasn't kept.
	if n, _, _ := s.PictureSpace(ctx); n != 1 {
		t.Fatalf("%d pictures kept", n)
	}
	for _, x := range []Alarm{a, b, c} {
		pic, at, err := s.AlarmPicture(ctx, x.ID)
		if err != nil || string(pic) != "first" || !at.Equal(taken) {
			t.Fatalf("alarm %d: %q %v %v", x.ID, pic, at, err)
		}
	}
	// A picture must be 1 byte to 512 KB; one that is gone is shared
	// with nobody.
	for _, bad := range [][]byte{nil, bytes.Repeat([]byte("x"), MaxAlarmPicture+1)} {
		if _, _, err := s.SaveAlarmPicture(ctx, cam.ID, taken, bad, []int64{elsewhere.ID}); !errors.Is(err, ErrBadAlarmPicture) {
			t.Fatalf("%d bytes: %v", len(bad), err)
		}
	}
	if ok, err := s.ShareAlarmPicture(ctx, elsewhere.ID, id+100); ok || err != nil {
		t.Fatalf("missing picture: %v %v", ok, err)
	}

	got1, err := s.Alarm(ctx, a.ID)
	if err != nil || !got1.HasPicture {
		t.Fatalf("one alarm: %+v %v", got1, err)
	}
	list, err := s.Alarms(ctx, AlarmFilter{})
	if err != nil || len(list) != 4 {
		t.Fatalf("list: %+v %v", list, err)
	}
	for _, l := range list {
		if l.HasPicture != (l.ID != elsewhere.ID) {
			t.Fatalf("has_picture: %+v", l)
		}
	}
	// It is always in the JSON, as is auto_acknowledged.
	j, _ := json.Marshal(list[0])
	if !strings.Contains(string(j), `"has_picture":`) || !strings.Contains(string(j), `"auto_acknowledged":false`) {
		t.Fatalf("json: %s", j)
	}
}

// Pictures go when their alarms are pruned from history, and stay with
// alarms an incident keeps, or while a kept alarm shares them.
func TestAlarmPicturesGoWithTheirAlarms(t *testing.T) {
	is := newIncidentStore(t)
	ctx := context.Background()
	for _, a := range []Alarm{is.alarmA, is.alarmB} {
		if _, got, err := is.st.SaveAlarmPicture(ctx, a.CameraID, a.Started, []byte("jpeg"), []int64{a.ID}); len(got) != 1 || err != nil {
			t.Fatalf("save %d: %v %v", a.ID, got, err)
		}
	}
	// A later alarm on camera A shares A's picture.
	later, _, err := is.st.StartAlarm(ctx, is.camA, "tamper", "", is.t0.Add(2*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	shared := one(t, is.st, `SELECT picture_id FROM alarm_pictures WHERE alarm_id = ?`, is.alarmA.ID)
	if ok, err := is.st.ShareAlarmPicture(ctx, later.ID, shared); !ok || err != nil {
		t.Fatalf("share: %v %v", ok, err)
	}
	in := is.create(t, "Fire at the gate", alarmItem(is.alarmB))
	if n, err := is.st.PruneAlarms(ctx, is.t0.Add(time.Hour)); err != nil || n != 2 {
		t.Fatalf("prune: %d %v", n, err)
	}
	if _, _, err := is.st.AlarmPicture(ctx, is.alarmA.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("pruned alarm's picture: %v", err)
	}
	if _, _, err := is.st.AlarmPicture(ctx, later.ID); err != nil {
		t.Fatalf("the kept alarm sharing it: %v", err)
	}
	if _, _, err := is.st.AlarmPicture(ctx, is.alarmB.ID); err != nil {
		t.Fatalf("incident alarm's picture: %v", err)
	}
	_, items, err := is.st.Incident(ctx, in.ID, nil)
	if err != nil || len(items) != 1 || items[0].Alarm == nil || !items[0].Alarm.HasPicture {
		t.Fatalf("incident: %+v %v", items, err)
	}
	if n, _, _ := is.st.PictureSpace(ctx); n != 2 {
		t.Fatalf("%d pictures kept", n)
	}
	// Once the incident is deleted, and the later alarm is old, the next
	// prune takes them all.
	if _, err := is.st.DeleteIncident(ctx, in.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := is.st.PruneAlarms(ctx, is.t0.Add(3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if n := one(t, is.st, `SELECT COUNT(*) FROM alarm_pictures`) + one(t, is.st, `SELECT COUNT(*) FROM event_pictures`); n != 0 {
		t.Fatalf("%d rows left", n)
	}
}

// Event pictures together take at most the space given: the oldest go
// first, pictures only of motion and detections before those of alarms
// that need acknowledging. Pictures of alarms in an incident stay.
func TestPrunePictures(t *testing.T) {
	is := newIncidentStore(t)
	ctx := context.Background()
	st := is.st
	kb := bytes.Repeat([]byte("x"), 1000)
	// Oldest first: incident alarm, tamper, motion, person and tamper
	// sharing one, motion, tamper, person; 1000 bytes each.
	var pics []int64
	keep := func(kinds ...string) []Alarm {
		t.Helper()
		var list []Alarm
		var ids []int64
		for i, k := range kinds {
			// Each its own alarm, not the same one still going.
			src := fmt.Sprintf("source %d.%d", len(pics), i)
			a, _, err := st.StartAlarm(ctx, is.camA, k, src, is.t0.Add(time.Duration(len(pics))*time.Minute))
			if err != nil {
				t.Fatal(err)
			}
			list, ids = append(list, a), append(ids, a.ID)
		}
		id, got, err := st.SaveAlarmPicture(ctx, is.camA, is.t0, kb, ids)
		if err != nil || len(got) != len(ids) {
			t.Fatalf("save %v: %v %v", kinds, got, err)
		}
		pics = append(pics, id)
		return list
	}
	evidence := keep("intruder")[0]
	in := is.create(t, "Break-in", alarmItem(evidence))
	keep("tamper")
	keep("motion")
	keep("person", "tamper")
	keep("motion")
	keep("tamper")
	keep("person")
	left := func() []int64 {
		t.Helper()
		rows, err := st.db.Query(`SELECT id FROM event_pictures ORDER BY id`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []int64
		for rows.Next() {
			var id int64
			rows.Scan(&id)
			out = append(out, id)
		}
		return out
	}
	// Within the space, nothing goes.
	if n, err := st.PrunePictures(ctx, 7000); err != nil || n != 0 {
		t.Fatalf("within: %d %v", n, err)
	}
	// Over it, the oldest motion and detections go first.
	if n, err := st.PrunePictures(ctx, 5500); err != nil || n != 2 {
		t.Fatalf("activity: %d %v", n, err)
	}
	if got, want := left(), []int64{pics[0], pics[1], pics[3], pics[5], pics[6]}; !slices.Equal(got, want) {
		t.Fatalf("left %v, want %v", got, want)
	}
	// Then the oldest of the rest; never the incident's.
	if n, err := st.PrunePictures(ctx, 2000); err != nil || n != 3 {
		t.Fatalf("all: %d %v", n, err)
	}
	if got, want := left(), []int64{pics[0], pics[5]}; !slices.Equal(got, want) {
		t.Fatalf("left %v, want %v", got, want)
	}
	if n, err := st.PrunePictures(ctx, 0); err != nil || n != 1 {
		t.Fatalf("none: %d %v", n, err)
	}
	if got := left(); !slices.Equal(got, []int64{pics[0]}) {
		t.Fatalf("left %v", got)
	}
	if a, err := st.Alarm(ctx, evidence.ID); err != nil || !a.HasPicture {
		t.Fatalf("incident alarm: %+v %v", a, err)
	}
	// The alarms say they have none now, and stay in history.
	if n := one(t, st, `SELECT COUNT(*) FROM alarms WHERE camera_id = ?`, is.camA); n != 9 {
		t.Fatalf("%d alarms", n)
	}
	if n := one(t, st, `SELECT COUNT(*) FROM alarm_pictures`); n != 1 {
		t.Fatalf("%d alarms with pictures", n)
	}
	// Out of the incident, it goes too.
	if _, err := st.DeleteIncident(ctx, in.ID); err != nil {
		t.Fatal(err)
	}
	if n, err := st.PrunePictures(ctx, 0); err != nil || n != 1 {
		t.Fatalf("after the incident: %d %v", n, err)
	}
	if n, size, err := st.PictureSpace(ctx); n != 0 || size != 0 || err != nil {
		t.Fatalf("space: %d %d %v", n, size, err)
	}
}

// Many pictures are pruned a batch at a time, oldest first.
func TestPrunePicturesInBatches(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	n := 2*pruneBatch + 10
	for i := range n {
		a, _, err := s.StartAlarm(ctx, 1, "motion", fmt.Sprint(i), t0.Add(time.Duration(i)*time.Second))
		if err != nil {
			t.Fatal(err)
		}
		if _, got, err := s.SaveAlarmPicture(ctx, 1, a.Started, []byte("0123456789"), []int64{a.ID}); len(got) != 1 || err != nil {
			t.Fatalf("save: %v %v", got, err)
		}
	}
	if got, err := s.PrunePictures(ctx, 100); err != nil || got != int64(n-10) {
		t.Fatalf("pruned %d of %d: %v", got, n, err)
	}
	if first := one(t, s, `SELECT MIN(id) FROM event_pictures`); first != int64(n-9) {
		t.Fatalf("the oldest left is %d", first)
	}
}

// A database from a test build, which kept a JPEG per alarm, opens with
// the pictures let go.
func TestOldAlarmPicturesTable(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`DROP TABLE alarm_pictures; CREATE TABLE alarm_pictures (alarm_id INTEGER PRIMARY KEY, taken_at INTEGER NOT NULL, jpeg BLOB NOT NULL);
		INSERT INTO alarm_pictures VALUES (1, 0, x'ff')`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if n := one(t, s, `SELECT COUNT(*) FROM pragma_table_info('alarm_pictures') WHERE name = 'picture_id'`); n != 1 {
		t.Fatal("alarm_pictures was not made anew")
	}
	if n := one(t, s, `SELECT COUNT(*) FROM alarm_pictures`); n != 0 {
		t.Fatalf("%d old pictures left", n)
	}
}

// Settings backups leave pictures out, as they are large and not
// settings; a restore keeps the server's own.
func TestRestoreKeepsAlarmPictures(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	cam := Camera{Name: "Gate", DeviceURL: "http://192.0.2.1/onvif/device_service"}
	if err := s.AddCamera(ctx, &cam); err != nil {
		t.Fatal(err)
	}
	t0 := time.Now().Add(-time.Hour).UTC().Truncate(time.Millisecond)
	before, _, _ := s.StartAlarm(ctx, cam.ID, "tamper", "", t0)
	if _, _, err := s.SaveAlarmPicture(ctx, cam.ID, t0, []byte("before"), []int64{before.ID}); err != nil {
		t.Fatal(err)
	}
	data, _, err := s.Backup(ctx, "correct horse", "test")
	if err != nil {
		t.Fatal(err)
	}
	after, _, _ := s.StartAlarm(ctx, cam.ID, "intrusion", "", t0.Add(time.Minute))
	shares, _, _ := s.StartAlarm(ctx, cam.ID, "tamper2", "", t0.Add(time.Minute))
	id, _, err := s.SaveAlarmPicture(ctx, cam.ID, t0.Add(time.Minute), []byte("after"), []int64{after.ID})
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := s.ShareAlarmPicture(ctx, shares.ID, id); !ok || err != nil {
		t.Fatalf("share: %v %v", ok, err)
	}

	// The backup has none.
	fresh := restoreInto(t, nil, t.TempDir(), data)
	if n := one(t, fresh, `SELECT COUNT(*) FROM alarm_pictures`) + one(t, fresh, `SELECT COUNT(*) FROM event_pictures`); n != 0 {
		t.Fatalf("backup holds %d picture rows", n)
	}
	if a, err := fresh.Alarm(ctx, before.ID); err != nil || a.HasPicture {
		t.Fatalf("restored alarm: %+v %v", a, err)
	}

	// Restored onto the server, the alarms keep theirs, each kept once.
	r := restoreInto(t, s, dir, data)
	for id, want := range map[int64]string{before.ID: "before", after.ID: "after", shares.ID: "after"} {
		if pic, _, err := r.AlarmPicture(ctx, id); err != nil || string(pic) != want {
			t.Fatalf("alarm %d: %q %v", id, pic, err)
		}
	}
	if n, _, err := r.PictureSpace(ctx); n != 2 || err != nil {
		t.Fatalf("%d pictures: %v", n, err)
	}
	noBrokenLinks(t, r)
	// A new picture never takes the id of one kept.
	next, _, _ := r.StartAlarm(ctx, cam.ID, "tamper3", "", t0.Add(2*time.Minute))
	if nid, _, err := r.SaveAlarmPicture(ctx, cam.ID, t0, []byte("new"), []int64{next.ID}); err != nil || nid <= id {
		t.Fatalf("new picture id %d after %d: %v", nid, id, err)
	}
}

// An admin can have the server acknowledge alarms of some kinds as soon
// as they start: they never wait or escalate, their timeline says so,
// and reports don't count them as an operator's response.
func TestAutoAcknowledge(t *testing.T) {
	if got := DefaultAlarmSettings().AutoAcknowledge; got == nil || len(got) != 0 {
		t.Fatalf("default: %#v", got)
	}
	j, _ := json.Marshal(DefaultAlarmSettings())
	if !strings.Contains(string(j), `"auto_acknowledge":[]`) {
		t.Fatalf("json: %s", j)
	}
	for name, c := range map[string]struct {
		kinds []string
		bad   string
	}{
		"motion":     {[]string{"tamper", "motion"}, "motion needs no acknowledging"},
		"detection":  {[]string{"Line_Crossing"}, "line crossing needs no acknowledging"},
		"twice":      {[]string{"tamper", " Tamper "}, "listed twice"},
		"empty":      {[]string{" "}, "1 to 64"},
		"too long":   {[]string{strings.Repeat("x", 65)}, "1 to 64"},
		"too many":   {manyKinds(MaxAutoAcknowledge + 1), "at most 100"},
		"just right": {manyKinds(MaxAutoAcknowledge), ""},
	} {
		a := DefaultAlarmSettings()
		a.AutoAcknowledge = c.kinds
		err := a.Check()
		if c.bad == "" && err != nil || c.bad != "" && (!errors.Is(err, ErrBadAlarmSettings) || !strings.Contains(err.Error(), c.bad)) {
			t.Errorf("%s: %v, want %q", name, err, c.bad)
		}
	}
	tidy := AlarmSettings{AutoAcknowledge: []string{" Tamper ", "fire"}}
	if err := tidy.Check(); err != nil || strings.Join(tidy.AutoAcknowledge, ",") != "fire,tamper" ||
		!tidy.AutoAcknowledges("tamper") || tidy.AutoAcknowledges("intruder") {
		t.Fatalf("tidied: %+v %v", tidy, err)
	}
	none := AlarmSettings{}
	if err := none.Check(); err != nil || none.AutoAcknowledge == nil {
		t.Fatalf("nil list: %#v %v", none.AutoAcknowledge, err)
	}

	s := openTest(t)
	ctx := context.Background()
	set := DefaultAlarmSettings()
	set.AutoAcknowledge = []string{"tamper"}
	set.Escalation = map[string]int{"1": 1, "2": 1, "3": 1, "4": 1}
	if _, err := s.SetAlarmSettings(ctx, set); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.AlarmSettings(ctx); !got.AutoAcknowledges("tamper") {
		t.Fatalf("saved: %+v", got)
	}
	t0 := time.Now().Add(-time.Hour).UTC().Truncate(time.Millisecond)
	auto, isNew, err := s.StartAlarm(ctx, 1, "tamper", "", t0)
	if err != nil || !isNew {
		t.Fatal(err)
	}
	if !auto.AutoAcknowledged || auto.AckedBy != AutoAckBy || auto.Acked == nil || !auto.Acked.Equal(t0) || auto.State != AlarmAcknowledged {
		t.Fatalf("started: %+v", auto)
	}
	// Open again, it is the same alarm, still acknowledged.
	again, isNew, _ := s.StartAlarm(ctx, 1, "tamper", "", t0.Add(time.Second))
	if isNew || again.ID != auto.ID || !again.AutoAcknowledged || again.State != AlarmAcknowledged {
		t.Fatalf("again: %+v", again)
	}
	got, err := s.Alarm(ctx, auto.ID)
	if err != nil || !got.AutoAcknowledged || got.AckedBy != AutoAckBy || got.State != AlarmAcknowledged {
		t.Fatalf("read: %+v %v", got, err)
	}
	hist, err := s.AlarmHistory(ctx, auto.ID)
	if err != nil || len(hist) != 1 || hist[0].Action != AlarmActionAcknowledged || hist[0].By != AutoAckBy ||
		hist[0].Detail != AutoAckDetail || !hist[0].At.Equal(t0) {
		t.Fatalf("history: %+v %v", hist, err)
	}
	// Other kinds wait as before.
	fire, _, _ := s.StartAlarm(ctx, 1, "fire", "", t0)
	if fire.AutoAcknowledged || fire.Acked != nil || fire.State != AlarmWaiting {
		t.Fatalf("fire: %+v", fire)
	}
	for _, f := range []AlarmFilter{{Unacked: true}, {State: AlarmWaiting}} {
		list, _ := s.Alarms(ctx, f)
		if len(list) != 1 || list[0].ID != fire.ID {
			t.Fatalf("waiting %+v: %+v", f, list)
		}
	}
	if list, _ := s.Alarms(ctx, AlarmFilter{State: AlarmAcknowledged}); len(list) != 1 || list[0].ID != auto.ID {
		t.Fatalf("acknowledged: %+v", list)
	}
	// It never escalates; the fire does.
	up, err := s.EscalateAlarms(ctx, t0.Add(10*time.Minute))
	if err != nil || len(up) != 1 || up[0].ID != fire.ID {
		t.Fatalf("escalated: %+v %v", up, err)
	}
	// It is acknowledged as if someone had: it can still be resolved.
	if _, _, err := s.AcknowledgeAlarm(ctx, auto.ID, "sam", "", t0.Add(time.Minute)); !errors.Is(err, ErrAlarmAcked) {
		t.Fatalf("acknowledge again: %v", err)
	}
	if _, acked, _, err := s.ResolveAlarm(ctx, auto.ID, "sam", "test", "", t0.Add(time.Minute)); err != nil || acked {
		t.Fatalf("resolve: %v %v", acked, err)
	}

	// Reports count it as acknowledged, but not in response times nor
	// as anyone's work.
	if _, _, err := s.AcknowledgeAlarm(ctx, fire.ID, "sam", "", t0.Add(30*time.Second)); err != nil {
		t.Fatal(err)
	}
	rep, err := s.AlarmReport(ctx, ReportFilter{After: t0.Add(-time.Minute), Before: t0.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Totals.Acknowledged != 2 || rep.TimeToAck.Count != 1 || *rep.TimeToAck.MedianSeconds != 30 {
		t.Fatalf("report: %+v %+v", rep.Totals, rep.TimeToAck)
	}
	if len(rep.Operators) != 1 || rep.Operators[0].Username != "sam" || rep.Operators[0].Acknowledged != 1 {
		t.Fatalf("operators: %+v", rep.Operators)
	}
}

func manyKinds(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = "kind_" + strings.Repeat("x", i%50) + string(rune('a'+i/50))
	}
	return out
}
