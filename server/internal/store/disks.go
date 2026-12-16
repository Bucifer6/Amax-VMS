package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Recording disks are machine state: the folders on this computer that
// recordings go on, the disk each camera stream records onto, and what
// each disk's last scan found. Like install.id they describe this
// computer, so a settings backup leaves them out (trimSnapshot) and a
// restore keeps the server's own (mergeRestore, keepState).
//
// ids are never used again, even after a disk is removed: health
// problems and events name a disk by its id.
const recordingDisksSchema = `
CREATE TABLE IF NOT EXISTS recording_disks (
	id            INTEGER PRIMARY KEY AUTOINCREMENT,
	uid           TEXT NOT NULL UNIQUE,
	path          TEXT NOT NULL UNIQUE,
	label         TEXT NOT NULL DEFAULT '',
	mode          TEXT NOT NULL DEFAULT 'record' CHECK (mode IN ('record','drain')),
	reserve       INTEGER CHECK (reserve IS NULL OR reserve >= 0),
	origin        TEXT NOT NULL CHECK (origin IN ('first','flag','setup','app','tool')),
	added_at      INTEGER NOT NULL,
	added_by      TEXT NOT NULL DEFAULT '',
	offline_since INTEGER,
	fs_type       TEXT NOT NULL DEFAULT '',
	network       INTEGER NOT NULL DEFAULT 0,
	space_checked INTEGER,
	space_group   INTEGER,
	drop_outs      TEXT NOT NULL DEFAULT '',
	unstable_until INTEGER,
	await_access   INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS recording_streams (
	path              TEXT PRIMARY KEY,
	disk_id           INTEGER REFERENCES recording_disks(id) ON DELETE SET NULL,
	preferred_disk_id INTEGER REFERENCES recording_disks(id) ON DELETE SET NULL,
	since             INTEGER NOT NULL,
	first_homed       INTEGER NOT NULL,
	reason            TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS recording_disk_paths (
	disk_id         INTEGER NOT NULL REFERENCES recording_disks(id) ON DELETE CASCADE,
	path            TEXT NOT NULL,
	files           INTEGER NOT NULL,
	bytes           INTEGER NOT NULL,
	protected_bytes INTEGER NOT NULL DEFAULT 0,
	oldest_ms       INTEGER,
	newest_ms       INTEGER,
	day_bytes       INTEGER NOT NULL DEFAULT 0,
	scanned_at      INTEGER NOT NULL,
	PRIMARY KEY (disk_id, path)
);
`

// diskTables are the recording disk tables, children first.
var diskTables = []string{"recording_disk_paths", "recording_streams", "recording_disks"}

// Settings keys of the recording disks, which are machine state too.
const (
	// adoptedServersKey lists, as JSON, the ids of other servers whose
	// recordings this server took over (an earlier install of it).
	adoptedServersKey = "recording_adopted_servers"
	// balanceAtKey is when the daily balance last ran, in unix ms.
	balanceAtKey = "recording_balance_at"
)

// diskSettings are the settings keys a backup leaves out and a restore
// keeps from the server.
var diskSettings = []string{adoptedServersKey, balanceAtKey}

// Recording disk modes: a disk takes new recordings, or is drained of
// them (its video stays until its retention ends).
const (
	DiskRecord = "record"
	DiskDrain  = "drain"
)

// Where a recording disk came from.
const (
	// DiskFirst is the folder recordings went in when the server first
	// ran with recording disks: an upgrade's, or a new server's.
	DiskFirst = "first"
	// DiskFlag is named by the service's -recordings argument.
	DiskFlag = "flag"
	// DiskSetup was picked at first-run setup.
	DiskSetup = "setup"
	// DiskApp was added in the app.
	DiskApp = "app"
	// DiskTool was added with "amaxvms add-disk" or the Admin Tool.
	DiskTool = "tool"
)

// Why a stream has the home it has (StreamHome.Reason).
var streamReasons = map[string]bool{"": true, "new": true, "full": true, "drain": true, "removed": true, "offline": true,
	"no_access": true, "error": true, "write_error": true, "back": true, "balance": true, "admin": true, "retired": true}

// Recording disk errors.
var (
	// ErrDiskTaken means the folder, or the disk id in its marker, is
	// already a recording disk.
	ErrDiskTaken = errors.New("that folder is already a recording disk")
	// ErrBadDisk means a recording disk's values are not ones it can have.
	ErrBadDisk = errors.New("not a valid recording disk")
	// ErrSetupDone means first-run setup is over (an account exists), or
	// the server has more than one recording disk, so setup may no longer
	// replace its first disk.
	ErrSetupDone = errors.New("the server is set up already, so its first recording disk can't be replaced")
	// ErrDiskMoved means a recording disk is no longer at the folder
	// given.
	ErrDiskMoved = errors.New("the recording disk is at another folder now")
)

// RecordingDisk is one folder recordings go on.
type RecordingDisk struct {
	ID int64
	// UID tells the disk from others; the folder's marker file holds it
	// too, so the right disk is known when it is connected again. 16
	// lower-case hex digits.
	UID string
	// Path is the folder, absolute and cleaned.
	Path  string
	Label string
	Mode  string // DiskRecord or DiskDrain
	// Reserve is the free space to keep on the disk, in bytes; nil uses
	// the server's default.
	Reserve *int64
	Origin  string // DiskFirst, DiskFlag, DiskSetup, DiskApp or DiskTool
	AddedAt time.Time
	AddedBy string
	// OfflineSince is when the disk stopped being connected or working;
	// nil while it works.
	OfflineSince *time.Time
	FSType       string // ext4, ntfs, cifs, apfs, ...
	Network      bool
	// SpaceChecked is when the disk passed the shared-space check; nil
	// for not yet.
	SpaceChecked *time.Time
	// SpaceGroup is the lowest id of the disks it shares its space with;
	// nil when it shares it with none.
	SpaceGroup *int64
	// DropOuts are when it dropped out in the last hour, and
	// UnstableUntil until when it is unstable (nil: it is not), as the
	// probes last saved them (SetDiskDropOuts), so a restart keeps them.
	DropOuts      []time.Time
	UnstableUntil *time.Time
	// AwaitAccess: the disk was added in the app, but the server could not
	// make or mark its folder, so it waits for access (an administrator
	// runs the grant's command or remounts it). While it waits, a folder or
	// marker that is missing means the server may not write there yet, not
	// that the disk is not connected.
	AwaitAccess bool
}

// DiskPatch changes a recording disk; nil fields stay as they are.
type DiskPatch struct {
	// Label renames the disk; "" gives it its default name, "Disk <id>".
	Label *string
	Mode  *string
	// SetReserve changes Reserve (nil: the server's default).
	SetReserve bool
	Reserve    *int64
	// Path moves the disk to another folder (a drive letter or mount
	// point that changed).
	Path         *string
	FSType       *string
	Network      *bool
	SpaceChecked *time.Time
	AwaitAccess  *bool
}

// StreamHome is the disk a camera stream records onto.
type StreamHome struct {
	// Path is the stream's path, cam<ID>_hi or cam<ID>_lo.
	Path string
	// DiskID is the disk it records onto; 0 for none.
	DiskID int64
	// PreferredID is the disk it goes back to when that disk can take it
	// again; 0 for none.
	PreferredID int64
	// Since is when it last moved.
	Since time.Time
	// FirstHomed is when it first got a home. A stream already saved
	// keeps its own.
	FirstHomed time.Time
	// Reason says why it moved: new, full, drain, removed, offline,
	// no_access, error, write_error, back, balance or admin.
	Reason string
}

// DiskPath is what a disk's last scan found of one stream's recordings.
type DiskPath struct {
	DiskID int64
	Path   string
	Files  int
	Bytes  int64
	// ProtectedBytes are in bookmarks and incidents.
	ProtectedBytes int64
	// Oldest is the start of the oldest segment; zero for none.
	Oldest time.Time
	// Newest is the start of the newest segment plus 10 minutes, or its
	// modification time if sooner; zero for none.
	Newest time.Time
	// DayBytes are of segments that started in the last 24 hours.
	DayBytes  int64
	ScannedAt time.Time
}

// FirstDisk is the folder that becomes a server's first recording disk.
type FirstDisk struct {
	// Path is the folder, absolute.
	Path string
	// UID is the disk id in the folder's marker, which the disk takes
	// over; "" makes a new one.
	UID string
	// Origin is DiskFirst, DiskFlag or DiskSetup.
	Origin string
	// Adopted is another server's id found in the folder's marker: this
	// server takes its recordings over. It joins the adopted servers and
	// the audit log says so. "" for none.
	Adopted string
	// Streams are the paths of the streams the cameras record, each
	// homed on the disk.
	Streams []string
	// At is when; zero for now.
	At time.Time
}

var (
	reDiskUID    = regexp.MustCompile(`^[0-9a-f]{16}$`)
	reStreamPath = regexp.MustCompile(`^cam[0-9]+_(hi|lo)$`)
)

// NewDiskUID makes a recording disk's uid.
func NewDiskUID() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// ValidDiskUID reports whether u is a recording disk's uid.
func ValidDiskUID(u string) bool { return reDiskUID.MatchString(u) }

// SameDiskPath reports whether a and b are the same folder, as the disk
// list compares them: on Windows and macOS, whose file systems usually
// ignore case, without regard to case.
func SameDiskPath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// checkDiskPath refuses a folder a disk can't have.
func checkDiskPath(p string) error {
	if p == "" || !filepath.IsAbs(p) || filepath.Clean(p) != p || strings.ContainsFunc(p, unicode.IsControl) {
		return fmt.Errorf("%w: the folder must be a full path with no control characters", ErrBadDisk)
	}
	return nil
}

// cleanLabel tidies a disk's name; "" stays "" (the default name).
func cleanLabel(l string) (string, error) {
	l = strings.Join(strings.Fields(l), " ")
	if len([]rune(l)) > 100 || strings.ContainsFunc(l, unicode.IsControl) {
		return "", fmt.Errorf("%w: a disk's name is at most 100 characters", ErrBadDisk)
	}
	return l, nil
}

// validServerID reports whether id can be a server's install id.
func validServerID(id string) bool {
	return id != "" && len(id) <= 64 && !strings.ContainsFunc(id, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) })
}

// msOrNull is t in unix ms, or NULL for nil.
func msOrNull(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UnixMilli()
}

// timeOrNil reads a nullable unix ms column.
func timeOrNil(v sql.NullInt64) *time.Time {
	if !v.Valid {
		return nil
	}
	t := time.UnixMilli(v.Int64).UTC()
	return &t
}

// idOrNull is id, or NULL for 0.
func idOrNull(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}

const diskColumns = `id, uid, path, label, mode, reserve, origin, added_at, added_by, offline_since, fs_type, network, space_checked, space_group, drop_outs, unstable_until, await_access`

func scanDisk(row scanner) (RecordingDisk, error) {
	var d RecordingDisk
	var reserve, offline, checked, group, unstable sql.NullInt64
	var added int64
	var drops string
	if err := row.Scan(&d.ID, &d.UID, &d.Path, &d.Label, &d.Mode, &reserve, &d.Origin, &added, &d.AddedBy, &offline, &d.FSType, &d.Network, &checked, &group,
		&drops, &unstable, &d.AwaitAccess); err != nil {
		return RecordingDisk{}, err
	}
	if drops != "" {
		var ms []int64
		// What can't be read counts as no drop-out: it only keeps a disk
		// from new streams for a while.
		if json.Unmarshal([]byte(drops), &ms) == nil {
			for _, t := range ms {
				d.DropOuts = append(d.DropOuts, time.UnixMilli(t).UTC())
			}
		}
	}
	d.UnstableUntil = timeOrNil(unstable)
	d.AddedAt = time.UnixMilli(added).UTC()
	if reserve.Valid {
		d.Reserve = &reserve.Int64
	}
	if group.Valid {
		d.SpaceGroup = &group.Int64
	}
	d.OfflineSince, d.SpaceChecked = timeOrNil(offline), timeOrNil(checked)
	return d, nil
}

func recordingDisks(ctx context.Context, q querier) ([]RecordingDisk, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+diskColumns+` FROM recording_disks ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RecordingDisk{}
	for rows.Next() {
		d, err := scanDisk(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// RecordingDisks lists the recording disks by id.
func (s *Store) RecordingDisks(ctx context.Context) ([]RecordingDisk, error) {
	return recordingDisks(ctx, s.db)
}

// RecordingDisk returns one recording disk, or ErrNotFound.
func (s *Store) RecordingDisk(ctx context.Context, id int64) (RecordingDisk, error) {
	return recordingDisk(ctx, s.db, id)
}

func recordingDisk(ctx context.Context, q querier, id int64) (RecordingDisk, error) {
	d, err := scanDisk(q.QueryRowContext(ctx, `SELECT `+diskColumns+` FROM recording_disks WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return RecordingDisk{}, ErrNotFound
	}
	return d, err
}

// pathTaken reports whether another disk than id has the folder p.
func pathTaken(ctx context.Context, q querier, p string, id int64) (bool, error) {
	disks, err := recordingDisks(ctx, q)
	if err != nil {
		return false, err
	}
	for _, d := range disks {
		if d.ID != id && SameDiskPath(d.Path, p) {
			return true, nil
		}
	}
	return false, nil
}

// AddRecordingDisk adds a recording disk and sets d's id. An empty UID
// gets a new one, an empty Mode is DiskRecord, a zero AddedAt is now and
// an empty Label is "Disk <id>". ErrDiskTaken when another disk has the
// folder or the uid.
func (s *Store) AddRecordingDisk(ctx context.Context, d *RecordingDisk) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := addDisk(ctx, tx, d); err != nil {
		return err
	}
	return tx.Commit()
}

func addDisk(ctx context.Context, tx *sql.Tx, d *RecordingDisk) error {
	if err := checkDiskPath(d.Path); err != nil {
		return err
	}
	if d.UID == "" {
		u, err := NewDiskUID()
		if err != nil {
			return err
		}
		d.UID = u
	}
	if d.Mode == "" {
		d.Mode = DiskRecord
	}
	label, err := cleanLabel(d.Label)
	if err != nil {
		return err
	}
	switch {
	case !ValidDiskUID(d.UID):
		return fmt.Errorf("%w: a disk id is 16 lower-case hex digits", ErrBadDisk)
	case d.Mode != DiskRecord && d.Mode != DiskDrain:
		return fmt.Errorf("%w: mode %q", ErrBadDisk, d.Mode)
	case d.Origin != DiskFirst && d.Origin != DiskFlag && d.Origin != DiskSetup && d.Origin != DiskApp && d.Origin != DiskTool:
		return fmt.Errorf("%w: origin %q", ErrBadDisk, d.Origin)
	case d.Reserve != nil && *d.Reserve < 0:
		return fmt.Errorf("%w: the free space to keep can't be below 0", ErrBadDisk)
	}
	if taken, err := pathTaken(ctx, tx, d.Path, 0); err != nil {
		return err
	} else if taken {
		return ErrDiskTaken
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM recording_disks WHERE uid = ?`, d.UID).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return ErrDiskTaken
	}
	if d.AddedAt.IsZero() {
		d.AddedAt = time.Now()
	}
	d.AddedAt = d.AddedAt.UTC().Truncate(time.Millisecond)
	var reserve any
	if d.Reserve != nil {
		reserve = *d.Reserve
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO recording_disks (uid, path, label, mode, reserve, origin, added_at, added_by, offline_since, fs_type, network, space_checked, space_group, await_access)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		d.UID, d.Path, label, d.Mode, reserve, d.Origin, d.AddedAt.UnixMilli(), d.AddedBy, msOrNull(d.OfflineSince), d.FSType, d.Network,
		msOrNull(d.SpaceChecked), d.SpaceGroup, d.AwaitAccess)
	if err != nil {
		return err
	}
	if d.ID, err = res.LastInsertId(); err != nil {
		return err
	}
	if label == "" {
		label = "Disk " + strconv.FormatInt(d.ID, 10)
		if _, err := tx.ExecContext(ctx, `UPDATE recording_disks SET label = ? WHERE id = ?`, label, d.ID); err != nil {
			return err
		}
	}
	d.Label = label
	return nil
}

// UpdateRecordingDisk changes a recording disk and returns it as saved.
// ErrNotFound for no such disk; ErrDiskTaken when another disk has the
// new folder.
func (s *Store) UpdateRecordingDisk(ctx context.Context, id int64, p DiskPatch) (RecordingDisk, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return RecordingDisk{}, err
	}
	defer tx.Rollback()
	if _, err := recordingDisk(ctx, tx, id); err != nil {
		return RecordingDisk{}, err
	}
	var sets []string
	var args []any
	set := func(col string, v any) {
		sets = append(sets, col+" = ?")
		args = append(args, v)
	}
	if p.Label != nil {
		l, err := cleanLabel(*p.Label)
		if err != nil {
			return RecordingDisk{}, err
		}
		if l == "" {
			l = "Disk " + strconv.FormatInt(id, 10)
		}
		set("label", l)
	}
	if p.Mode != nil {
		if *p.Mode != DiskRecord && *p.Mode != DiskDrain {
			return RecordingDisk{}, fmt.Errorf("%w: mode %q", ErrBadDisk, *p.Mode)
		}
		set("mode", *p.Mode)
	}
	if p.SetReserve {
		if p.Reserve != nil && *p.Reserve < 0 {
			return RecordingDisk{}, fmt.Errorf("%w: the free space to keep can't be below 0", ErrBadDisk)
		}
		var v any
		if p.Reserve != nil {
			v = *p.Reserve
		}
		set("reserve", v)
	}
	if p.Path != nil {
		if err := checkDiskPath(*p.Path); err != nil {
			return RecordingDisk{}, err
		}
		if taken, err := pathTaken(ctx, tx, *p.Path, id); err != nil {
			return RecordingDisk{}, err
		} else if taken {
			return RecordingDisk{}, ErrDiskTaken
		}
		set("path", *p.Path)
	}
	if p.FSType != nil {
		set("fs_type", *p.FSType)
	}
	if p.Network != nil {
		set("network", *p.Network)
	}
	if p.SpaceChecked != nil {
		set("space_checked", p.SpaceChecked.UnixMilli())
	}
	if p.AwaitAccess != nil {
		set("await_access", *p.AwaitAccess)
	}
	if len(sets) > 0 {
		if _, err := tx.ExecContext(ctx, `UPDATE recording_disks SET `+strings.Join(sets, ", ")+` WHERE id = ?`, append(args, id)...); err != nil {
			return RecordingDisk{}, err
		}
	}
	d, err := recordingDisk(ctx, tx, id)
	if err != nil {
		return RecordingDisk{}, err
	}
	return d, tx.Commit()
}

// RemoveRecordingDisk takes a disk off the list. Its streams lose their
// home and their preference for it, and its scan rows go. Its files stay
// where they are. ErrNotFound for no such disk.
func (s *Store) RemoveRecordingDisk(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM recording_disks WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// updateDisk runs one UPDATE of a disk, or gives ErrNotFound.
func (s *Store) updateDisk(ctx context.Context, q string, args ...any) error {
	res, err := s.db.ExecContext(ctx, q, args...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetDiskOffline saves since when a disk has not been connected or
// working; nil while it works.
func (s *Store) SetDiskOffline(ctx context.Context, id int64, since *time.Time) error {
	return s.updateDisk(ctx, `UPDATE recording_disks SET offline_since = ? WHERE id = ?`, msOrNull(since), id)
}

// SetDiskDropOuts saves when a disk dropped out in the last hour, and
// until when it is unstable (nil: it is not), so that a restart keeps
// them.
func (s *Store) SetDiskDropOuts(ctx context.Context, id int64, drops []time.Time, unstableUntil *time.Time) error {
	ms := make([]int64, 0, len(drops))
	for _, t := range drops {
		ms = append(ms, t.UnixMilli())
	}
	text := ""
	if len(ms) > 0 {
		b, err := json.Marshal(ms)
		if err != nil {
			return err
		}
		text = string(b)
	}
	return s.updateDisk(ctx, `UPDATE recording_disks SET drop_outs = ?, unstable_until = ? WHERE id = ?`, text, msOrNull(unstableUntil), id)
}

// SetDiskSpaceGroup saves the lowest id of the disks a disk shares its
// space with; nil when it shares it with none.
func (s *Store) SetDiskSpaceGroup(ctx context.Context, id int64, group *int64) error {
	return s.updateDisk(ctx, `UPDATE recording_disks SET space_group = ? WHERE id = ?`, group, id)
}

// SwapDiskPaths swaps the folders of two disks, in one step: two USB
// disks or drive letters that changed places. The audit log says so
// (recording_disk.swap, by the server).
func (s *Store) SwapDiskPaths(ctx context.Context, a, b int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	diskA, err := recordingDisk(ctx, tx, a)
	if err != nil {
		return err
	}
	diskB, err := recordingDisk(ctx, tx, b)
	if err != nil {
		return err
	}
	// Each path is unique, so one disk holds a path no folder can have
	// while the other takes its folder.
	for _, st := range []struct {
		path string
		id   int64
	}{{"\x00swap", a}, {diskA.Path, b}, {diskB.Path, a}} {
		if _, err := tx.ExecContext(ctx, `UPDATE recording_disks SET path = ? WHERE id = ?`, st.path, st.id); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO audit (at, actor, action, target, ip) VALUES (?, 'server', 'recording_disk.swap', ?, '')`,
		time.Now().UTC().Unix(), fmt.Sprintf("%s and %s changed places: %s is now at %s, and %s at %s",
			diskA.Label, diskB.Label, diskA.Label, diskB.Path, diskB.Label, diskA.Path)); err != nil {
		return err
	}
	return tx.Commit()
}

// RelocateRecordingDisk moves a disk to the folder p, where it is now
// connected (a drive letter or mount point that changed), and returns it
// as saved. The audit log says so (recording_disk.relocate) by actor,
// from ip. ErrNotFound for no such disk; ErrDiskTaken when another disk
// has the folder.
func (s *Store) RelocateRecordingDisk(ctx context.Context, id int64, p, actor, ip string) (RecordingDisk, error) {
	if err := checkDiskPath(p); err != nil {
		return RecordingDisk{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return RecordingDisk{}, err
	}
	defer tx.Rollback()
	old, err := recordingDisk(ctx, tx, id)
	if err != nil {
		return RecordingDisk{}, err
	}
	if taken, err := pathTaken(ctx, tx, p, id); err != nil {
		return RecordingDisk{}, err
	} else if taken {
		return RecordingDisk{}, ErrDiskTaken
	}
	if _, err := tx.ExecContext(ctx, `UPDATE recording_disks SET path = ? WHERE id = ?`, p, id); err != nil {
		return RecordingDisk{}, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO audit (at, actor, action, target, ip) VALUES (?, ?, 'recording_disk.relocate', ?, ?)`,
		time.Now().UTC().Unix(), actor, fmt.Sprintf("%s moved from %s to %s", old.Label, old.Path, p), ip); err != nil {
		return RecordingDisk{}, err
	}
	d, err := recordingDisk(ctx, tx, id)
	if err != nil {
		return RecordingDisk{}, err
	}
	return d, tx.Commit()
}

// NoteUseFound notes, in one step, that actor (from ip) chose to use disk
// d's folder as it is, with the marker found there: the audit log says so
// (recording_disk.use_found), and adopted, another server's id found in
// that marker (or ""), joins the servers whose recordings this server
// took over.
func (s *Store) NoteUseFound(ctx context.Context, d RecordingDisk, adopted, actor, ip string) error {
	if adopted != "" && !validServerID(adopted) {
		return fmt.Errorf("%w: server id %q", ErrBadDisk, adopted)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	target := fmt.Sprintf("%s at %s: the folder is used as it is", d.Label, d.Path)
	if adopted != "" {
		if err := addAdopted(ctx, tx, adopted); err != nil {
			return err
		}
		target += fmt.Sprintf(", and its recordings from server %s taken over", adopted)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO audit (at, actor, action, target, ip) VALUES (?, ?, 'recording_disk.use_found', ?, ?)`,
		time.Now().UTC().Unix(), actor, target, ip); err != nil {
		return err
	}
	return tx.Commit()
}

// StreamHomes lists every stream's home, by path.
func (s *Store) StreamHomes(ctx context.Context) ([]StreamHome, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT path, disk_id, preferred_disk_id, since, first_homed, reason FROM recording_streams ORDER BY path`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StreamHome{}
	for rows.Next() {
		var h StreamHome
		var disk, pref sql.NullInt64
		var since, first int64
		if err := rows.Scan(&h.Path, &disk, &pref, &since, &first, &h.Reason); err != nil {
			return nil, err
		}
		h.DiskID, h.PreferredID = disk.Int64, pref.Int64
		h.Since, h.FirstHomed = time.UnixMilli(since).UTC(), time.UnixMilli(first).UTC()
		out = append(out, h)
	}
	return out, rows.Err()
}

// SetStreamHomes saves the homes of the streams given, in one step. A
// stream saved before keeps when it first got a home; a new one gets
// FirstHomed, else Since. A zero Since is now.
func (s *Store) SetStreamHomes(ctx context.Context, homes []StreamHome) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := setHomes(ctx, tx, homes, time.Now()); err != nil {
		return err
	}
	return tx.Commit()
}

// SaveStreamHomes saves the homes of the streams given and deletes those
// of the paths gone (streams no camera records any more), in one step,
// as the planner does after each pass (section 3.4 of
// docs/product/recording-disks-design.md).
func (s *Store) SaveStreamHomes(ctx context.Context, homes []StreamHome, gone []string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := setHomes(ctx, tx, homes, time.Now()); err != nil {
		return err
	}
	for _, p := range gone {
		if _, err := tx.ExecContext(ctx, `DELETE FROM recording_streams WHERE path = ?`, p); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func setHomes(ctx context.Context, tx *sql.Tx, homes []StreamHome, now time.Time) error {
	for _, h := range homes {
		if !reStreamPath.MatchString(h.Path) {
			return fmt.Errorf("%w: %q is not a camera stream's path", ErrBadDisk, h.Path)
		}
		if !streamReasons[h.Reason] {
			return fmt.Errorf("%w: reason %q", ErrBadDisk, h.Reason)
		}
		since := h.Since
		if since.IsZero() {
			since = now
		}
		first := h.FirstHomed
		if first.IsZero() {
			first = since
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO recording_streams (path, disk_id, preferred_disk_id, since, first_homed, reason)
			VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT (path) DO UPDATE SET disk_id = excluded.disk_id, preferred_disk_id = excluded.preferred_disk_id,
				since = excluded.since, reason = excluded.reason`,
			h.Path, idOrNull(h.DiskID), idOrNull(h.PreferredID), since.UnixMilli(), first.UnixMilli(), h.Reason); err != nil {
			return err
		}
	}
	return nil
}

// DiskPaths lists what each disk's last scan found, by disk and path.
func (s *Store) DiskPaths(ctx context.Context) ([]DiskPath, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT disk_id, path, files, bytes, protected_bytes, oldest_ms, newest_ms, day_bytes, scanned_at
		FROM recording_disk_paths ORDER BY disk_id, path`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DiskPath{}
	for rows.Next() {
		var p DiskPath
		var oldest, newest sql.NullInt64
		var scanned int64
		if err := rows.Scan(&p.DiskID, &p.Path, &p.Files, &p.Bytes, &p.ProtectedBytes, &oldest, &newest, &p.DayBytes, &scanned); err != nil {
			return nil, err
		}
		if t := timeOrNil(oldest); t != nil {
			p.Oldest = *t
		}
		if t := timeOrNil(newest); t != nil {
			p.Newest = *t
		}
		p.ScannedAt = time.UnixMilli(scanned).UTC()
		out = append(out, p)
	}
	return out, rows.Err()
}

// SetDiskPaths replaces what a disk's scan of its folder dir found with
// paths, scanned at scannedAt. Their DiskID and ScannedAt are not read.
// It saves nothing when the disk is no longer at dir (ErrDiskMoved: a
// swap or a move while the scan ran, so what it found is another disk's)
// or is not listed (ErrNotFound).
func (s *Store) SetDiskPaths(ctx context.Context, diskID int64, dir string, paths []DiskPath, scannedAt time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var at string
	err = tx.QueryRowContext(ctx, `SELECT path FROM recording_disks WHERE id = ?`, diskID).Scan(&at)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if !SameDiskPath(at, dir) {
		return ErrDiskMoved
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM recording_disk_paths WHERE disk_id = ?`, diskID); err != nil {
		return err
	}
	ms := func(t time.Time) any {
		if t.IsZero() {
			return nil
		}
		return t.UnixMilli()
	}
	for _, p := range paths {
		if _, err := tx.ExecContext(ctx, `INSERT INTO recording_disk_paths (disk_id, path, files, bytes, protected_bytes, oldest_ms, newest_ms, day_bytes, scanned_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			diskID, p.Path, p.Files, p.Bytes, p.ProtectedBytes, ms(p.Oldest), ms(p.Newest), p.DayBytes, scannedAt.UnixMilli()); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// AdoptedServers lists the ids of the other servers whose recordings this
// server took over, in the order it took them.
func (s *Store) AdoptedServers(ctx context.Context) ([]string, error) {
	return adoptedServers(ctx, s.db)
}

func adoptedServers(ctx context.Context, q querier) ([]string, error) {
	var v string
	err := q.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, adoptedServersKey).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []string{}
	if err := json.Unmarshal([]byte(v), &out); err != nil {
		return nil, fmt.Errorf("read %s: %w", adoptedServersKey, err)
	}
	return out, nil
}

// AddAdoptedServer adds a server whose recordings this server took over.
func (s *Store) AddAdoptedServer(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := addAdopted(ctx, tx, id); err != nil {
		return err
	}
	return tx.Commit()
}

// AdoptForDisk notes that the listed disk d holds the recordings of the
// server id, which an admin (actor, from ip) chose to take over: the id
// joins the adopted servers and, in the same step, the audit log says
// so (recording_disk.adopt). Nothing is written when id is adopted
// already.
func (s *Store) AdoptForDisk(ctx context.Context, d RecordingDisk, id, actor, ip string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	list, err := adoptedServers(ctx, tx)
	if err != nil {
		return err
	}
	for _, have := range list {
		if have == id {
			return nil
		}
	}
	if err := addAdopted(ctx, tx, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO audit (at, actor, action, target, ip) VALUES (?, ?, 'recording_disk.adopt', ?, ?)`,
		time.Now().UTC().Unix(), actor, fmt.Sprintf("%s at %s: recordings from server %s taken over", d.Label, d.Path, id), ip); err != nil {
		return err
	}
	return tx.Commit()
}

func addAdopted(ctx context.Context, tx *sql.Tx, id string) error {
	if !validServerID(id) {
		return fmt.Errorf("%w: server id %q", ErrBadDisk, id)
	}
	list, err := adoptedServers(ctx, tx)
	if err != nil {
		return err
	}
	for _, have := range list {
		if have == id {
			return nil
		}
	}
	b, err := json.Marshal(append(list, id))
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, adoptedServersKey, string(b))
	return err
}

// RecordingBalanceAt returns when the daily balance of the recording
// disks last ran; zero for never.
func (s *Store) RecordingBalanceAt(ctx context.Context) (time.Time, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, balanceAtKey).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	ms, err := strconv.ParseInt(v, 10, 64)
	if err != nil || ms <= 0 {
		return time.Time{}, nil
	}
	return time.UnixMilli(ms).UTC(), nil
}

// SetRecordingBalanceAt saves when the daily balance ran.
func (s *Store) SetRecordingBalanceAt(ctx context.Context, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		balanceAtKey, strconv.FormatInt(at.UTC().UnixMilli(), 10))
	return err
}

// EnsureFirstDisk makes f's folder the first recording disk when the
// server has none yet: at the first start of a version with recording
// disks, or of a new server. In one step it adds the disk, takes over
// the disk id and the recordings of another server named in its marker
// (f.UID, f.Adopted), homes every recorded stream on it, and renames the
// health problems raised about the recordings disk to that disk's
// (renameDiskProblems), so an upgrade neither resolves nor raises them
// again. made is false, and nothing changes, when there is a disk already.
func (s *Store) EnsureFirstDisk(ctx context.Context, f FirstDisk) (d RecordingDisk, made bool, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return RecordingDisk{}, false, err
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM recording_disks`).Scan(&n); err != nil {
		return RecordingDisk{}, false, err
	}
	if n > 0 {
		return RecordingDisk{}, false, nil
	}
	d = RecordingDisk{UID: f.UID, Path: f.Path, Origin: f.Origin, AddedAt: f.At}
	if err := firstDisk(ctx, tx, &d, f, false); err != nil {
		return RecordingDisk{}, false, err
	}
	return d, true, tx.Commit()
}

// SetFirstDisk makes f's folder the first recording disk at first-run
// setup, replacing the one the server started with (which can hold no
// camera's recordings yet: no one has signed in). The disk keeps its id.
// It does what EnsureFirstDisk does, in one step. ErrSetupDone once an
// account exists, or when the server has more than one disk.
func (s *Store) SetFirstDisk(ctx context.Context, f FirstDisk) (RecordingDisk, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return RecordingDisk{}, err
	}
	defer tx.Rollback()
	var users int
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM users)`).Scan(&users); err != nil {
		return RecordingDisk{}, err
	}
	disks, err := recordingDisks(ctx, tx)
	if err != nil {
		return RecordingDisk{}, err
	}
	if users == 1 || len(disks) > 1 {
		return RecordingDisk{}, ErrSetupDone
	}
	d := RecordingDisk{UID: f.UID, Path: f.Path, Origin: f.Origin, AddedAt: f.At}
	if err := firstDisk(ctx, tx, &d, f, len(disks) == 1); err != nil {
		return RecordingDisk{}, err
	}
	if len(disks) == 1 {
		// The same disk, now this folder: nothing found in the old one
		// describes it.
		if _, err := tx.ExecContext(ctx, `DELETE FROM recording_disk_paths WHERE disk_id = ?`, d.ID); err != nil {
			return RecordingDisk{}, err
		}
	}
	return d, tx.Commit()
}

// firstDisk adds d, or with replace makes the only disk d, and does the
// rest of EnsureFirstDisk's work. tx holds the write lock.
func firstDisk(ctx context.Context, tx *sql.Tx, d *RecordingDisk, f FirstDisk, replace bool) error {
	if f.Origin != DiskFirst && f.Origin != DiskFlag && f.Origin != DiskSetup {
		return fmt.Errorf("%w: a first disk's origin is first, flag or setup, not %q", ErrBadDisk, f.Origin)
	}
	if f.Adopted != "" && !validServerID(f.Adopted) {
		return fmt.Errorf("%w: server id %q", ErrBadDisk, f.Adopted)
	}
	now := f.At
	if now.IsZero() {
		now = time.Now()
	}
	d.AddedAt = now
	if !replace {
		if err := addDisk(ctx, tx, d); err != nil {
			return err
		}
	} else {
		if err := checkDiskPath(d.Path); err != nil {
			return err
		}
		if d.UID == "" {
			u, err := NewDiskUID()
			if err != nil {
				return err
			}
			d.UID = u
		}
		if !ValidDiskUID(d.UID) {
			return fmt.Errorf("%w: a disk id is 16 lower-case hex digits", ErrBadDisk)
		}
		var id int64
		if err := tx.QueryRowContext(ctx, `SELECT id FROM recording_disks`).Scan(&id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE recording_disks SET uid = ?, path = ?, mode = ?, reserve = NULL, origin = ?, added_at = ?,
			added_by = '', offline_since = NULL, fs_type = '', network = 0, space_checked = NULL, space_group = NULL,
			drop_outs = '', unstable_until = NULL, await_access = 0 WHERE id = ?`,
			d.UID, d.Path, DiskRecord, d.Origin, now.UTC().UnixMilli(), id); err != nil {
			return err
		}
		saved, err := recordingDisk(ctx, tx, id)
		if err != nil {
			return err
		}
		*d = saved
	}
	if f.Adopted != "" {
		if err := adopt(ctx, tx, *d, f.Adopted, now); err != nil {
			return err
		}
	}
	homes := make([]StreamHome, 0, len(f.Streams))
	for _, p := range f.Streams {
		homes = append(homes, StreamHome{Path: p, DiskID: d.ID, PreferredID: d.ID, Since: now, FirstHomed: now, Reason: "new"})
	}
	if err := setHomes(ctx, tx, homes, now); err != nil {
		return err
	}
	return renameDiskProblems(ctx, tx, d.ID)
}

// adopt notes, in tx, that disk d holds the recordings of another server
// (an earlier install of this one), which this server takes over: the
// server's id joins the adopted servers, and the audit log says so.
func adopt(ctx context.Context, tx *sql.Tx, d RecordingDisk, server string, at time.Time) error {
	if err := addAdopted(ctx, tx, server); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO audit (at, actor, action, target, ip) VALUES (?, 'server', 'recording_disk.adopt', ?, '')`,
		at.UTC().Unix(), fmt.Sprintf("%s at %s: recordings from server %s taken over", d.Label, d.Path, server))
	return err
}

// AddFlagDisk adds the folder the service's -recordings argument names
// as a recording disk (d.Origin must be DiskFlag), as AddRecordingDisk
// does, and sets d's id. adopted is another server's id found in the
// folder's marker, or "": in the same step this server takes that
// server's recordings over, as for a first disk, so the disk is never
// saved without the server it came from. ErrDiskTaken as AddRecordingDisk.
func (s *Store) AddFlagDisk(ctx context.Context, d *RecordingDisk, adopted string) error {
	if d.Origin != DiskFlag {
		return fmt.Errorf("%w: a -recordings disk's origin is flag, not %q", ErrBadDisk, d.Origin)
	}
	if adopted != "" && !validServerID(adopted) {
		return fmt.Errorf("%w: server id %q", ErrBadDisk, adopted)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := addDisk(ctx, tx, d); err != nil {
		return err
	}
	if adopted != "" {
		if err := adopt(ctx, tx, *d, adopted, d.AddedAt); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// AddAppDisk adds a disk an admin (actor, from ip) added in the app or
// with a tool (d.Origin DiskApp or DiskTool), as AddRecordingDisk does, and
// sets d's id. In the same step the audit log says so
// (recording_disk.add), and adopted, another server's id found in the
// folder's marker (or ""), joins the servers whose recordings this server
// took over (recording_disk.adopt), so the disk is never saved without
// the server it came from. ErrDiskTaken as AddRecordingDisk.
func (s *Store) AddAppDisk(ctx context.Context, d *RecordingDisk, adopted, actor, ip string) error {
	if d.Origin != DiskApp && d.Origin != DiskTool {
		return fmt.Errorf("%w: a disk added by an admin has origin app or tool, not %q", ErrBadDisk, d.Origin)
	}
	if adopted != "" && !validServerID(adopted) {
		return fmt.Errorf("%w: server id %q", ErrBadDisk, adopted)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if d.AddedBy == "" {
		d.AddedBy = actor
	}
	if err := addDisk(ctx, tx, d); err != nil {
		return err
	}
	at := time.Now().UTC().Unix()
	if _, err := tx.ExecContext(ctx, `INSERT INTO audit (at, actor, action, target, ip) VALUES (?, ?, 'recording_disk.add', ?, ?)`,
		at, actor, fmt.Sprintf("%s at %s", d.Label, d.Path), ip); err != nil {
		return err
	}
	if adopted != "" {
		if err := addAdopted(ctx, tx, adopted); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO audit (at, actor, action, target, ip) VALUES (?, ?, 'recording_disk.adopt', ?, ?)`,
			at, actor, fmt.Sprintf("%s at %s: recordings from server %s taken over", d.Label, d.Path, adopted), ip); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// diskProblems are the health problems of the one recordings disk that
// the server raised before it had recording disks. Each disk's are keyed
// "<key>:<disk id>".
var diskProblems = []string{"storage.offline", "storage.full", "storage.unreadable"}

// DiskProblemKey is the key of a recording disk's health problem.
func DiskProblemKey(key string, diskID int64) string {
	return key + ":" + strconv.FormatInt(diskID, 10)
}

// RenameDiskProblems renames the problems raised about the recordings
// folder in use under the bare keys (storage.full and the others of
// diskProblems) to disk diskID's, keeping when each began; a bare one
// already raised under the disk's key is dropped. Nothing is published.
// It runs at every start, before the health monitor takes up the raised
// problems: EnsureFirstDisk does it for an upgrade, and this for a
// listed disk, as a downgrade to a version without recording disks
// raises the bare keys again, and the upgrade after it must neither
// resolve them nor raise them again under the disk's key. It changes
// nothing when no bare key is raised.
func (s *Store) RenameDiskProblems(ctx context.Context, diskID int64) error {
	if diskID <= 0 {
		return fmt.Errorf("%w: disk id %d", ErrBadDisk, diskID)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := renameDiskProblems(ctx, tx, diskID); err != nil {
		return err
	}
	return tx.Commit()
}

// renameDiskProblems renames the raised problems of the recordings disk
// to disk diskID's, keeping when each began. Nothing is published: they
// are still raised, under the key the health monitor now uses.
func renameDiskProblems(ctx context.Context, tx *sql.Tx, diskID int64) error {
	var v string
	err := tx.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, healthRaisedKey).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var list []RaisedHealthProblem
	if json.Unmarshal([]byte(v), &list) != nil {
		return nil // the health monitor reads none of it either
	}
	have := map[string]bool{}
	for _, p := range list {
		have[p.Key] = true
	}
	changed := false
	out := make([]RaisedHealthProblem, 0, len(list))
	for _, p := range list {
		renamed := false
		for _, k := range diskProblems {
			if p.Key == k {
				p.Key = DiskProblemKey(k, diskID)
				renamed, changed = true, true
				break
			}
		}
		if renamed && have[p.Key] {
			continue // already raised under the disk's key
		}
		out = append(out, p)
	}
	if !changed {
		return nil
	}
	b, err := json.Marshal(out)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE settings SET value = ? WHERE key = ?`, string(b), healthRaisedKey)
	return err
}

// DiskIncident is an incident that keeps video through a bookmark.
type DiskIncident struct {
	ID     int64  `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status"`
}

// IncidentsOfBookmarks lists the incidents that hold any of the bookmarks
// ids, as an item or as the bookmark keeping an item's video, by id.
func (s *Store) IncidentsOfBookmarks(ctx context.Context, ids []int64) ([]DiskIncident, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	marks := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, 0, 2*len(ids))
	for range 2 {
		for _, id := range ids {
			args = append(args, id)
		}
	}
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT i.id, i.title, i.status FROM incidents i JOIN incident_items it ON it.incident_id = i.id
		WHERE it.bookmark_id IN (`+marks+`) OR (it.type = 'bookmark' AND it.ref_id IN (`+marks+`)) ORDER BY i.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DiskIncident
	for rows.Next() {
		var in DiskIncident
		if err := rows.Scan(&in.ID, &in.Title, &in.Status); err != nil {
			return nil, err
		}
		out = append(out, in)
	}
	return out, rows.Err()
}
