package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// Role decides what a user may do.
type Role string

const (
	// RoleViewer watches live video and recordings.
	RoleViewer Role = "viewer"
	// RoleOperator is a viewer who can also export video and handle events.
	RoleOperator Role = "operator"
	// RoleAdmin manages cameras, users, webhooks and settings.
	RoleAdmin Role = "admin"
)

// Valid reports whether r is a known role.
func (r Role) Valid() bool { return r == RoleViewer || r == RoleOperator || r == RoleAdmin }

// AtLeast reports whether r has at least the rights of min.
func (r Role) AtLeast(min Role) bool { return rank(r) >= rank(min) }

func rank(r Role) int {
	switch r {
	case RoleAdmin:
		return 3
	case RoleOperator:
		return 2
	case RoleViewer:
		return 1
	}
	return 0
}

// User is a person who can log in.
type User struct {
	ID        int64     `json:"id"`
	Username  string    `json:"username"`
	Role      Role      `json:"role"`
	Disabled  bool      `json:"disabled"`
	CreatedAt time.Time `json:"created_at"`
	// TwoFactor is true when signing in also needs a code from an
	// authenticator app.
	TwoFactor bool `json:"two_factor"`
	// Access lists the cameras the user may see; null means all. It has
	// no effect on admins.
	Access *CameraAccess `json:"camera_access"`
}

// AuditEntry records who did what.
type AuditEntry struct {
	ID     int64     `json:"id"`
	At     time.Time `json:"at"`
	Actor  string    `json:"actor"`
	Action string    `json:"action"`
	Target string    `json:"target"`
	IP     string    `json:"ip"`
}

// Errors returned by user operations.
var (
	ErrBadLogin      = errors.New("wrong username or password")
	ErrWeakPassword  = errors.New("password must be at least 10 characters")
	ErrUsernameTaken = errors.New("username already exists")
	ErrLastAdmin     = errors.New("the last enabled admin cannot be removed, disabled or demoted")
	ErrBadUsername   = errors.New("username must be 1 to 64 letters, digits or . _ - @")
	ErrBadRole       = errors.New("role must be viewer, operator or admin")
	// ErrTwoFactorRequired means the password was right and a code from
	// the user's authenticator app is needed too.
	ErrTwoFactorRequired = errors.New("enter the code from your authenticator app")
	ErrBadCode           = errors.New("that code is wrong or has expired")
	ErrNoTwoFactorSetup  = errors.New("start setting up two-factor sign-in first")
	// ErrBusy means so many passwords are being checked that this one
	// could not be in time.
	ErrBusy = errors.New("the server is busy checking other sign-ins; try again in a moment")
)

const usersSchema = `
CREATE TABLE IF NOT EXISTS users (
	id            INTEGER PRIMARY KEY AUTOINCREMENT,
	username      TEXT NOT NULL UNIQUE COLLATE NOCASE,
	password_hash TEXT NOT NULL,
	role          TEXT NOT NULL CHECK (role IN ('viewer', 'operator', 'admin')),
	disabled      INTEGER NOT NULL DEFAULT 0,
	created_at    INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS sessions (
	token_hash TEXT PRIMARY KEY,
	user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	created_at INTEGER NOT NULL,
	expires_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS audit (
	id     INTEGER PRIMARY KEY AUTOINCREMENT,
	at     INTEGER NOT NULL,
	actor  TEXT NOT NULL,
	action TEXT NOT NULL,
	target TEXT NOT NULL DEFAULT '',
	ip     TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS audit_at ON audit(at);
CREATE INDEX IF NOT EXISTS audit_actor ON audit(actor COLLATE NOCASE, id);
CREATE INDEX IF NOT EXISTS sessions_user ON sessions(user_id);
CREATE INDEX IF NOT EXISTS sessions_expires ON sessions(expires_at);
`

// SessionLifetime is the longest a login lasts.
const SessionLifetime = 30 * 24 * time.Hour

// SessionIdle ends a login that nothing has used for this long, such as
// one on a laptop that was lost or a token copied from a log. An open app
// uses its session every few seconds, so it never gets there.
const SessionIdle = 12 * time.Hour

// sessionTouch is how often a session in use has its last use saved.
const sessionTouch = time.Minute

// Session is one sign-in on one device.
type Session struct {
	// ID names the session in the list of who is signed in; it is not
	// the token and can't be used as one.
	ID       string    `json:"id"`
	Created  time.Time `json:"created_at"`
	LastUsed time.Time `json:"last_used_at"`
	Expires  time.Time `json:"expires_at"`
	SessionFrom
}

// bcryptCost is a variable so tests can make hashing fast.
var bcryptCost = 12

func validUsername(u string) bool {
	if len(u) < 1 || len(u) > 64 {
		return false
	}
	for _, r := range u {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._-@", r)) {
			return false
		}
	}
	return true
}

// AddUser creates a user who sees every camera.
func (s *Store) AddUser(ctx context.Context, username, password string, role Role) (User, error) {
	return s.AddUserWithAccess(ctx, username, password, role, nil)
}

// CheckNewUser reports what is wrong with a new account's username and
// password, before anything is done about it.
func CheckNewUser(username, password string) error {
	if !validUsername(strings.TrimSpace(username)) {
		return ErrBadUsername
	}
	if len(password) < 10 {
		return ErrWeakPassword
	}
	return nil
}

// AddUserWithAccess creates a user who sees only the cameras in access
// (nil: all of them). The access list is checked first and saved with
// the user, so a bad list never leaves behind an account that sees
// every camera.
func (s *Store) AddUserWithAccess(ctx context.Context, username, password string, role Role, access *CameraAccess) (User, error) {
	username = strings.TrimSpace(username)
	if err := CheckNewUser(username, password); err != nil {
		return User{}, err
	}
	if !role.Valid() {
		return User{}, ErrBadRole
	}
	if access != nil {
		c := CameraAccess{Cameras: slices.Clone(access.Cameras), Groups: slices.Clone(access.Groups)}
		if err := c.clean(); err != nil {
			return User{}, err
		}
		access = &c
	}
	enc, err := encodeAccess(access)
	if err != nil {
		return User{}, err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcryptCost)
	if err != nil {
		return User{}, err
	}
	u := User{Username: username, Role: role, CreatedAt: time.Now().UTC().Truncate(time.Second), Access: access}
	res, err := s.db.ExecContext(ctx, `INSERT INTO users (username, password_hash, role, created_at, camera_access) VALUES (?, ?, ?, ?, ?)`,
		username, string(hash), string(role), u.CreatedAt.Unix(), enc)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return User{}, ErrUsernameTaken
		}
		return User{}, err
	}
	u.ID, err = res.LastInsertId()
	return u, err
}

// Users lists every user.
func (s *Store) Users(ctx context.Context) ([]User, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, username, role, disabled, created_at, totp_secret != '', camera_access FROM users ORDER BY username`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []User{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// UserByID returns one user.
func (s *Store) UserByID(ctx context.Context, id int64) (User, error) {
	u, err := scanUser(s.db.QueryRowContext(ctx, `SELECT id, username, role, disabled, created_at, totp_secret != '', camera_access FROM users WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	return u, err
}

// UserByName returns the user with this username, in any case.
func (s *Store) UserByName(ctx context.Context, username string) (User, error) {
	u, err := scanUser(s.db.QueryRowContext(ctx, `SELECT id, username, role, disabled, created_at, totp_secret != '', camera_access FROM users WHERE username = ?`, username))
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	return u, err
}

type scanner interface{ Scan(...any) error }

func scanUser(row scanner) (User, error) {
	var u User
	var role string
	var disabled, created int64
	var access string
	if err := row.Scan(&u.ID, &u.Username, &role, &disabled, &created, &u.TwoFactor, &access); err != nil {
		return User{}, err
	}
	u.Access = decodeAccess(access)
	u.Role, u.Disabled, u.CreatedAt = Role(role), disabled != 0, time.Unix(created, 0).UTC()
	return u, nil
}

// UserUpdate holds the fields to change; nil means leave as is.
type UserUpdate struct {
	Role     *Role
	Password *string
	Disabled *bool
	// TwoFactorOff turns off the user's two-factor sign-in, for one who
	// lost their phone.
	TwoFactorOff bool
	// SetAccess changes the user's cameras to Access (nil: all cameras).
	SetAccess bool
	Access    *CameraAccess
}

// UpdateUser changes a user's role, password or disabled flag. Changing the
// password or disabling the user ends their sessions.
func (s *Store) UpdateUser(ctx context.Context, id int64, up UserUpdate) (User, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return User{}, err
	}
	defer tx.Rollback()
	cur, err := scanUser(tx.QueryRowContext(ctx, `SELECT id, username, role, disabled, created_at, totp_secret != '', camera_access FROM users WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, err
	}
	losesAdmin := cur.Role == RoleAdmin && !cur.Disabled &&
		((up.Role != nil && *up.Role != RoleAdmin) || (up.Disabled != nil && *up.Disabled))
	if losesAdmin {
		if err := ensureAnotherAdmin(ctx, tx, id); err != nil {
			return User{}, err
		}
	}
	endSessions := false
	if up.Role != nil {
		if !up.Role.Valid() {
			return User{}, ErrBadRole
		}
		if _, err := tx.ExecContext(ctx, `UPDATE users SET role = ? WHERE id = ?`, string(*up.Role), id); err != nil {
			return User{}, err
		}
		cur.Role = *up.Role
	}
	if up.Password != nil {
		if len(*up.Password) < 10 {
			return User{}, ErrWeakPassword
		}
		hash, err := bcrypt.GenerateFromPassword([]byte(*up.Password), bcryptCost)
		if err != nil {
			return User{}, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE users SET password_hash = ? WHERE id = ?`, string(hash), id); err != nil {
			return User{}, err
		}
		endSessions = true
	}
	if up.Disabled != nil {
		if _, err := tx.ExecContext(ctx, `UPDATE users SET disabled = ? WHERE id = ?`, boolInt(*up.Disabled), id); err != nil {
			return User{}, err
		}
		cur.Disabled = *up.Disabled
		endSessions = endSessions || *up.Disabled
	}
	if up.SetAccess {
		a := up.Access
		if a != nil {
			c := CameraAccess{Cameras: slices.Clone(a.Cameras), Groups: slices.Clone(a.Groups)}
			if err := c.clean(); err != nil {
				return User{}, err
			}
			a = &c
		}
		enc, err := encodeAccess(a)
		if err != nil {
			return User{}, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE users SET camera_access = ? WHERE id = ?`, enc, id); err != nil {
			return User{}, err
		}
		cur.Access = a
	}
	if up.TwoFactorOff {
		if _, err := tx.ExecContext(ctx, `UPDATE users SET totp_secret = '', totp_pending = '', totp_last = 0 WHERE id = ?`, id); err != nil {
			return User{}, err
		}
		cur.TwoFactor = false
	}
	if endSessions {
		if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, id); err != nil {
			return User{}, err
		}
	}
	return cur, tx.Commit()
}

// DeleteUser removes a user and their sessions.
func (s *Store) DeleteUser(ctx context.Context, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	cur, err := scanUser(tx.QueryRowContext(ctx, `SELECT id, username, role, disabled, created_at, totp_secret != '', camera_access FROM users WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if cur.Role == RoleAdmin && !cur.Disabled {
		if err := ensureAnotherAdmin(ctx, tx, id); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

func ensureAnotherAdmin(ctx context.Context, tx *sql.Tx, exceptID int64) error {
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE role = 'admin' AND disabled = 0 AND id != ?`, exceptID).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return ErrLastAdmin
	}
	return nil
}

// passwordChecks bounds how many passwords are checked at once. Each
// check takes a processor core for about a quarter of a second, and
// sign-ins from the network must not take every core from recording.
var passwordChecks = make(chan struct{}, max(1, runtime.NumCPU()/2))

// passwordCheckWait is how long a check waits for its turn.
var passwordCheckWait = 5 * time.Second

// comparePassword checks a password against its hash when there is room,
// or returns ErrBusy.
func comparePassword(ctx context.Context, hash []byte, password string) error {
	timer := time.NewTimer(passwordCheckWait)
	defer timer.Stop()
	select {
	case passwordChecks <- struct{}{}:
	case <-timer.C:
		return ErrBusy
	case <-ctx.Done():
		return ErrBusy
	}
	defer func() { <-passwordChecks }()
	return bcrypt.CompareHashAndPassword(hash, []byte(password))
}

// CheckPassword returns the enabled user with this username and password.
func (s *Store) CheckPassword(ctx context.Context, username, password string) (User, error) {
	var hash string
	var id int64
	var disabled int64
	err := s.db.QueryRowContext(ctx, `SELECT id, password_hash, disabled FROM users WHERE username = ?`, strings.TrimSpace(username)).Scan(&id, &hash, &disabled)
	if errors.Is(err, sql.ErrNoRows) {
		// Spend the same time as a real check so usernames can't be probed.
		if err := comparePassword(ctx, dummyHash(), password); errors.Is(err, ErrBusy) {
			return User{}, err
		}
		return User{}, ErrBadLogin
	}
	if err != nil {
		return User{}, err
	}
	if err := comparePassword(ctx, []byte(hash), password); errors.Is(err, ErrBusy) {
		return User{}, err
	} else if err != nil || disabled != 0 {
		return User{}, ErrBadLogin
	}
	return s.UserByID(ctx, id)
}

// Login checks a username and password, and the authenticator code for a
// user with two-factor sign-in, and starts a session. It returns the
// session token, which is shown once; only its hash is stored.
func (s *Store) Login(ctx context.Context, username, password, code string) (string, User, time.Time, error) {
	return s.LoginFrom(ctx, username, password, code, SessionFrom{})
}

// LoginFrom is Login for a sign-in from where from says.
func (s *Store) LoginFrom(ctx context.Context, username, password, code string, from SessionFrom) (string, User, time.Time, error) {
	u, err := s.CheckPassword(ctx, username, password)
	if err != nil {
		return "", User{}, time.Time{}, err
	}
	if u.TwoFactor {
		if strings.TrimSpace(code) == "" {
			return "", User{}, time.Time{}, ErrTwoFactorRequired
		}
		if err := s.useCode(ctx, u.ID, code); err != nil {
			return "", User{}, time.Time{}, err
		}
	}
	return s.NewSessionFrom(ctx, u.ID, from)
}

// NewSession starts a session for a user and returns its token.
func (s *Store) NewSession(ctx context.Context, userID int64) (string, User, time.Time, error) {
	return s.NewSessionFrom(ctx, userID, SessionFrom{})
}

// NewSessionFrom starts a session for a user, signed in from where from
// says, and returns its token.
func (s *Store) NewSessionFrom(ctx context.Context, userID int64, from SessionFrom) (string, User, time.Time, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", User{}, time.Time{}, err
	}
	token := hex.EncodeToString(raw[:])
	id, err := newSessionID()
	if err != nil {
		return "", User{}, time.Time{}, err
	}
	from = from.Clean()
	now := time.Now().UTC()
	exp := now.Add(SessionLifetime).Truncate(time.Second)
	if _, err := s.db.ExecContext(ctx, `INSERT INTO sessions (token_hash, user_id, created_at, expires_at, last_seen, public_id, ip, client, device) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		hashToken(token), userID, now.Unix(), exp.Unix(), now.Unix(), id, from.IP, from.Client, from.Device); err != nil {
		return "", User{}, time.Time{}, err
	}
	u, err := s.UserByID(ctx, userID)
	return token, u, exp, err
}

// UserForToken returns the enabled user a session token belongs to, and when it expires.
func (s *Store) UserForToken(ctx context.Context, token string) (User, time.Time, error) {
	u, ses, err := s.UserForSession(ctx, token)
	return u, ses.Expires, err
}

// UserForSession returns the enabled user a session token belongs to,
// and the session. A session past its lifetime, or unused for
// SessionIdle, has ended. Using it moves its last use on.
func (s *Store) UserForSession(ctx context.Context, token string) (User, Session, error) {
	return s.userForSession(ctx, token, true)
}

// SessionUser is UserForSession for the server's own checks, such as
// whether a stream opened with the token may still play: it doesn't move
// the session's last use on, so the check doesn't keep a session nobody
// uses from ending.
func (s *Store) SessionUser(ctx context.Context, token string) (User, Session, error) {
	return s.userForSession(ctx, token, false)
}

func (s *Store) userForSession(ctx context.Context, token string, touch bool) (User, Session, error) {
	if len(token) != 64 {
		return User{}, Session{}, ErrNotFound
	}
	var id, created, exp, seen int64
	var pub string
	var from SessionFrom
	err := s.db.QueryRowContext(ctx, `SELECT user_id, created_at, expires_at, last_seen, public_id, ip, client, device FROM sessions WHERE token_hash = ?`, hashToken(token)).
		Scan(&id, &created, &exp, &seen, &pub, &from.IP, &from.Client, &from.Device)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, Session{}, ErrNotFound
	}
	if err != nil {
		return User{}, Session{}, err
	}
	now := time.Now()
	ses := Session{ID: pub, Created: time.Unix(created, 0).UTC(), Expires: time.Unix(exp, 0).UTC(), LastUsed: time.Unix(max(seen, created), 0).UTC(), SessionFrom: from}
	if now.After(ses.Expires) || now.Sub(ses.LastUsed) > SessionIdle {
		_, _ = s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, hashToken(token))
		return User{}, Session{}, ErrNotFound
	}
	if touch && now.Sub(ses.LastUsed) >= sessionTouch {
		ses.LastUsed = now.UTC().Truncate(time.Second)
		_, _ = s.db.ExecContext(ctx, `UPDATE sessions SET last_seen = ? WHERE token_hash = ?`, ses.LastUsed.Unix(), hashToken(token))
	}
	u, err := s.UserByID(ctx, id)
	if err != nil {
		return User{}, Session{}, err
	}
	if u.Disabled {
		return User{}, Session{}, ErrNotFound
	}
	return u, ses, nil
}

// Logout ends a session.
func (s *Store) Logout(ctx context.Context, token string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, hashToken(token))
	return err
}

// EndSessions signs a user out everywhere but the session keep (empty:
// everywhere), and returns how many sessions ended.
func (s *Store) EndSessions(ctx context.Context, userID int64, keep string) (int, error) {
	ended, err := s.EndUserSessions(ctx, userID, keep)
	return len(ended), err
}

// PruneSessions deletes the sessions that have ended, past their lifetime
// or idle too long, which are otherwise only deleted when shown again.
func (s *Store) PruneSessions(ctx context.Context) (int, error) {
	now := time.Now()
	res, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at < ? OR MAX(last_seen, created_at) < ?`,
		now.Unix(), now.Add(-SessionIdle).Unix())
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// Audit records an action.
func (s *Store) Audit(ctx context.Context, actor, action, target, ip string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO audit (at, actor, action, target, ip) VALUES (?, ?, ?, ?, ?)`,
		time.Now().UTC().Unix(), actor, action, target, ip)
	return err
}

// AuditLog returns the newest entries first, at most limit of them
// (DefaultAuditPage when 0, at most MaxAuditPage).
func (s *Store) AuditLog(ctx context.Context, limit int) ([]AuditEntry, error) {
	entries, _, err := s.AuditEntries(ctx, AuditFilter{Limit: limit})
	return entries, err
}

var (
	dummyOnce sync.Once
	dummy     []byte
)

// dummyHash is compared against when a username doesn't exist.
func dummyHash() []byte {
	dummyOnce.Do(func() { dummy, _ = bcrypt.GenerateFromPassword([]byte("not-a-real-password"), bcryptCost) })
	return dummy
}

func hashToken(t string) string {
	sum := sha256.Sum256([]byte(t))
	return hex.EncodeToString(sum[:])
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// SetBcryptCostForTests lowers the hashing cost so other packages' tests run quickly.
func SetBcryptCostForTests(cost int) { bcryptCost = cost }

// HoldPasswordChecksForTests takes every place for checking passwords
// and makes a check give up at once, so other packages' tests can see a
// busy server. The returned function puts things back.
func HoldPasswordChecksForTests() (release func()) {
	wait := passwordCheckWait
	passwordCheckWait = 0
	for range cap(passwordChecks) {
		passwordChecks <- struct{}{}
	}
	return func() {
		for range cap(passwordChecks) {
			<-passwordChecks
		}
		passwordCheckWait = wait
	}
}

// HasUsers reports whether any user account exists. A server without one
// waits for its first-run setup.
func (s *Store) HasUsers(ctx context.Context) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM users)`).Scan(&n)
	return n == 1, err
}

// ResetPassword gives a user a new password, for someone at the server
// computer itself who can no longer sign in. It also turns the account
// back on and, unless keepTwoFactor, turns off its two-factor sign-in, in
// case the authenticator was lost too. Every session of the user ends,
// and the audit log records it.
func (s *Store) ResetPassword(ctx context.Context, username, password string, keepTwoFactor bool) (User, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, `SELECT id FROM users WHERE username = ?`, strings.TrimSpace(username)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, err
	}
	enabled := false
	u, err := s.UpdateUser(ctx, id, UserUpdate{Password: &password, Disabled: &enabled, TwoFactorOff: !keepTwoFactor})
	if err != nil {
		return User{}, err
	}
	target := u.Username
	if !keepTwoFactor {
		target += " (two-factor sign-in turned off)"
	}
	if err := s.Audit(ctx, "server computer", "user.password_reset", target, "local"); err != nil {
		return User{}, err
	}
	return u, nil
}
