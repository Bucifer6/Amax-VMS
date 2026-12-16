package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// restoreInto stages data in dir, closes s and applies the restore, as
// the server does at its next start, and opens the result.
func restoreInto(t *testing.T, s *Store, dir string, data []byte) *Store {
	t.Helper()
	ctx := context.Background()
	if _, err := StageRestore(ctx, dir, data, "correct horse", RestoredBy{Actor: "amy", IP: "10.0.0.9"}); err != nil {
		t.Fatal(err)
	}
	if s != nil {
		s.Close()
	}
	if ok, err := ApplyRestore(dir); !ok || err != nil {
		t.Fatalf("apply %v %v", ok, err)
	}
	r, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return r
}

// one reads a single number.
func one(t *testing.T, s *Store, q string, args ...any) int64 {
	t.Helper()
	var n int64
	if err := s.db.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return n
}

// noBrokenLinks fails if a row points at one that is not there.
func noBrokenLinks(t *testing.T, s *Store) {
	t.Helper()
	rows, err := s.db.Query(`PRAGMA foreign_key_check`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var table, parent string
		var rowid, fk any
		if err := rows.Scan(&table, &rowid, &parent, &fk); err != nil {
			t.Fatal(err)
		}
		t.Errorf("%s row %v points at a missing %s", table, rowid, parent)
	}
}

// Restoring a settings backup to undo a bad change must not undo what
// happened since: the alarms, notes, incidents, bookmarks, exports,
// door events, external data, on-demand recording and saved people and
// vehicles stay, with the ids the audit log names, and new ones never
// get an id one of them had (REST-1). Before, the backup's database
// replaced all of it.
func TestRestoreKeepsWhatHappenedSinceTheBackup(t *testing.T) {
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
	t0 := time.Now().Add(-2 * time.Hour).UTC().Truncate(time.Second)
	before, _, err := s.StartAlarm(ctx, cam.ID, "tamper", "", t0)
	if err != nil {
		t.Fatal(err)
	}
	gone := Bookmark{CameraID: cam.ID, Start: t0, Note: "deleted after the backup", By: "amy"}
	if err := s.AddBookmark(ctx, &gone); err != nil {
		t.Fatal(err)
	}
	data, _, err := s.Backup(ctx, "correct horse", "test")
	if err != nil {
		t.Fatal(err)
	}

	// Since the backup: the old alarm acknowledged, a new one with a
	// note, an incident holding both and a bookmark, an export, and the
	// rest of the history.
	t1 := t0.Add(time.Hour)
	if _, _, err := s.AckAlarm(ctx, before.ID, "sam", t1); err != nil {
		t.Fatal(err)
	}
	after, _, err := s.StartAlarm(ctx, cam.ID, "intrusion", "Zone 2", t1)
	if err != nil {
		t.Fatal(err)
	}
	note, err := s.AddAlarmNote(ctx, after.ID, "sam", "Van at the gate", t1)
	if err != nil {
		t.Fatal(err)
	}
	mark := Bookmark{CameraID: cam.ID, Start: t1, Note: "van", By: "sam"}
	if err := s.AddBookmark(ctx, &mark); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteBookmark(ctx, gone.ID); err != nil {
		t.Fatal(err)
	}
	inc := Incident{Title: "Van at the gate", Priority: 2, CreatedBy: "sam"}
	items, err := s.CreateIncident(ctx, &inc, []IncidentItem{
		{Type: "alarm", RefID: before.ID, CameraID: cam.ID, At: t0},
		{Type: "alarm", RefID: after.ID, CameraID: cam.ID, At: t1},
		{Type: "bookmark", RefID: mark.ID, CameraID: cam.ID, At: t1},
	}, t1)
	if err != nil {
		t.Fatal(err)
	}
	exp := Export{CameraID: cam.ID, CameraName: "Gate", Start: t1, End: t1.Add(time.Minute), Stream: "main", Bytes: 10,
		SHA256: strings.Repeat("ab", 32), By: "sam", At: t1}
	if err := s.AddExport(ctx, &exp); err != nil {
		t.Fatal(err)
	}
	if err := s.AddRecordingWindow(ctx, cam.ID, t1, t1.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO door_events (door_id, door_name, kind, at) VALUES (NULL, 'Front', 'forced', ?)`,
		`INSERT INTO data_records (source_id, at, text) VALUES (1, ?, 'plate AB12 CDE')`,
		`INSERT INTO objects (camera_id, kind, class, started_at, ended_at) VALUES (1, 'vehicle', 'car', ?, ?)`,
	} {
		args := []any{t1.UnixMilli()}
		if strings.Count(q, "?") == 2 {
			args = append(args, t1.UnixMilli())
		}
		if _, err := s.db.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	tables := []string{"alarms", "alarm_notes", "bookmarks", "incidents", "incident_items", "exports", "door_events", "data_records", "recording_windows", "objects"}
	want := map[string]int64{}
	for _, table := range tables {
		want[table] = one(t, s, `SELECT count(*) FROM `+table)
	}
	maxAlarm := one(t, s, `SELECT max(id) FROM alarms`)
	maxIncident := one(t, s, `SELECT max(id) FROM incidents`)

	r := restoreInto(t, s, dir, data)
	for _, table := range tables {
		if got := one(t, r, `SELECT count(*) FROM `+table); got != want[table] {
			t.Errorf("%s: %d rows after the restore, want %d", table, got, want[table])
		}
	}
	if a, err := r.Alarm(ctx, before.ID); err != nil || a.AckedBy != "sam" {
		t.Errorf("the alarm acknowledged since the backup: %+v %v", a, err)
	}
	if a, err := r.Alarm(ctx, after.ID); err != nil || a.Kind != "intrusion" {
		t.Errorf("the alarm raised since the backup: %+v %v", a, err)
	}
	if notes, err := r.AlarmNotes(ctx, after.ID); err != nil || len(notes) != 1 || notes[0].ID != note.ID {
		t.Errorf("its note: %+v %v", notes, err)
	}
	got, gotItems, err := r.Incident(ctx, inc.ID, nil)
	if err != nil || got.Title != inc.Title || len(gotItems) != len(items) {
		t.Fatalf("the incident: %+v %+v %v", got, gotItems, err)
	}
	for _, it := range gotItems {
		if it.Type == "alarm" && it.Alarm == nil || it.Type == "bookmark" && it.Bookmark == nil {
			t.Errorf("incident item %+v lost what it holds", it)
		}
	}
	if _, err := r.Bookmark(ctx, gone.ID); err == nil {
		t.Error("a bookmark deleted since the backup came back")
	}
	if found, err := r.ExportsWithHash(ctx, exp.SHA256); err != nil || len(found) != 1 || found[0].ID != exp.ID {
		t.Errorf("the export record: %+v %v", found, err)
	}
	if w, err := r.RecordingWindows(ctx, time.Time{}); err != nil || len(w[cam.ID]) != 1 {
		t.Errorf("the on-demand recording: %+v %v", w, err)
	}
	noBrokenLinks(t, r)

	// New ones follow on from the server's, not the backup's.
	next, _, err := r.StartAlarm(ctx, cam.ID, "fire", "", time.Now())
	if err != nil || next.ID <= maxAlarm {
		t.Errorf("a new alarm got id %d; the server had used up to %d (%v)", next.ID, maxAlarm, err)
	}
	ni := Incident{Title: "After the restore", Priority: 2, CreatedBy: "amy"}
	if _, err := r.CreateIncident(ctx, &ni, nil, time.Now()); err != nil || ni.ID <= maxIncident {
		t.Errorf("a new incident got id %d; the server had used up to %d (%v)", ni.ID, maxIncident, err)
	}
	log, err := r.AuditLog(ctx, 1)
	if err != nil || len(log) != 1 || log[0].Action != "settings.restored" ||
		!strings.Contains(log[0].Target, "1 alarm, 1 incident, 3 bookmarks and 1 export since kept") {
		t.Errorf("restore entry %+v %v", log, err)
	}
}

// A backup from another server, restored onto one with its own history,
// keeps both: where both have a row with the same id, the backup's gets
// a new one, and what points at it follows.
func TestRestoreOntoAServerWithItsOwnHistory(t *testing.T) {
	ctx := context.Background()
	old := openTest(t)
	cam := Camera{Name: "Gate", DeviceURL: "http://192.0.2.1/onvif/device_service"}
	if err := old.AddCamera(ctx, &cam); err != nil {
		t.Fatal(err)
	}
	t0 := time.Now().Add(-48 * time.Hour).UTC().Truncate(time.Second)
	var theirs []Alarm
	for i := range 3 {
		a, _, err := old.StartAlarm(ctx, cam.ID, "tamper", fmt.Sprint("Zone ", i+1), t0.Add(time.Duration(i)*time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		theirs = append(theirs, a)
	}
	if _, err := old.AddAlarmNote(ctx, theirs[0].ID, "amy", "first", t0); err != nil {
		t.Fatal(err)
	}
	inc := Incident{Title: "Theirs", Priority: 2, CreatedBy: "amy"}
	if _, err := old.CreateIncident(ctx, &inc, []IncidentItem{{Type: "alarm", RefID: theirs[0].ID, CameraID: cam.ID, At: t0}}, t0); err != nil {
		t.Fatal(err)
	}
	data, _, err := old.Backup(ctx, "correct horse", "test")
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddCamera(ctx, &Camera{Name: "Test", DeviceURL: "http://192.0.2.9/onvif/device_service"}); err != nil {
		t.Fatal(err)
	}
	mine, _, err := s.StartAlarm(ctx, 1, "fire", "", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	r := restoreInto(t, s, dir, data)

	if a, err := r.Alarm(ctx, mine.ID); err != nil || a.Kind != "fire" {
		t.Errorf("the server's own alarm %d: %+v %v", mine.ID, a, err)
	}
	if n := one(t, r, `SELECT count(*) FROM alarms`); n != 4 {
		t.Errorf("%d alarms, want the backup's 3 and the server's 1", n)
	}
	moved := one(t, r, `SELECT id FROM alarms WHERE kind = 'tamper' AND started_at = ?`, theirs[0].Started.UnixMilli())
	if moved <= theirs[2].ID {
		t.Errorf("the backup's alarm 1 has id %d; ids up to %d were in use", moved, theirs[2].ID)
	}
	for _, a := range theirs[1:] {
		if got, err := r.Alarm(ctx, a.ID); err != nil || !got.Started.Equal(a.Started) {
			t.Errorf("the backup's alarm %d: %+v %v", a.ID, got, err)
		}
	}
	if notes, err := r.AlarmNotes(ctx, moved); err != nil || len(notes) != 1 || notes[0].Text != "first" {
		t.Errorf("the note on the backup's alarm 1: %+v %v", notes, err)
	}
	var item int64
	if err := r.db.QueryRow(`SELECT i.ref_id FROM incident_items i JOIN incidents n ON n.id = i.incident_id WHERE n.title = 'Theirs'`).Scan(&item); err != nil || item != moved {
		t.Errorf("the backup's incident holds alarm %d, want %d (%v)", item, moved, err)
	}
	noBrokenLinks(t, r)
}

// A restore signs everyone out (REST-2). The backup holds the sessions
// that were open when it was made; restoring them brought back sessions
// ended since, by signing out, a password change or an admin, and those
// of users disabled since. The server's own sessions can't stay either:
// the restore puts back the backup's users, passwords and roles.
func TestRestoreEndsEverySession(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	u, err := s.AddUser(ctx, "admin2", "admin password 1", RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	ended, _, _, err := s.NewSession(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	data, _, err := s.Backup(ctx, "correct horse", "test")
	if err != nil {
		t.Fatal(err)
	}
	pw := "new password 22"
	if _, err := s.UpdateUser(ctx, u.ID, UserUpdate{Password: &pw}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.UserForSession(ctx, ended); err == nil {
		t.Fatal("a password change left the session open")
	}
	current, _, _, err := s.NewSession(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	r := restoreInto(t, s, dir, data)
	for name, token := range map[string]string{"ended before the restore": ended, "open at the restore": current} {
		if got, _, err := r.UserForSession(ctx, token); err == nil {
			t.Errorf("a session %s works after it, as %q", name, got.Username)
		}
	}
	log, err := r.AuditLog(ctx, 1)
	if err != nil || len(log) != 1 || !strings.Contains(log[0].Target, "everyone signs in again") {
		t.Errorf("restore entry %+v %v", log, err)
	}
}

// A camera that records on events keeps the video recorded before the
// restore when its mode was different on the server: the restore changes
// its mode, and video from before a change is kept as the earlier mode
// left it. When the mode is the same, what the server knew stays.
func TestRestoreChangesWhenACameraBeganRecordingOnEvents(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	same := Camera{Name: "Gate", DeviceURL: "http://192.0.2.1/onvif/device_service"}
	changed := Camera{Name: "Yard", DeviceURL: "http://192.0.2.2/onvif/device_service"}
	for _, c := range []*Camera{&same, &changed} {
		if err := s.AddCamera(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	motion := RecordMotion
	for _, id := range []int64{same.ID, changed.ID} {
		if _, err := s.UpdateCamera(ctx, id, CameraUpdate{RecordMode: &motion}); err != nil {
			t.Fatal(err)
		}
	}
	data, _, err := s.Backup(ctx, "correct horse", "test")
	if err != nil {
		t.Fatal(err)
	}
	all := RecordContinuous
	if _, err := s.UpdateCamera(ctx, changed.ID, CameraUpdate{RecordMode: &all}); err != nil {
		t.Fatal(err)
	}
	kept, err := s.Camera(ctx, same.ID)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	r := restoreInto(t, s, dir, data)
	if c, err := r.Camera(ctx, same.ID); err != nil || !c.RecordModeSince.Equal(kept.RecordModeSince) {
		t.Errorf("same mode: since %v, want %v (%v)", c.RecordModeSince, kept.RecordModeSince, err)
	}
	if c, err := r.Camera(ctx, changed.ID); err != nil || c.RecordMode != RecordMotion || c.RecordModeSince.Before(start.Truncate(time.Millisecond)) {
		t.Errorf("mode changed by the restore: %s since %v, want motion since the restore (%v)", c.RecordMode, c.RecordModeSince, err)
	}
}

// Webhook messages waiting to be sent, pending switch-offs of camera
// outputs and when the settings were last backed up are the server's, not
// the backup's.
func TestRestoreKeepsTheServersQueues(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO webhooks (url, events, secret_enc, created_at) VALUES ('https://hooks.example/a', '["*"]', '', 0)`); err != nil {
		t.Fatal(err)
	}
	queue := func(id string) {
		if _, err := s.db.Exec(`INSERT INTO webhook_deliveries (webhook_id, event_id, event_type, body, created_at, next_at) VALUES (1, ?, 'alarm.started', '{}', 0, 0)`, id); err != nil {
			t.Fatal(err)
		}
	}
	queue("sent-since")
	if err := s.SetRelayOffs(ctx, []RelayOff{{CameraID: 1, Token: "stale", At: time.Now().Add(-time.Hour)}}); err != nil {
		t.Fatal(err)
	}
	data, _, err := s.Backup(ctx, "correct horse", "test")
	if err != nil {
		t.Fatal(err)
	}
	backedUp := time.Now().Truncate(time.Millisecond)
	if err := s.SetLastBackup(ctx, backedUp); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`DELETE FROM webhook_deliveries`); err != nil {
		t.Fatal(err)
	}
	queue("waiting")
	pending := []RelayOff{{CameraID: 1, Token: "siren", At: time.Now().Add(time.Minute)}}
	if err := s.SetRelayOffs(ctx, pending); err != nil {
		t.Fatal(err)
	}
	r := restoreInto(t, s, dir, data)
	var ids []string
	rows, err := r.db.Query(`SELECT event_id FROM webhook_deliveries ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id string
		rows.Scan(&id)
		ids = append(ids, id)
	}
	rows.Close()
	if strings.Join(ids, ",") != "waiting" {
		t.Errorf("webhook queue after the restore: %v, want the server's", ids)
	}
	if offs, err := r.RelayOffs(ctx); err != nil || len(offs) != 1 || offs[0].Token != "siren" {
		t.Errorf("pending switch-offs: %+v %v", offs, err)
	}
	if at, err := r.LastBackup(ctx); err != nil || !at.Equal(backedUp) {
		t.Errorf("last backup %v, want %v (%v)", at, backedUp, err)
	}
}

// A restore that can't carry the server's history over is not applied:
// the server starts as it was, and says why, rather than lose it.
func TestRestoreThatCantKeepTheHistoryIsNotApplied(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddCamera(ctx, &Camera{Name: "Gate", DeviceURL: "http://192.0.2.1/onvif/device_service"}); err != nil {
		t.Fatal(err)
	}
	data, _, err := s.Backup(ctx, "correct horse", "test")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.StartAlarm(ctx, 1, "fire", "", time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := StageRestore(ctx, dir, data, "correct horse", RestoredBy{Actor: "amy", IP: "10.0.0.9"}); err != nil {
		t.Fatal(err)
	}
	s.Close()
	// The backup's database can't be brought up to this version.
	staged, err := sql.Open("sqlite", filepath.Join(dir, restoreDir, "amaxvms.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := staged.Exec(`DROP TABLE alarm_notes; DROP TABLE alarms; CREATE VIEW alarms AS SELECT 1 AS id`); err != nil {
		t.Fatal(err)
	}
	staged.Close()
	ok, err := ApplyRestore(dir)
	if ok || err == nil || !strings.Contains(err.Error(), "not restored") {
		t.Fatalf("apply %v %v, want it not applied", ok, err)
	}
	if RestorePending(dir) {
		t.Error("the restore is still waiting, to be tried at every start")
	}
	if set, _ := filepath.Glob(filepath.Join(dir, "restore-failed-*", "amaxvms.db")); len(set) != 1 {
		t.Errorf("the backup was not set aside: %v", set)
	}
	if _, err := os.Stat(filepath.Join(dir, "amaxvms.db")); err != nil {
		t.Fatal(err)
	}
	r, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	log, err := r.AuditLog(ctx, 1)
	if err != nil || len(log) != 1 || log[0].Action != "settings.restore_failed" || log[0].Actor != "amy" {
		t.Errorf("audit after a restore that was not applied: %+v %v", log, err)
	}
}

// A backup made by v0.18 restores, and so does any backup onto a server
// whose database is still v0.18's (upgraded while the restore waited).
func TestRestoreAcrossVersions(t *testing.T) {
	ctx := context.Background()
	v018 := t.TempDir()
	token := openV018(t, v018)
	data, _, err := BackupFolder(ctx, v018, "correct horse", "0.18.4")
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	mine, _, err := s.StartAlarm(ctx, 1, "intrusion", "Zone 9", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	r := restoreInto(t, s, dir, data)
	if _, _, err := r.UserForSession(ctx, token); err == nil {
		t.Error("a v0.18 backup's session works after the restore")
	}
	if n := one(t, r, `SELECT count(*) FROM alarms`); n != 2 {
		t.Errorf("%d alarms, want the backup's fire alarm and the server's", n)
	}
	if a, err := r.Alarm(ctx, mine.ID); err != nil || a.Kind != "intrusion" {
		// The backup's alarm 1 is a different one, so it moved.
		t.Errorf("the server's alarm: %+v %v", a, err)
	}
	noBrokenLinks(t, r)

	// Now the other way round: the server's database is v0.18's.
	newer := openTest(t)
	if err := newer.AddCamera(ctx, &Camera{Name: "Gate", DeviceURL: "http://192.0.2.1/onvif/device_service"}); err != nil {
		t.Fatal(err)
	}
	data, _, err = newer.Backup(ctx, "correct horse", "test")
	if err != nil {
		t.Fatal(err)
	}
	r2 := restoreInto(t, nil, v018, data)
	if n := one(t, r2, `SELECT count(*) FROM audit`); n < 730 {
		t.Errorf("%d audit entries; the server had 730", n)
	}
	if a, err := r2.Alarms(ctx, AlarmFilter{}); err != nil || len(a) != 1 || a[0].Kind != "fire" {
		t.Errorf("the server's alarms: %+v %v", a, err)
	}
	if cams, err := r2.Cameras(ctx); err != nil || len(cams) != 1 {
		t.Errorf("the backup's cameras: %+v %v", cams, err)
	}
}

// The site log's system events are what happened, like the audit log: a
// restore keeps the server's own, those since the backup included, and
// a backup does not carry them (they are many, and not settings).
func TestRestoreKeepsTheSiteLog(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	if _, err := s.AddSystemEvent(ctx, SystemEvent{At: t0, Type: "server", Severity: "info", Code: "before.backup"}); err != nil {
		t.Fatal(err)
	}
	data, _, err := s.Backup(ctx, "correct horse", "test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddSystemEvent(ctx, SystemEvent{At: t0.Add(time.Minute), Type: "device", Severity: "warning",
		SourceKind: "camera", SourceID: 1, SourceName: "Gate", Code: "camera.offline"}); err != nil {
		t.Fatal(err)
	}
	codes := func(s *Store) string {
		t.Helper()
		rows, err := s.db.Query(`SELECT code FROM system_events ORDER BY id`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var c string
			if err := rows.Scan(&c); err != nil {
				t.Fatal(err)
			}
			out = append(out, c)
		}
		return strings.Join(out, " ")
	}
	r := restoreInto(t, s, dir, data)
	if got := codes(r); got != "before.backup camera.offline" {
		t.Errorf("site log after the restore: %q", got)
	}
	// A new server restored from the backup starts with no site log.
	fresh := restoreInto(t, nil, t.TempDir(), data)
	if got := codes(fresh); got != "" {
		t.Errorf("the backup carried the site log: %q", got)
	}
}
