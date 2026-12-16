package store

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"strings"
	"time"
)

// camera_devices keeps what the devices table shows about each camera
// that only the camera itself can say (its MAC address and the ports it
// serves on), as last read, so opening the table makes no camera calls.
// A camera with no row has never been read: cameras added before this
// table, until the server's first check.
const cameraDevicesSchema = `
CREATE TABLE IF NOT EXISTS camera_devices (
	camera_id   INTEGER PRIMARY KEY REFERENCES cameras(id) ON DELETE CASCADE,
	mac         TEXT NOT NULL DEFAULT '',
	http_port   INTEGER NOT NULL DEFAULT 0,
	https_port  INTEGER NOT NULL DEFAULT 0,
	rtsp_port   INTEGER NOT NULL DEFAULT 0,
	checked_at  INTEGER NOT NULL DEFAULT 0,
	read_at     INTEGER NOT NULL DEFAULT 0,
	error       TEXT NOT NULL DEFAULT '',
	replaced_at INTEGER NOT NULL DEFAULT 0
);
`

// DeviceFacts is what a check read from a camera itself.
type DeviceFacts struct {
	MAC string
	// The ports the camera serves ONVIF and web pages (HTTP, HTTPS) and
	// video (RTSP) on; 0 when it did not say, or the protocol is off.
	HTTPPort, HTTPSPort, RTSPPort int
}

// Device is a camera as the devices table shows it: its saved details,
// how the server reaches it, and what the last check read from it.
type Device struct {
	CameraID     int64
	Name         string
	Group        string
	DeviceURL    string
	Manufacturer string
	Model        string
	Firmware     string
	Serial       string
	CreatedAt    time.Time
	DeviceFacts
	// CheckedAt is when the server last tried to read the camera, and
	// Error why that failed ("" when it worked). ReadAt is when a check
	// last worked: the MAC and ports are from then.
	CheckedAt, ReadAt time.Time
	Error             string
	// ReplacedAt is when an admin last moved the camera onto another
	// device (Replace); zero when never.
	ReplacedAt time.Time
}

// Secure reports whether the server talks to the camera over HTTPS.
func (d Device) Secure() bool { return strings.HasPrefix(d.DeviceURL, "https://") }

// Devices returns every camera as a device, in one query, ordered by id.
func (s *Store) Devices(ctx context.Context) ([]Device, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT c.id, c.name, c.grp, c.device_url, c.manufacturer, c.model, c.firmware, c.serial, c.created_at,
		COALESCE(d.mac, ''), COALESCE(d.http_port, 0), COALESCE(d.https_port, 0), COALESCE(d.rtsp_port, 0),
		COALESCE(d.checked_at, 0), COALESCE(d.read_at, 0), COALESCE(d.error, ''), COALESCE(d.replaced_at, 0)
		FROM cameras c LEFT JOIN camera_devices d ON d.camera_id = c.id ORDER BY c.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Device{}
	for rows.Next() {
		var d Device
		var created, checked, read, replaced int64
		if err := rows.Scan(&d.CameraID, &d.Name, &d.Group, &d.DeviceURL, &d.Manufacturer, &d.Model, &d.Firmware, &d.Serial, &created,
			&d.MAC, &d.HTTPPort, &d.HTTPSPort, &d.RTSPPort, &checked, &read, &d.Error, &replaced); err != nil {
			return nil, err
		}
		d.CreatedAt = time.Unix(created, 0).UTC()
		d.CheckedAt, d.ReadAt, d.ReplacedAt = unixOrZero(checked), unixOrZero(read), unixOrZero(replaced)
		out = append(out, d)
	}
	return out, rows.Err()
}

// DevicesCheckedBefore returns the ids of cameras last checked before t,
// or never, oldest first.
func (s *Store) DevicesCheckedBefore(ctx context.Context, t time.Time) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT c.id FROM cameras c LEFT JOIN camera_devices d ON d.camera_id = c.id
		WHERE COALESCE(d.checked_at, 0) < ? ORDER BY COALESCE(d.checked_at, 0), c.id`, t.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// DeviceReplacedAt is when a camera was last moved onto another device
// (zero when never), for SaveDeviceCheck: a check reads it before it
// reads the camera.
func (s *Store) DeviceReplacedAt(ctx context.Context, cameraID int64) (time.Time, error) {
	var n int64
	err := s.db.QueryRowContext(ctx, `SELECT replaced_at FROM camera_devices WHERE camera_id = ?`, cameraID).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, nil
	}
	return unixOrZero(n), err
}

// SaveDeviceCheck records a check of a camera at at: what it read, or,
// when checkErr is not empty, why it failed, keeping what an earlier
// check read. A camera removed meanwhile is left alone, and so is one
// replaced since the check began: replacedAt is what DeviceReplacedAt
// said then, and a check of the old device must not stand for the new
// one.
func (s *Store) SaveDeviceCheck(ctx context.Context, cameraID int64, at time.Time, f DeviceFacts, checkErr string, replacedAt time.Time) error {
	was := zeroOrUnix(replacedAt)
	if checkErr != "" {
		_, err := s.db.ExecContext(ctx, `INSERT INTO camera_devices (camera_id, checked_at, error, replaced_at)
			SELECT ?, ?, ?, ? WHERE EXISTS (SELECT 1 FROM cameras WHERE id = ?)
			ON CONFLICT(camera_id) DO UPDATE SET checked_at = excluded.checked_at, error = excluded.error
			WHERE camera_devices.replaced_at = excluded.replaced_at`,
			cameraID, at.Unix(), checkErr, was, cameraID)
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO camera_devices (camera_id, mac, http_port, https_port, rtsp_port, checked_at, read_at, error, replaced_at)
		SELECT ?, ?, ?, ?, ?, ?, ?, '', ? WHERE EXISTS (SELECT 1 FROM cameras WHERE id = ?)
		ON CONFLICT(camera_id) DO UPDATE SET mac = excluded.mac, http_port = excluded.http_port, https_port = excluded.https_port,
		rtsp_port = excluded.rtsp_port, checked_at = excluded.checked_at, read_at = excluded.read_at, error = ''
		WHERE camera_devices.replaced_at = excluded.replaced_at`,
		cameraID, f.MAC, f.HTTPPort, f.HTTPSPort, f.RTSPPort, at.Unix(), at.Unix(), was, cameraID)
	return err
}

// NoteDeviceReplaced records that a camera moved onto another device at
// at. What was read from the old device no longer applies, so the camera
// counts as not checked until the next check.
func (s *Store) NoteDeviceReplaced(ctx context.Context, cameraID int64, at time.Time) error {
	res, err := s.db.ExecContext(ctx, `INSERT INTO camera_devices (camera_id, replaced_at)
		SELECT ?, ? WHERE EXISTS (SELECT 1 FROM cameras WHERE id = ?)
		ON CONFLICT(camera_id) DO UPDATE SET replaced_at = excluded.replaced_at, mac = '', http_port = 0, https_port = 0, rtsp_port = 0,
		checked_at = 0, read_at = 0, error = ''`, cameraID, at.Unix(), cameraID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// CameraHosts maps each camera's device host name (from its device URL,
// lower case, without a port) to its id, for marking the cameras found
// on the network that are already added.
func (s *Store) CameraHosts(ctx context.Context) (map[string]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, device_url FROM cameras ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var id int64
		var u string
		if err := rows.Scan(&id, &u); err != nil {
			return nil, err
		}
		if h := hostOfURL(u); h != "" {
			if _, dup := out[h]; !dup {
				out[h] = id
			}
		}
	}
	return out, rows.Err()
}

// hostOfURL is a device URL's host name, lower case, without its port.
func hostOfURL(u string) string {
	p, err := url.Parse(u)
	if err != nil {
		return ""
	}
	return strings.ToLower(p.Hostname())
}
