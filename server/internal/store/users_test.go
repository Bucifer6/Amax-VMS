package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func init() { bcryptCost = 4 } // keep tests fast

func openTest(t *testing.T) *Store {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestUsersAndSessions(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()

	if _, err := s.AddUser(ctx, "john", "short", RoleAdmin); !errors.Is(err, ErrWeakPassword) {
		t.Errorf("weak password: %v", err)
	}
	if _, err := s.AddUser(ctx, "bad name!", "longenough123", RoleAdmin); err == nil {
		t.Error("expected invalid username error")
	}
	admin, err := s.AddUser(ctx, "john", "correct horse battery", RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddUser(ctx, "JOHN", "another password", RoleViewer); !errors.Is(err, ErrUsernameTaken) {
		t.Errorf("duplicate (case-insensitive) username: %v", err)
	}

	if _, _, _, err := s.Login(ctx, "john", "wrong password", ""); !errors.Is(err, ErrBadLogin) {
		t.Errorf("wrong password: %v", err)
	}
	if _, _, _, err := s.Login(ctx, "nobody", "whatever123", ""); !errors.Is(err, ErrBadLogin) {
		t.Errorf("unknown user: %v", err)
	}
	tok, u, _, err := s.Login(ctx, "John", "correct horse battery", "")
	if err != nil || u.ID != admin.ID || len(tok) != 64 {
		t.Fatalf("login: %v %+v %q", err, u, tok)
	}
	if got, _, err := s.UserForToken(ctx, tok); err != nil || got.Username != "john" {
		t.Fatalf("UserForToken: %v %+v", err, got)
	}
	// Change the last character; 1 time in 16 it is already "0".
	last := "0"
	if tok[63] == '0' {
		last = "1"
	}
	if _, _, err := s.UserForToken(ctx, tok[:63]+last); err == nil {
		t.Error("altered token accepted")
	}

	// The last admin is protected.
	viewer := RoleViewer
	yes := true
	if _, err := s.UpdateUser(ctx, admin.ID, UserUpdate{Role: &viewer}); !errors.Is(err, ErrLastAdmin) {
		t.Errorf("demote last admin: %v", err)
	}
	if _, err := s.UpdateUser(ctx, admin.ID, UserUpdate{Disabled: &yes}); !errors.Is(err, ErrLastAdmin) {
		t.Errorf("disable last admin: %v", err)
	}
	if err := s.DeleteUser(ctx, admin.ID); !errors.Is(err, ErrLastAdmin) {
		t.Errorf("delete last admin: %v", err)
	}

	// A second admin makes it possible, and disabling ends sessions.
	if _, err := s.AddUser(ctx, "backup", "backup password 1", RoleAdmin); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateUser(ctx, admin.ID, UserUpdate{Disabled: &yes}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.UserForToken(ctx, tok); err == nil {
		t.Error("session survived disabling the user")
	}
	if _, _, _, err := s.Login(ctx, "john", "correct horse battery", ""); !errors.Is(err, ErrBadLogin) {
		t.Error("disabled user could log in")
	}

	if err := s.Logout(ctx, tok); err != nil {
		t.Fatal(err)
	}
	users, err := s.Users(ctx)
	if err != nil || len(users) != 2 {
		t.Fatalf("Users: %v %v", users, err)
	}
}

func TestPasswordChangeEndsSessions(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	u, _ := s.AddUser(ctx, "op", "operator password", RoleOperator)
	tok, _, _, err := s.Login(ctx, "op", "operator password", "")
	if err != nil {
		t.Fatal(err)
	}
	np := "a new password!"
	if _, err := s.UpdateUser(ctx, u.ID, UserUpdate{Password: &np}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.UserForToken(ctx, tok); err == nil {
		t.Error("old session still valid after password change")
	}
	if _, _, _, err := s.Login(ctx, "op", np, ""); err != nil {
		t.Errorf("new password: %v", err)
	}
}

func TestAudit(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	s.Audit(ctx, "john", "camera.add", "camera 1", "10.0.0.2")
	s.Audit(ctx, "john", "user.add", "user 2", "10.0.0.2")
	log, err := s.AuditLog(ctx, 10)
	if err != nil || len(log) != 2 || log[0].Action != "user.add" {
		t.Fatalf("audit = %+v, %v", log, err)
	}
}

func TestRoles(t *testing.T) {
	if !RoleAdmin.AtLeast(RoleOperator) || RoleViewer.AtLeast(RoleOperator) || Role("x").Valid() {
		t.Error("role ordering wrong")
	}
}

func TestResetPassword(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	u, _ := s.AddUser(ctx, "boss", "forgotten password", RoleAdmin)
	tok, _, _, err := s.Login(ctx, "boss", "forgotten password", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE users SET totp_secret = 'x', disabled = 1 WHERE id = ?`, u.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ResetPassword(ctx, "nobody", "a new password!", false); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown user: %v", err)
	}
	if _, err := s.ResetPassword(ctx, "boss", "short", false); !errors.Is(err, ErrWeakPassword) {
		t.Errorf("short password: %v", err)
	}
	got, err := s.ResetPassword(ctx, " boss ", "a new password!", false)
	if err != nil {
		t.Fatal(err)
	}
	if got.Disabled || got.TwoFactor {
		t.Errorf("after reset: %+v", got)
	}
	if _, _, err := s.UserForToken(ctx, tok); err == nil {
		t.Error("old session still valid after reset")
	}
	if _, _, _, err := s.Login(ctx, "boss", "a new password!", ""); err != nil {
		t.Errorf("new password: %v", err)
	}
	// Keeping two-factor sign-in.
	if _, err := s.db.Exec(`UPDATE users SET totp_secret = 'x' WHERE id = ?`, u.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := s.ResetPassword(ctx, "boss", "another password", true); err != nil || !got.TwoFactor {
		t.Errorf("keep two-factor: %+v %v", got, err)
	}
	log, _ := s.AuditLog(ctx, 10)
	if len(log) < 2 || log[0].Action != "user.password_reset" || log[0].Target != "boss" ||
		log[1].Target != "boss (two-factor sign-in turned off)" || log[0].Actor != "server computer" {
		t.Errorf("audit: %+v", log)
	}
}

// A session nothing has used for SessionIdle has ended, however long its
// lifetime had left; one in use moves its last use on. Ended sessions
// are deleted by PruneSessions even if never shown again.
func TestSessionsEndWhenIdle(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	u, err := s.AddUser(ctx, "amy", "amy's password", RoleOperator)
	if err != nil {
		t.Fatal(err)
	}
	idle, _, _, _ := s.NewSession(ctx, u.ID)
	busy, _, _, _ := s.NewSession(ctx, u.ID)
	old, _, _, _ := s.NewSession(ctx, u.ID)
	ago := func(d time.Duration) int64 { return time.Now().Add(-d).Unix() }
	s.db.Exec(`UPDATE sessions SET created_at = ?, last_seen = ? WHERE token_hash = ?`, ago(48*time.Hour), ago(SessionIdle+time.Minute), hashToken(idle))
	s.db.Exec(`UPDATE sessions SET created_at = ?, last_seen = ? WHERE token_hash = ?`, ago(48*time.Hour), ago(5*time.Minute), hashToken(busy))
	s.db.Exec(`UPDATE sessions SET expires_at = ? WHERE token_hash = ?`, ago(time.Second), hashToken(old))

	if _, _, err := s.UserForSession(ctx, busy); err != nil {
		t.Fatalf("a session in use ended: %v", err)
	}
	var seen int64
	s.db.QueryRow(`SELECT last_seen FROM sessions WHERE token_hash = ?`, hashToken(busy)).Scan(&seen)
	if time.Since(time.Unix(seen, 0)) > time.Minute {
		t.Errorf("using a session didn't move its last use on")
	}
	n, err := s.PruneSessions(ctx)
	if err != nil || n != 2 {
		t.Fatalf("pruned %d, %v; want the idle and the expired one", n, err)
	}
	if _, _, err := s.UserForSession(ctx, idle); !errors.Is(err, ErrNotFound) {
		t.Errorf("an idle session still works: %v", err)
	}
	if _, _, err := s.UserForSession(ctx, busy); err != nil {
		t.Errorf("pruning ended a session in use: %v", err)
	}
	// Signing out everywhere else keeps only this one.
	other, _, _, _ := s.NewSession(ctx, u.ID)
	if n, err := s.EndSessions(ctx, u.ID, busy); err != nil || n != 1 {
		t.Fatalf("end others: %d %v", n, err)
	}
	if _, _, err := s.UserForSession(ctx, other); !errors.Is(err, ErrNotFound) {
		t.Error("another session survived")
	}
	if _, _, err := s.UserForSession(ctx, busy); err != nil {
		t.Errorf("the kept session ended: %v", err)
	}
}

// The server's own checks of a session, such as whether a stream opened
// with it may still play, don't count as using it, so they don't keep a
// session nobody uses from ending.
func TestSessionUserDoesNotUseTheSession(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	u, err := s.AddUser(ctx, "amy", "amy's password", RoleOperator)
	if err != nil {
		t.Fatal(err)
	}
	tok, _, _, _ := s.NewSession(ctx, u.ID)
	last := time.Now().Add(-5 * time.Minute).Unix()
	s.db.Exec(`UPDATE sessions SET created_at = ?, last_seen = ? WHERE token_hash = ?`, last-60, last, hashToken(tok))
	got, ses, err := s.SessionUser(ctx, tok)
	if err != nil || got.ID != u.ID || ses.LastUsed.Unix() != last {
		t.Fatalf("SessionUser: %+v %+v %v", got, ses, err)
	}
	var seen int64
	s.db.QueryRow(`SELECT last_seen FROM sessions WHERE token_hash = ?`, hashToken(tok)).Scan(&seen)
	if seen != last {
		t.Errorf("checking the session moved its last use on")
	}
	idle := time.Now().Add(-SessionIdle - time.Minute).Unix()
	s.db.Exec(`UPDATE sessions SET created_at = ?, last_seen = ? WHERE token_hash = ?`, idle, idle, hashToken(tok))
	if _, _, err := s.SessionUser(ctx, tok); !errors.Is(err, ErrNotFound) {
		t.Errorf("an idle session still checks out: %v", err)
	}
}
