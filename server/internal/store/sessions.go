package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"
	"unicode"
)

// SessionFrom says where a session was signed in from, for the list of
// who is signed in now. Sessions from before v0.22 have none of it.
type SessionFrom struct {
	// IP is the address the sign-in came from.
	IP string `json:"ip"`
	// Client is what signed in, as it said in X-Amax-Client, such as
	// "Amax app 0.22; Windows". When it said nothing, "Amax app (older)"
	// for an app before v0.22 and "API" for anything else.
	Client string `json:"client"`
	// Device is the computer's name, when the client gave one.
	Device string `json:"device"`
}

// MaxSessionText is the longest client or device name kept, in runes.
const MaxSessionText = 100

// Clean trims each field, drops control, format and private-use
// characters and shortens long text, since a client may send anything.
// Format characters include bidi overrides and zero-width characters,
// which could make a name show reversed or disguised in the list, the
// audit log and events.
func (f SessionFrom) Clean() SessionFrom {
	return SessionFrom{IP: cleanSessionText(f.IP, 64), Client: cleanSessionText(f.Client, MaxSessionText), Device: cleanSessionText(f.Device, MaxSessionText)}
}

func cleanSessionText(s string, limit int) string {
	s = strings.Map(func(r rune) rune {
		// Graphic is letters, marks, numbers, punctuation, symbols and
		// spaces: not Cc, Cf (bidi controls, zero-width characters), Co,
		// Cs, unassigned runes or line and paragraph separators.
		if !unicode.IsGraphic(r) || r == unicode.ReplacementChar {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > limit {
		s = strings.TrimSpace(string(r[:limit]))
	}
	return s
}

// newSessionID makes a session's public id: 24 hex characters, unrelated
// to its token.
func newSessionID() (string, error) {
	var raw [12]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}

// upgradeSessions gives sessions where they were signed in from (v0.22).
// Sessions from before get a public id and nothing else. Every session
// without an id gets one, also after an older server, which knows no
// ids, signed someone in.
func upgradeSessions(db *sql.DB) error {
	for _, col := range []string{"public_id", "ip", "client", "device"} {
		if err := addColumn(db, "sessions", col, "TEXT NOT NULL DEFAULT ''", ""); err != nil {
			return err
		}
	}
	_, err := db.Exec(`
UPDATE sessions SET public_id = lower(hex(randomblob(12))) WHERE public_id = '';
CREATE UNIQUE INDEX IF NOT EXISTS sessions_public ON sessions(public_id) WHERE public_id != '';
`)
	return err
}

// SignedIn is one session in the list of who is signed in now.
type SignedIn struct {
	ID       string    `json:"id"`
	UserID   int64     `json:"user_id"`
	Username string    `json:"username"`
	Role     Role      `json:"role"`
	Created  time.Time `json:"signed_in_at"`
	LastUsed time.Time `json:"last_used_at"`
	Expires  time.Time `json:"expires_at"`
	SessionFrom
	// TokenHash finds the session's open video; never sent.
	TokenHash string `json:"-"`
}

// signedInCols are the columns scanSignedIn reads, from sessions s
// joined with users u.
const signedInCols = `s.public_id, s.user_id, u.username, u.role, s.created_at, MAX(s.last_seen, s.created_at), s.expires_at, s.ip, s.client, s.device, s.token_hash`

// liveSession keeps the sessions that have not ended, by age or idle
// time, of users who may sign in. Its two arguments are now and now less
// SessionIdle, in Unix seconds.
const liveSession = `s.expires_at >= ? AND MAX(s.last_seen, s.created_at) >= ? AND u.disabled = 0`

func scanSignedIn(rows *sql.Rows) (SignedIn, error) {
	var x SignedIn
	var created, seen, exp int64
	if err := rows.Scan(&x.ID, &x.UserID, &x.Username, &x.Role, &created, &seen, &exp, &x.IP, &x.Client, &x.Device, &x.TokenHash); err != nil {
		return x, err
	}
	x.Created, x.LastUsed, x.Expires = time.Unix(created, 0).UTC(), time.Unix(seen, 0).UTC(), time.Unix(exp, 0).UTC()
	return x, nil
}

// SignedInSessions lists every session that is still signed in, by user
// name, newest first for each user.
func (s *Store) SignedInSessions(ctx context.Context) ([]SignedIn, error) {
	now := time.Now()
	rows, err := s.db.QueryContext(ctx, `SELECT `+signedInCols+` FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE `+liveSession+` ORDER BY u.username COLLATE NOCASE, s.created_at DESC, s.public_id`,
		now.Unix(), now.Add(-SessionIdle).Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SignedIn{}
	for rows.Next() {
		x, err := scanSignedIn(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// MaxEndSessions is the most sessions one request may name.
const MaxEndSessions = 1000

// EndSessionsByID signs out the sessions whose public ids are in ids,
// or, with allBut, every one but the session keep (an id; empty keeps
// none). It returns those that were still signed in. Ids that are
// unknown or already ended are skipped.
func (s *Store) EndSessionsByID(ctx context.Context, ids []string, allBut bool, keep string) ([]SignedIn, error) {
	if allBut {
		return s.endSessions(ctx, `s.public_id != ?`, keep)
	}
	if len(ids) == 0 {
		return []SignedIn{}, nil
	}
	b, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	return s.endSessions(ctx, `s.public_id != '' AND s.public_id IN (SELECT value FROM json_each(?))`, string(b))
}

// EndUserSessions signs a user out everywhere but the session token keep
// (empty: everywhere), and returns the sessions that were still signed
// in.
func (s *Store) EndUserSessions(ctx context.Context, userID int64, keep string) ([]SignedIn, error) {
	return s.endSessions(ctx, `s.user_id = ? AND s.token_hash != ?`, userID, hashToken(keep))
}

// endSessions deletes the sessions s for which cond holds, in one
// transaction, and returns those of them that were still signed in.
func (s *Store) endSessions(ctx context.Context, cond string, args ...any) ([]SignedIn, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	now := time.Now()
	rows, err := tx.QueryContext(ctx, `SELECT `+signedInCols+` FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE `+liveSession+` AND `+cond+` ORDER BY u.username COLLATE NOCASE, s.created_at DESC, s.public_id`,
		append([]any{now.Unix(), now.Add(-SessionIdle).Unix()}, args...)...)
	if err != nil {
		return nil, err
	}
	ended := []SignedIn{}
	for rows.Next() {
		x, err := scanSignedIn(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		ended = append(ended, x)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Ones that ended by themselves go too, as before.
	if _, err := tx.ExecContext(ctx, `DELETE FROM sessions AS s WHERE `+cond, args...); err != nil {
		return nil, err
	}
	return ended, tx.Commit()
}

// TokenHash is what the store keeps of a session token, to match open
// video, noted by token, to SignedIn.TokenHash.
func TokenHash(token string) string { return hashToken(token) }
