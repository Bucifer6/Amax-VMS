package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/mail"
	"strings"
)

// MailSettings is the email server rules send through.
type MailSettings struct {
	Host string `json:"host"`
	Port int    `json:"port"`
	// Security is "starttls" (usually port 587), "tls" (usually 465) or
	// "none" (only for a relay on a trusted network).
	Security string `json:"security"`
	Username string `json:"username"`
	// Password is never sent to clients; PasswordSet says whether there is one.
	Password    string `json:"password,omitempty"`
	PasswordSet bool   `json:"password_set"`
	From        string `json:"from"`
}

// ErrBadMail is returned for incomplete email settings.
var ErrBadMail = errors.New("email settings need a server, a port from 1 to 65535, security starttls, tls or none, and a from address")

// Configured reports whether email can be sent.
func (m MailSettings) Configured() bool { return m.Host != "" && m.From != "" }

func (m *MailSettings) validate() error {
	m.Host = strings.TrimSpace(m.Host)
	m.Username = strings.TrimSpace(m.Username)
	if m.Host == "" && m.From == "" {
		return nil // email turned off
	}
	if m.Host == "" || strings.ContainsAny(m.Host, " /:") || m.Port < 1 || m.Port > 65535 {
		return ErrBadMail
	}
	switch m.Security {
	case "starttls", "tls", "none":
	default:
		return ErrBadMail
	}
	from, err := mail.ParseAddress(strings.TrimSpace(m.From))
	if err != nil {
		return ErrBadMail
	}
	m.From = from.String()
	return nil
}

const mailKey = "mail"

// Mail returns the email settings, with the password, for sending.
func (s *Store) Mail(ctx context.Context) (MailSettings, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, mailKey).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return MailSettings{Port: 587, Security: "starttls"}, nil
	}
	if err != nil {
		return MailSettings{}, err
	}
	var m MailSettings
	if err := json.Unmarshal([]byte(v), &m); err != nil {
		return MailSettings{}, err
	}
	if m.Password != "" {
		if m.Password, err = s.decrypt(m.Password); err != nil {
			return MailSettings{}, err
		}
	}
	m.PasswordSet = m.Password != ""
	return m, nil
}

// SetMail saves the email settings. An empty password keeps the saved one
// unless clearPassword is true.
func (s *Store) SetMail(ctx context.Context, m MailSettings, clearPassword bool) (MailSettings, error) {
	if err := m.validate(); err != nil {
		return MailSettings{}, err
	}
	if m.Password == "" && !clearPassword {
		old, err := s.Mail(ctx)
		if err != nil {
			return MailSettings{}, err
		}
		m.Password = old.Password
	}
	stored := m
	stored.PasswordSet = false
	if m.Password != "" {
		enc, err := s.encrypt(m.Password)
		if err != nil {
			return MailSettings{}, err
		}
		stored.Password = enc
	}
	b, err := json.Marshal(stored)
	if err != nil {
		return MailSettings{}, err
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, mailKey, string(b)); err != nil {
		return MailSettings{}, err
	}
	m.PasswordSet = m.Password != ""
	return m, nil
}
