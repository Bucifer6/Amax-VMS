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

// MaxBackupSize bounds a backup file read for restoring.
const MaxBackupSize = 256 << 20

// Backup errors.
var (
	ErrBadPassphrase = errors.New("the passphrase is wrong, or the file is not an Amax VMS backup")
	ErrBadBackup     = errors.New("the file is not an Amax VMS backup")
	ErrShortPhrase   = fmt.Errorf("a backup passphrase is at least %d characters", MinBackupPassphrase)
)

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
	snapData, err := os.ReadFile(snap)
	if err != nil {
		return nil, m, err
	}
	if err := add("amaxvms.db", snapData); err != nil {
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
	out, err := seal(passphrase, plain.Bytes())
	return out, m, err
}

// trimSnapshot removes detection history from a database copy, which is
// large and not a setting, and counts what is left for the manifest.
func trimSnapshot(ctx context.Context, path string, m *BackupManifest) error {
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		return err
	}
	defer db.Close()
	for _, q := range []string{`DELETE FROM objects`, `VACUUM`} {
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
// server's at the next start (see ApplyRestore). It returns the backup's
// manifest.
func StageRestore(ctx context.Context, dataDir string, data []byte, passphrase string) (BackupManifest, error) {
	plain, err := open(passphrase, data)
	if err != nil {
		return BackupManifest{}, err
	}
	gz, err := gzip.NewReader(bytes.NewReader(plain))
	if err != nil {
		return BackupManifest{}, ErrBadBackup
	}
	files := map[string][]byte{}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return BackupManifest{}, ErrBadBackup
		}
		switch h.Name {
		case "manifest.json", "amaxvms.db", "secret.key", "server.crt", "server.key":
		default:
			continue // a newer backup's extra file
		}
		b, err := io.ReadAll(io.LimitReader(tr, MaxBackupSize))
		if err != nil {
			return BackupManifest{}, ErrBadBackup
		}
		files[h.Name] = b
	}
	var m BackupManifest
	if json.Unmarshal(files["manifest.json"], &m) != nil || len(files["amaxvms.db"]) == 0 || len(files["secret.key"]) != 32 {
		return BackupManifest{}, ErrBadBackup
	}
	stage := filepath.Join(dataDir, restoreDir)
	tmp := stage + ".tmp"
	_ = os.RemoveAll(tmp)
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		return m, err
	}
	for name, b := range files {
		if name == "manifest.json" {
			continue
		}
		if err := os.WriteFile(filepath.Join(tmp, name), b, 0o600); err != nil {
			os.RemoveAll(tmp)
			return m, err
		}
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
// in the data directory, so nothing is lost. It reports whether a
// restore was applied.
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
	entries, err := os.ReadDir(stage)
	if err != nil {
		return false, err
	}
	for _, e := range entries {
		if err := os.Rename(filepath.Join(stage, e.Name()), filepath.Join(dataDir, e.Name())); err != nil {
			return false, err
		}
	}
	return true, os.RemoveAll(stage)
}
