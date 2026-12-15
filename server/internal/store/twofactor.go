package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/totp"
)

// StartTwoFactor makes a new authenticator secret for a user and keeps it
// until EnableTwoFactor confirms the app has it. Sign-in is unchanged
// until then.
func (s *Store) StartTwoFactor(ctx context.Context, userID int64) (string, error) {
	secret, err := totp.NewSecret()
	if err != nil {
		return "", err
	}
	enc, err := s.encrypt(secret)
	if err != nil {
		return "", err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE users SET totp_pending = ? WHERE id = ?`, enc, userID)
	if err != nil {
		return "", err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return "", ErrNotFound
	}
	return secret, nil
}

// EnableTwoFactor turns on two-factor sign-in with the secret from
// StartTwoFactor, once a code from the app proves it was set up.
func (s *Store) EnableTwoFactor(ctx context.Context, userID int64, code string) error {
	var enc string
	err := s.db.QueryRowContext(ctx, `SELECT totp_pending FROM users WHERE id = ?`, userID).Scan(&enc)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if enc == "" {
		return ErrNoTwoFactorSetup
	}
	secret, err := s.decrypt(enc)
	if err != nil {
		return err
	}
	step, ok := totp.Verify(secret, code, time.Now(), 0)
	if !ok {
		return ErrBadCode
	}
	_, err = s.db.ExecContext(ctx, `UPDATE users SET totp_secret = totp_pending, totp_pending = '', totp_last = ? WHERE id = ?`, step, userID)
	return err
}

// DisableTwoFactor turns off two-factor sign-in after checking a current
// code, so a session left open can't remove it.
func (s *Store) DisableTwoFactor(ctx context.Context, userID int64, code string) error {
	if err := s.useCode(ctx, userID, code); err != nil {
		return err
	}
	_, err := s.UpdateUser(ctx, userID, UserUpdate{TwoFactorOff: true})
	return err
}

// CheckCode checks a code from the user's authenticator app, for an
// action that asks for it again, and uses it up.
func (s *Store) CheckCode(ctx context.Context, userID int64, code string) error {
	return s.useCode(ctx, userID, code)
}

// useCode checks a code from the user's app and marks its time step used,
// so the same code can't sign in twice.
func (s *Store) useCode(ctx context.Context, userID int64, code string) error {
	var enc string
	var last int64
	err := s.db.QueryRowContext(ctx, `SELECT totp_secret, totp_last FROM users WHERE id = ?`, userID).Scan(&enc, &last)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if enc == "" {
		return ErrNoTwoFactorSetup
	}
	secret, err := s.decrypt(enc)
	if err != nil {
		return err
	}
	step, ok := totp.Verify(secret, code, time.Now(), last)
	if !ok {
		return ErrBadCode
	}
	// Two sign-ins with the same code at once: only one moves totp_last.
	res, err := s.db.ExecContext(ctx, `UPDATE users SET totp_last = ? WHERE id = ? AND totp_last < ?`, step, userID, step)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrBadCode
	}
	return nil
}
