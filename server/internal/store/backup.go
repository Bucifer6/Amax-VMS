package store

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

// A settings backup holds the database without detection history (the
// cameras, users, rules, maps, doors, integrations and every other
// setting), the key that encrypts camera passwords in it, and the
// server's TLS certificate, so apps keep trusting a replacement server
// and its remote access address stays the same. It is encrypted with a
// passphrase the admin chooses. Recordings are not in it.

// backupMagic starts every backup file.
const backupMagic = "AMAXVMS-BACKUP-1"

// backupIterations is the PBKDF2-SHA256 work factor for the passphrase.
const backupIterations = 600_000

// MinBackupPassphrase is the shortest passphrase a backup takes.
const MinBackupPassphrase = 8

// MaxBackupSize bounds a backup file read for restoring. A backup that
// would be bigger is refused when it is made, so every backup made can
// be restored.
const MaxBackupSize = 256 << 20

// backupLimit is MaxBackupSize, which tests lower.
var backupLimit = MaxBackupSize

// maxRestoreFile bounds one file unpacked from a backup. Files go to
// disk, not memory, so this only guards against a crafted file.
const maxRestoreFile = 8 << 30

// Backup errors.
var (
	ErrBadPassphrase = errors.New("the passphrase is wrong, or the file is not an Amax VMS backup")
	ErrBadBackup     = errors.New("the file is not an Amax VMS backup")
	ErrShortPhrase   = fmt.Errorf("a backup passphrase is at least %d characters", MinBackupPassphrase)
	// ErrBackupTooBig means the settings are too big for a backup that
	// could be restored; the error says by how much.
	ErrBackupTooBig = errors.New("the settings are too big for a backup")
	// ErrAuditNotKept means a restore was applied but the audit log
	// from before it could not be carried over; the old database still
	// has it, in the before-restore folder.
	ErrAuditNotKept = errors.New("the restore was applied, but the audit log from before it could not be kept")
)

// RestoredBy says who restored a backup, for the audit log of the
// restored database.
type RestoredBy struct {
	Actor string `json:"actor"`
	IP    string `json:"ip"`
}

// restoreInfo is kept with a staged restore until it is applied.
type restoreInfo struct {
	By       RestoredBy     `json:"by"`
	Manifest BackupManifest `json:"manifest"`
}

// restoreInfoFile holds restoreInfo in the restore folder.
const restoreInfoFile = "restore.json"

// backupFiles are the data directory files in a backup besides the
// database. Missing ones are left out.
var backupFiles = []string{"secret.key", "server.crt", "server.key"}

// BackupManifest describes a backup.
type BackupManifest struct {
	Created time.Time `json:"created"`
	Version string    `json:"version"`
	Host    string    `json:"host"`
	Cameras int       `json:"cameras"`
	Users   int       `json:"users"`
	Rules   int       `json:"rules"`
}

// Backup makes an encrypted settings backup. version names the server
// version, for the manifest.
func (s *Store) Backup(ctx context.Context, passphrase, version string) ([]byte, BackupManifest, error) {
	return backup(ctx, s.db, s.dir, passphrase, version)
}

// BackupFolder makes an encrypted settings backup from a data directory
// that a running server may be using, without changing its database:
// for the Admin Tool on the server computer.
func BackupFolder(ctx context.Context, dataDir, passphrase, version string) ([]byte, BackupManifest, error) {
	path := filepath.Join(dataDir, "amaxvms.db")
	if _, err := os.Stat(path); err != nil {
		return nil, BackupManifest{}, fmt.Errorf("no database in %s: %w", dataDir, err)
	}
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, BackupManifest{}, err
	}
	defer db.Close()
	return backup(ctx, db, dataDir, passphrase, version)
}

func backup(ctx context.Context, db *sql.DB, dir, passphrase, version string) ([]byte, BackupManifest, error) {
	if len(passphrase) < MinBackupPassphrase {
		return nil, BackupManifest{}, ErrShortPhrase
	}
	tmp, err := os.MkdirTemp(dir, "backup-")
	if err != nil {
		return nil, BackupManifest{}, err
	}
	defer os.RemoveAll(tmp)
	snap := filepath.Join(tmp, "amaxvms.db")
	if _, err := db.ExecContext(ctx, `VACUUM INTO ?`, snap); err != nil {
		return nil, BackupManifest{}, fmt.Errorf("snapshot database: %w", err)
	}
	host, _ := os.Hostname()
	m := BackupManifest{Created: time.Now().UTC().Truncate(time.Second), Version: version, Host: host}
	if err := trimSnapshot(ctx, snap, &m); err != nil {
		return nil, BackupManifest{}, err
	}

	var plain bytes.Buffer
	gz := gzip.NewWriter(&plain)
	tw := tar.NewWriter(gz)
	add := func(name string, data []byte) error {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(data)), ModTime: m.Created}); err != nil {
			return err
		}
		_, err := tw.Write(data)
		return err
	}
	mj, _ := json.Marshal(m)
	if err := add("manifest.json", mj); err != nil {
		return nil, m, err
	}
	if err := addFile(tw, "amaxvms.db", snap, m.Created); err != nil {
		return nil, m, err
	}
	for _, name := range backupFiles {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, m, err
		}
		if err := add(name, data); err != nil {
			return nil, m, err
		}
	}
	if err := tw.Close(); err != nil {
		return nil, m, err
	}
	if err := gz.Close(); err != nil {
		return nil, m, err
	}
	// Sealing adds 60 bytes; restore refuses anything over the limit.
	if size := plain.Len() + len(backupMagic) + 16 + 12 + 16; size > backupLimit {
		return nil, m, fmt.Errorf("%w: it would be %d MB, more than the %d MB a restore takes; remove training pictures or large site map plans you no longer need, and try again",
			ErrBackupTooBig, (size+(1<<20)-1)>>20, backupLimit>>20)
	}
	out, err := seal(passphrase, plain.Bytes())
	return out, m, err
}

// addFile streams a file into the backup, so a large database isn't held
// in memory as well.
func addFile(tw *tar.Writer, name, path string, mod time.Time) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: fi.Size(), ModTime: mod}); err != nil {
		return err
	}
	_, err = io.Copy(tw, f)
	return err
}

// trimSnapshot removes detection history from a database copy, which is
// large and not a setting, and the health problems the server has raised
// now, which a server restored from it must find again for itself, and
// counts what is left for the manifest.
func trimSnapshot(ctx context.Context, path string, m *BackupManifest) error {
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		return err
	}
	defer db.Close()
	for _, q := range []string{`DELETE FROM objects`, `DELETE FROM settings WHERE key = '` + healthRaisedKey + `'`, `VACUUM`} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			return fmt.Errorf("trim backup: %w", err)
		}
	}
	return count(ctx, db, m)
}

func count(ctx context.Context, db *sql.DB, m *BackupManifest) error {
	for _, c := range []struct {
		table string
		n     *int
	}{{"cameras", &m.Cameras}, {"users", &m.Users}, {"rules", &m.Rules}} {
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+c.table).Scan(c.n); err != nil {
			return fmt.Errorf("%w: %v", ErrBadBackup, err)
		}
	}
	return nil
}

func backupKey(passphrase string, salt []byte) (cipher.AEAD, error) {
	key, err := pbkdf2.Key(sha256.New, passphrase, salt, backupIterations, 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func seal(passphrase string, plain []byte) ([]byte, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	aead, err := backupKey(passphrase, salt)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	head := append(append([]byte(backupMagic), salt...), nonce...)
	return aead.Seal(head, nonce, plain, []byte(backupMagic)), nil
}

func open(passphrase string, data []byte) ([]byte, error) {
	if len(data) < len(backupMagic)+16+12+16 || string(data[:len(backupMagic)]) != backupMagic {
		return nil, ErrBadBackup
	}
	rest := data[len(backupMagic):]
	aead, err := backupKey(passphrase, rest[:16])
	if err != nil {
		return nil, err
	}
	nonce := rest[16 : 16+aead.NonceSize()]
	plain, err := aead.Open(nil, nonce, rest[16+aead.NonceSize():], []byte(backupMagic))
	if err != nil {
		return nil, ErrBadPassphrase
	}
	return plain, nil
}

// restoreDir holds a restore that waits for the server to restart.
const restoreDir = "restore-pending"

// StageRestore checks a backup and keeps its files to replace the
// server's at the next start (see ApplyRestore). by says who restored
// it, for the restored audit log. It returns the backup's manifest.
func StageRestore(ctx context.Context, dataDir string, data []byte, passphrase string, by RestoredBy) (BackupManifest, error) {
	plain, err := open(passphrase, data)
	if err != nil {
		return BackupManifest{}, err
	}
	gz, err := gzip.NewReader(bytes.NewReader(plain))
	if err != nil {
		return BackupManifest{}, ErrBadBackup
	}
	stage := filepath.Join(dataDir, restoreDir)
	tmp := stage + ".tmp"
	_ = os.RemoveAll(tmp)
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		return BackupManifest{}, err
	}
	fail := func(err error) (BackupManifest, error) {
		os.RemoveAll(tmp)
		return BackupManifest{}, err
	}
	// Files go straight to disk, so a large database is never held in
	// memory, and one bigger than it says is refused, not cut short.
	var manifest []byte
	sizes := map[string]int64{}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fail(ErrBadBackup)
		}
		switch h.Name {
		case "manifest.json":
			if manifest, err = io.ReadAll(io.LimitReader(tr, 64<<10)); err != nil {
				return fail(ErrBadBackup)
			}
			continue
		case "amaxvms.db", "secret.key", "server.crt", "server.key":
		default:
			continue // a newer backup's extra file
		}
		f, err := os.OpenFile(filepath.Join(tmp, h.Name), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
		if err != nil {
			return fail(err)
		}
		n, err := io.Copy(f, io.LimitReader(tr, maxRestoreFile+1))
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil || n > maxRestoreFile {
			return fail(ErrBadBackup)
		}
		sizes[h.Name] = n
	}
	var m BackupManifest
	if json.Unmarshal(manifest, &m) != nil || sizes["amaxvms.db"] == 0 || sizes["secret.key"] != 32 {
		return fail(ErrBadBackup)
	}
	info, _ := json.Marshal(restoreInfo{By: by, Manifest: m})
	if err := os.WriteFile(filepath.Join(tmp, restoreInfoFile), info, 0o600); err != nil {
		return fail(err)
	}
	// The database must open and hold an Amax VMS server's tables.
	db, err := sql.Open("sqlite", "file:"+filepath.Join(tmp, "amaxvms.db")+"?mode=ro")
	if err == nil {
		var ok string
		if err = db.QueryRowContext(ctx, `PRAGMA quick_check`).Scan(&ok); err == nil && ok != "ok" {
			err = errors.New(ok)
		}
		if err == nil {
			var check BackupManifest
			err = count(ctx, db, &check)
		}
		db.Close()
	}
	if err != nil {
		os.RemoveAll(tmp)
		return m, fmt.Errorf("%w: %v", ErrBadBackup, err)
	}
	_ = os.RemoveAll(stage)
	if err := os.Rename(tmp, stage); err != nil {
		os.RemoveAll(tmp)
		return m, err
	}
	return m, nil
}

// RestorePending reports whether a restore waits for a restart.
func RestorePending(dataDir string) bool {
	_, err := os.Stat(filepath.Join(dataDir, restoreDir, "amaxvms.db"))
	return err == nil
}

// ApplyRestore puts a staged restore in place, before the database is
// opened. The files it replaces move to a "before-restore-<time>" folder
// in the data directory, so nothing is lost, and the audit log is
// carried over (see keepAudit). It reports whether a restore was
// applied; an ErrAuditNotKept error means it was, all but the log.
func ApplyRestore(dataDir string) (bool, error) {
	stage := filepath.Join(dataDir, restoreDir)
	if !RestorePending(dataDir) {
		return false, nil
	}
	old := filepath.Join(dataDir, "before-restore-"+time.Now().UTC().Format("20060102-150405"))
	if err := os.MkdirAll(old, 0o700); err != nil {
		return false, err
	}
	move := func(from, to string) error {
		err := os.Rename(from, to)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	for _, name := range []string{"amaxvms.db", "amaxvms.db-wal", "amaxvms.db-shm", "secret.key", "server.crt", "server.key"} {
		if _, err := os.Stat(filepath.Join(stage, name)); errors.Is(err, os.ErrNotExist) && name != "amaxvms.db-wal" && name != "amaxvms.db-shm" && name != "amaxvms.db" && name != "secret.key" {
			continue // not in the backup: keep the server's own
		}
		if err := move(filepath.Join(dataDir, name), filepath.Join(old, name)); err != nil {
			return false, err
		}
	}
	var info restoreInfo
	if b, err := os.ReadFile(filepath.Join(stage, restoreInfoFile)); err == nil {
		_ = json.Unmarshal(b, &info)
	}
	entries, err := os.ReadDir(stage)
	if err != nil {
		return false, err
	}
	for _, e := range entries {
		if e.Name() == restoreInfoFile {
			continue
		}
		if err := os.Rename(filepath.Join(stage, e.Name()), filepath.Join(dataDir, e.Name())); err != nil {
			return false, err
		}
	}
	if err := os.RemoveAll(stage); err != nil {
		return true, err
	}
	if err := keepAudit(filepath.Join(dataDir, "amaxvms.db"), filepath.Join(old, "amaxvms.db"), info); err != nil {
		return true, fmt.Errorf("%w: %v", ErrAuditNotKept, err)
	}
	return true, nil
}

// keepAudit carries the audit log over a restore. The backup's database
// has the log as it was when the backup was made; every entry the server
// wrote that is not in it (since then, or on another server) is added
// after it, and then the restore itself. So a restore can't wind the
// log back and hide what was done before it.
func keepAudit(restored, before string, info restoreInfo) error {
	db, err := sql.Open("sqlite", "file:"+restored+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return err
	}
	defer db.Close()
	ctx := context.Background()
	conn, err := db.Conn(ctx) // ATTACH holds for one connection only
	if err != nil {
		return err
	}
	defer conn.Close()
	kept := int64(0)
	if _, err := os.Stat(before); err == nil {
		if _, err := conn.ExecContext(ctx, `ATTACH DATABASE ? AS old`, "file:"+before); err != nil {
			return fmt.Errorf("keep audit log: %w", err)
		}
		// An entry is in the backup when the same id has the same entry.
		res, err := conn.ExecContext(ctx, `INSERT INTO main.audit (at, actor, action, target, ip)
			SELECT o.at, o.actor, o.action, o.target, o.ip FROM old.audit o
			LEFT JOIN main.audit m ON m.id = o.id AND m.at = o.at AND m.actor = o.actor AND m.action = o.action AND m.target = o.target AND m.ip = o.ip
			WHERE m.id IS NULL ORDER BY o.id`)
		if err != nil {
			return fmt.Errorf("keep audit log: %w", err)
		}
		kept, _ = res.RowsAffected()
		if _, err := conn.ExecContext(ctx, `DETACH DATABASE old`); err != nil {
			return err
		}
	}
	actor, ip := info.By.Actor, info.By.IP
	if actor == "" {
		actor = "server computer"
	}
	m := info.Manifest
	target := fmt.Sprintf("backup of %s from %s (%s): %d cameras, %d users, %d rules; %d audit entries since kept",
		m.Host, m.Created.Format(time.RFC3339), m.Version, m.Cameras, m.Users, m.Rules, kept)
	_, err = conn.ExecContext(ctx, `INSERT INTO main.audit (at, actor, action, target, ip) VALUES (?, ?, ?, ?, ?)`,
		time.Now().UTC().Unix(), actor, "settings.restored", target, ip)
	return err
}
