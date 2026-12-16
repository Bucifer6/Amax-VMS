package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// A restore puts back the backup's settings: cameras, users and their
// passwords, rules, maps, doors, integrations, webhooks and every other
// setting. What happened on the server stays as the server has it, as
// the audit log and the site log's system events do: a restore undoes a change to the settings, not the
// evidence recorded since the backup was made.

// keptTables hold what happened rather than how the server is set up.
// A restore keeps the server's rows of them, which are as new as any,
// and adds the backup's rows the server doesn't have. same lists the
// columns that tell whether the backup's row with an id is the server's
// row with that id. A table comes before the tables that point at it.
var keptTables = []struct{ table, same string }{
	{"alarms", "camera_id, kind, source, started_at"},
	{"bookmarks", "camera_id, start_at, created_by, created_at"},
	{"exports", "sha256, at"},
	{"incidents", "created_by, created_at"},
	{"alarm_notes", "alarm_id, at, author"},
	{"incident_items", "incident_id, type, added_by, added_at"},
	{"door_events", "kind, door_name, at"},
	{"data_records", "source_id, at"},
	{"recording_windows", "camera_id, from_at"},
	{"objects", "camera_id, kind, started_at"},
}

// keptRefs are the columns that point at a kept table's rows. They
// follow a backup's row that has to take a new id.
var keptRefs = map[string][]struct{ table, column, where string }{
	"alarms":    {{"alarm_notes", "alarm_id", ""}, {"alarm_pictures", "alarm_id", ""}, {"incident_items", "ref_id", "type = 'alarm'"}},
	"bookmarks": {{"incident_items", "ref_id", "type = 'bookmark'"}, {"incident_items", "bookmark_id", ""}},
	"exports":   {{"incident_items", "ref_id", "type = 'export'"}},
	"incidents": {{"incident_items", "incident_id", ""}},
}

// sqlStep is one statement of a restore.
type sqlStep struct {
	q    string
	args []any
}

// ErrRestoreNotApplied means a staged restore could not keep what the
// server holds, so it was not applied: the server starts as it was, and
// the backup's files are kept in a "restore-failed-<time>" folder.
var ErrRestoreNotApplied = errors.New("the settings backup was not restored; the server starts with its own settings")

// mergeRestore readies the backup's database in stage to replace the
// database at current, if there is one. It brings the backup's database
// up to this version, keeps the server's history (keptTables), queues
// and state, ends every session, and notes the restore in the audit log.
// Nothing changes unless all of it is done.
func mergeRestore(stage, current string, info restoreInfo) error {
	s, err := Open(stage)
	if err != nil {
		return fmt.Errorf("bring the backup up to this version: %w", err)
	}
	defer s.Close()
	ctx := context.Background()
	conn, err := s.db.Conn(ctx) // ATTACH holds for one connection only
	if err != nil {
		return err
	}
	defer conn.Close()
	// Rows move between tables that point at each other; what is left
	// pointing at nothing is put right at the end.
	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
		return err
	}
	hasOld := false
	if _, err := os.Stat(current); err == nil {
		if _, err := conn.ExecContext(ctx, `ATTACH DATABASE ? AS old`, current); err != nil {
			return fmt.Errorf("open the server's database: %w", err)
		}
		hasOld = true
		defer conn.ExecContext(ctx, `DETACH DATABASE old`)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, st := range []sqlStep{
		// The backup's users, passwords and roles are back, so no session
		// from before stays: not the backup's, which may have been ended
		// since, nor the server's.
		{`DELETE FROM main.sessions`, nil},
		// The backup's webhook messages were sent, or given up, long ago,
		// and its outputs switched off; the server's queues replace them.
		{`DELETE FROM main.webhook_deliveries`, nil},
		{`DELETE FROM main.settings WHERE key = ?`, []any{relayOffsKey}},
		// Recording disks describe the computer the server runs on, not
		// settings: they are the server's own (keepState), never the
		// backup's, whatever a backup file holds. So is the disks' id
		// sequence: the server numbers its disks after its own, and from 1
		// when it has had none.
		{`DELETE FROM main.recording_disk_paths`, nil},
		{`DELETE FROM main.recording_streams`, nil},
		{`DELETE FROM main.recording_disks`, nil},
		{`DELETE FROM main.sqlite_sequence WHERE name = 'recording_disks'`, nil},
		{`DELETE FROM main.settings WHERE key IN (?, ?)`, []any{adoptedServersKey, balanceAtKey}},
		// The site log's system events are what happened to the server
		// and its devices: the server's own are kept below, as the audit
		// log is, never the backup's (a backup made before 0.22 trimmed
		// them may still hold some).
		{`DELETE FROM main.system_events`, nil},
	} {
		if _, err := tx.ExecContext(ctx, st.q, st.args...); err != nil {
			return err
		}
	}
	since := map[string]int64{}
	var audit int64
	if hasOld {
		cols, err := oldColumns(ctx, tx)
		if err != nil {
			return err
		}
		for _, k := range keptTables {
			if since[k.table], err = keepRows(ctx, tx, k.table, k.same); err != nil {
				return fmt.Errorf("keep %s: %w", strings.ReplaceAll(k.table, "_", " "), err)
			}
		}
		// The server's alarms keep their ids, and their pictures with
		// them; a backup has none.
		if has(cols, "event_pictures", "id", "camera_id", "taken_at", "bytes", "jpeg") && has(cols, "alarm_pictures", "alarm_id", "picture_id") {
			for _, q := range []string{
				`INSERT OR REPLACE INTO main.event_pictures (id, camera_id, taken_at, bytes, jpeg)
					SELECT id, camera_id, taken_at, bytes, jpeg FROM old.event_pictures
					WHERE id IN (SELECT picture_id FROM old.alarm_pictures WHERE alarm_id IN (SELECT id FROM main.alarms))`,
				`INSERT OR REPLACE INTO main.alarm_pictures (alarm_id, picture_id)
					SELECT alarm_id, picture_id FROM old.alarm_pictures WHERE alarm_id IN (SELECT id FROM main.alarms)`,
			} {
				if _, err := tx.ExecContext(ctx, q); err != nil {
					return fmt.Errorf("keep alarm pictures: %w", err)
				}
			}
		}
		if err := keepState(ctx, tx, cols); err != nil {
			return err
		}
		if has(cols, "audit", "id", "at", "actor", "action", "target", "ip") {
			if audit, err = keepAudit(ctx, tx); err != nil {
				return fmt.Errorf("keep the audit log: %w", err)
			}
		}
		if err := keepSystemEvents(ctx, tx); err != nil {
			return fmt.Errorf("keep the site log: %w", err)
		}
	} else if err := beganOnEvents(ctx, tx, false); err != nil {
		return err
	}
	// Kept rows whose parent is gone; a door event keeps its door's name
	// when the door is gone.
	for _, q := range []string{
		`DELETE FROM main.alarm_notes WHERE alarm_id NOT IN (SELECT id FROM main.alarms)`,
		`DELETE FROM main.alarm_pictures WHERE alarm_id NOT IN (SELECT id FROM main.alarms)`,
		`DELETE FROM main.event_pictures WHERE id NOT IN (SELECT picture_id FROM main.alarm_pictures)`,
		`DELETE FROM main.incident_items WHERE incident_id NOT IN (SELECT id FROM main.incidents)`,
		`UPDATE main.door_events SET door_id = NULL WHERE door_id IS NOT NULL AND door_id NOT IN (SELECT id FROM main.doors)`,
	} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	m := info.Manifest
	target := fmt.Sprintf("backup of %s from %s (%s): %d cameras, %d users, %d rules; %d audit entries since kept; %s, %s, %s and %s since kept; every session ended, so everyone signs in again",
		m.Host, m.Created.Format(time.RFC3339), m.Version, m.Cameras, m.Users, m.Rules, audit,
		howMany(since["alarms"], "alarm"), howMany(since["incidents"], "incident"), howMany(since["bookmarks"], "bookmark"), howMany(since["exports"], "export"))
	actor, ip := info.By.Actor, info.By.IP
	if actor == "" {
		actor = "server computer"
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO main.audit (at, actor, action, target, ip) VALUES (?, ?, ?, ?, ?)`,
		time.Now().UTC().Unix(), actor, "settings.restored", target, ip); err != nil {
		return err
	}
	return tx.Commit()
}

// howMany says how many of a thing there are.
func howMany(n int64, thing string) string {
	if n == 1 {
		return "1 " + thing
	}
	return strconv.FormatInt(n, 10) + " " + thing + "s"
}

// oldColumns lists the columns of each table in the server's database,
// which can be from an earlier version than this one if the server was
// upgraded while the restore waited.
func oldColumns(ctx context.Context, tx *sql.Tx) (map[string]map[string]bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT t.name, c.name FROM old.sqlite_master t JOIN pragma_table_info(t.name, 'old') c WHERE t.type = 'table'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols := map[string]map[string]bool{}
	for rows.Next() {
		var table, col string
		if err := rows.Scan(&table, &col); err != nil {
			return nil, err
		}
		if cols[table] == nil {
			cols[table] = map[string]bool{}
		}
		cols[table][col] = true
	}
	return cols, rows.Err()
}

// has reports whether the server's database has a table with all of the
// columns.
func has(cols map[string]map[string]bool, table string, names ...string) bool {
	for _, n := range names {
		if !cols[table][n] {
			return false
		}
	}
	return len(cols[table]) > 0
}

// sharedColumns lists, quoted, the columns of a table that both
// databases have.
func sharedColumns(ctx context.Context, tx *sql.Tx, table string) (string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT m.name FROM pragma_table_info(?1, 'main') m JOIN pragma_table_info(?1, 'old') o ON o.name = m.name ORDER BY m.cid`, table)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var cols []string
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			return "", err
		}
		cols = append(cols, `"`+c+`"`)
	}
	return strings.Join(cols, ", "), rows.Err()
}

// keepRows puts the server's rows of a table in the backup's database,
// with their ids, and returns how many of them the backup didn't have.
//
// The backup's rows with an id the server has used are the server's
// rows as they were (the columns in same match), which the server's
// replace, or ones the server deleted since, which stay deleted. Where the server
// has a different row with that id (a backup from another server, or
// ids an earlier restore used twice), the backup's row takes a new id
// above any either used, and what points at it follows. The backup's
// rows with higher ids, which the server never had, stay as they are.
func keepRows(ctx context.Context, tx *sql.Tx, table, same string) (int64, error) {
	cols, err := sharedColumns(ctx, tx, table)
	if err != nil || cols == "" {
		return 0, err // a table the server's database doesn't have
	}
	var match []string
	for c := range strings.SplitSeq(same, ", ") {
		match = append(match, "m."+c+" IS o."+c)
	}
	sameRow := strings.Join(match, " AND ")
	var used, top, since int64
	if err := tx.QueryRowContext(ctx, `SELECT max(coalesce((SELECT max(id) FROM old.`+table+`), 0),
		coalesce((SELECT max(seq) FROM old.sqlite_sequence WHERE name = ?), 0))`, table).Scan(&used); err != nil {
		return 0, err
	}
	if err := tx.QueryRowContext(ctx, `SELECT max(?, coalesce((SELECT max(id) FROM main.`+table+`), 0),
		coalesce((SELECT max(seq) FROM main.sqlite_sequence WHERE name = ?), 0))`, used, table).Scan(&top); err != nil {
		return 0, err
	}
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM old.`+table+` o
		WHERE NOT EXISTS (SELECT 1 FROM main.`+table+` m WHERE m.id = o.id AND `+sameRow+`)`).Scan(&since); err != nil {
		return 0, err
	}
	steps := []sqlStep{
		{`DROP TABLE IF EXISTS temp.moved`, nil},
		{`CREATE TEMP TABLE moved (old_id INTEGER PRIMARY KEY, new_id INTEGER NOT NULL)`, nil},
		{`INSERT INTO temp.moved SELECT m.id, ? + row_number() OVER (ORDER BY m.id)
			FROM main.` + table + ` m JOIN old.` + table + ` o ON o.id = m.id WHERE NOT (` + sameRow + `)`, []any{top}},
		{`DELETE FROM main.` + table + ` WHERE id <= ? AND id NOT IN (SELECT old_id FROM temp.moved)`, []any{used}},
		{`UPDATE main.` + table + ` SET id = (SELECT new_id FROM temp.moved WHERE old_id = ` + table + `.id)
			WHERE id IN (SELECT old_id FROM temp.moved)`, nil},
	}
	for _, ref := range keptRefs[table] {
		where := ref.column + ` IN (SELECT old_id FROM temp.moved)`
		if ref.where != "" {
			where = ref.where + ` AND ` + where
		}
		steps = append(steps, sqlStep{`UPDATE main.` + ref.table + ` SET ` + ref.column + ` = (SELECT new_id FROM temp.moved WHERE old_id = ` +
			ref.table + `.` + ref.column + `) WHERE ` + where, nil})
	}
	steps = append(steps,
		sqlStep{`INSERT INTO main.` + table + ` (` + cols + `) SELECT ` + cols + ` FROM old.` + table + ` ORDER BY id`, nil},
		sqlStep{`DROP TABLE temp.moved`, nil})
	for _, st := range steps {
		if _, err := tx.ExecContext(ctx, st.q, st.args...); err != nil {
			return 0, err
		}
	}
	return since, nil
}

// keepState keeps what the server knows that changes as it runs, where
// the backup has the same thing: where it has read each access system's
// events up to, when it last heard from each system and integration,
// the state of each input point, the last two-factor code each user
// gave (so it can't be given again), the webhook messages waiting to be
// sent, the camera outputs waiting to be switched off, when the
// settings were last backed up, and when cameras began recording on
// events. It keeps the server's recording disks, the disk each stream
// records onto, the disks' scans and their settings, which describe
// this computer. It also moves every id sequence past the server's, so
// no id the server used is used again.
func keepState(ctx context.Context, tx *sql.Tx, cols map[string]map[string]bool) error {
	var steps []sqlStep
	add := func(ok bool, q string, args ...any) {
		if ok {
			steps = append(steps, sqlStep{q, args})
		}
	}
	// The backup's were deleted (mergeRestore); a server from before
	// recording disks has none, and makes its first at its next start.
	for _, table := range []string{"recording_disks", "recording_streams", "recording_disk_paths"} {
		shared, err := sharedColumns(ctx, tx, table)
		if err != nil {
			return err
		}
		add(shared != "", `INSERT INTO main.`+table+` (`+shared+`) SELECT `+shared+` FROM old.`+table)
	}
	add(has(cols, "access_systems", "id", "kind", "address", "event_cursor", "last_seen"), `UPDATE main.access_systems SET
		event_cursor = CASE WHEN o.event_cursor > coalesce(access_systems.event_cursor, -1) THEN o.event_cursor ELSE access_systems.event_cursor END,
		last_seen = CASE WHEN o.last_seen > coalesce(access_systems.last_seen, -1) THEN o.last_seen ELSE access_systems.last_seen END
		FROM old.access_systems o WHERE o.id = access_systems.id AND o.kind = access_systems.kind AND o.address = access_systems.address`)
	add(has(cols, "integrations", "id", "type", "last_message"), `UPDATE main.integrations SET last_message = o.last_message
		FROM old.integrations o WHERE o.id = integrations.id AND o.type = integrations.type AND o.last_message > coalesce(integrations.last_message, -1)`)
	add(has(cols, "points", "integration_id", "key", "state", "text", "changed_at") && has(cols, "integrations", "id", "type"), `UPDATE main.points SET
		state = o.state, text = o.text, changed_at = o.changed_at
		FROM old.points o JOIN old.integrations oi ON oi.id = o.integration_id JOIN main.integrations mi ON mi.id = oi.id AND mi.type = oi.type
		WHERE o.integration_id = points.integration_id AND o.key = points.key AND o.changed_at > points.changed_at`)
	add(has(cols, "users", "id", "username", "totp_last"), `UPDATE main.users SET totp_last = o.totp_last
		FROM old.users o WHERE o.id = users.id AND o.username = users.username AND o.totp_last > users.totp_last`)
	wd, err := sharedColumns(ctx, tx, "webhook_deliveries")
	if err != nil {
		return err
	}
	// Messages for a webhook the backup has too, at the same address.
	add(wd != "" && has(cols, "webhooks", "id", "url"), `INSERT INTO main.webhook_deliveries (`+wd+`) SELECT `+wd+` FROM old.webhook_deliveries d
		WHERE EXISTS (SELECT 1 FROM main.webhooks w JOIN old.webhooks o ON o.id = w.id AND o.url = w.url WHERE w.id = d.webhook_id) ORDER BY d.id`)
	settings := has(cols, "settings", "key", "value")
	add(settings, `INSERT INTO main.settings (key, value) SELECT key, value FROM old.settings WHERE key = ?`, relayOffsKey)
	add(settings, `INSERT INTO main.settings (key, value) SELECT key, value FROM old.settings WHERE key IN (?, ?)`, adoptedServersKey, balanceAtKey)
	// The later of the two: when the settings were last backed up, and
	// when alarms began to escalate (older ones never do).
	for _, key := range []string{lastBackupKey, escalateFromKey} {
		add(settings, `INSERT INTO main.settings (key, value) SELECT key, value FROM old.settings WHERE key = ?1
			AND CAST(value AS INTEGER) > coalesce((SELECT CAST(value AS INTEGER) FROM main.settings WHERE key = ?1), -1)
			ON CONFLICT (key) DO UPDATE SET value = excluded.value`, key)
	}
	sequences := has(cols, "sqlite_sequence", "name", "seq")
	add(sequences, `INSERT INTO main.sqlite_sequence (name, seq) SELECT o.name, max(o.seq) FROM old.sqlite_sequence o
		WHERE o.name IN (SELECT name FROM main.sqlite_master WHERE type = 'table') AND o.name NOT IN (SELECT name FROM main.sqlite_sequence)
		GROUP BY o.name`)
	add(sequences, `UPDATE main.sqlite_sequence SET seq = (SELECT max(o.seq) FROM old.sqlite_sequence o WHERE o.name = sqlite_sequence.name)
		WHERE (SELECT max(o.seq) FROM old.sqlite_sequence o WHERE o.name = sqlite_sequence.name) > seq`)
	for _, st := range steps {
		if _, err := tx.ExecContext(ctx, st.q, st.args...); err != nil {
			return err
		}
	}
	return beganOnEvents(ctx, tx, has(cols, "cameras", "id", "device_url", "record_mode", "record_mode_since"))
}

// beganOnEvents sets when each camera that records on events began to do
// so: what the server had, if the server's camera was the same one
// recording the same way, or else now. The sweep judges only video recorded since
// then by the events around it, so video the server recorded in another
// mode, or for another camera, is kept as that left it.
func beganOnEvents(ctx context.Context, tx *sql.Tx, withOld bool) error {
	now := time.Now().UTC().UnixMilli()
	q := `UPDATE main.cameras SET record_mode_since = ? WHERE record_mode IN ('motion', 'detections')`
	if withOld {
		q = `UPDATE main.cameras SET record_mode_since = coalesce((SELECT max(cameras.record_mode_since, o.record_mode_since) FROM old.cameras o
			WHERE o.id = cameras.id AND o.device_url = cameras.device_url AND o.record_mode = cameras.record_mode), ?)
			WHERE record_mode IN ('motion', 'detections')`
	}
	_, err := tx.ExecContext(ctx, q, now)
	return err
}

// keepAudit carries the audit log over a restore. The backup's database
// has the log as it was when the backup was made; every entry the server
// wrote that is not in it (since then, or on another server) is added
// after it, and then the restore itself. So a restore can't wind the
// log back and hide what was done before it. It returns how many it
// added.
func keepAudit(ctx context.Context, tx *sql.Tx) (int64, error) {
	// An entry is in the backup when the same id has the same entry.
	res, err := tx.ExecContext(ctx, `INSERT INTO main.audit (at, actor, action, target, ip)
		SELECT o.at, o.actor, o.action, o.target, o.ip FROM old.audit o
		LEFT JOIN main.audit m ON m.id = o.id AND m.at = o.at AND m.actor = o.actor AND m.action = o.action AND m.target = o.target AND m.ip = o.ip
		WHERE m.id IS NULL ORDER BY o.id`)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// keepSystemEvents puts the server's system events (the site log) in
// the backup's database, with their ids: all of them, as the backup
// holds none.
func keepSystemEvents(ctx context.Context, tx *sql.Tx) error {
	cols, err := sharedColumns(ctx, tx, "system_events")
	if err != nil || cols == "" {
		return err // a server from before the site log
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO main.system_events (`+cols+`) SELECT `+cols+` FROM old.system_events ORDER BY id`)
	return err
}

// restoreFailed sets a restore that could not be applied aside, in a
// "restore-failed-<time>" folder, so it is not tried again at every
// start, and notes it in the server's audit log.
func restoreFailed(dataDir, stage, current string, info restoreInfo, why error) error {
	err := fmt.Errorf("%w: %v", ErrRestoreNotApplied, why)
	aside := filepath.Join(dataDir, "restore-failed-"+time.Now().UTC().Format("20060102-150405"))
	if rerr := os.Rename(stage, aside); rerr != nil {
		err = fmt.Errorf("%w; it is tried again at the next start (%v)", err, rerr)
	}
	if _, serr := os.Stat(current); serr != nil {
		return err
	}
	db, oerr := sql.Open("sqlite", current)
	if oerr != nil {
		return err
	}
	defer db.Close()
	actor := info.By.Actor
	if actor == "" {
		actor = "server computer"
	}
	m := info.Manifest
	_, _ = db.Exec(`INSERT INTO audit (at, actor, action, target, ip) VALUES (?, ?, ?, ?, ?)`, time.Now().UTC().Unix(), actor, "settings.restore_failed",
		fmt.Sprintf("backup of %s from %s (%s) not restored: %v", m.Host, m.Created.Format(time.RFC3339), m.Version, why), info.By.IP)
	return err
}
