package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net"
	"net/mail"
	"strconv"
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

// storedMail is the email settings as saved.
type storedMail struct {
	MailSettings
	// PasswordFor is the server the password was typed for (mailServer);
	// settings saved before v0.19.1 have none, and mean their own.
	PasswordFor string `json:"password_for,omitempty"`
}

// mailServer is where, and how, email settings send the password.
func mailServer(m MailSettings) string {
	return endpoint(net.JoinHostPort(m.Host, strconv.Itoa(m.Port)), "") + " " + m.Security
}

// Mail returns the email settings, with the password, for sending.
func (s *Store) Mail(ctx context.Context) (MailSettings, error) {
	m, err := s.mail(ctx)
	return m.MailSettings, err
}

func (s *Store) mail(ctx context.Context) (storedMail, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, mailKey).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return storedMail{MailSettings: MailSettings{Port: 587, Security: "starttls"}}, nil
	}
	if err != nil {
		return storedMail{}, err
	}
	var m storedMail
	if err := json.Unmarshal([]byte(v), &m); err != nil {
		return storedMail{}, err
	}
	if m.Password != "" {
		if m.Password, err = s.decrypt(m.Password); err != nil {
			return storedMail{}, err
		}
	}
	m.PasswordSet = m.Password != ""
	if m.PasswordFor == "" && m.Host != "" {
		m.PasswordFor = mailServer(m.MailSettings)
	}
	return m, nil
}

// SetMail saves the email settings. An empty password keeps the saved one
// unless clearPassword is true, but only for the server it was typed for:
// another server, port or security needs it again (ErrMailPasswordAgain).
// Turning email off keeps it for that server.
func (s *Store) SetMail(ctx context.Context, m MailSettings, clearPassword bool) (MailSettings, error) {
	if err := m.validate(); err != nil {
		return MailSettings{}, err
	}
	stored := storedMail{MailSettings: m}
	switch {
	case m.Password != "":
		stored.PasswordFor = mailServer(m)
	case !clearPassword:
		old, err := s.mail(ctx)
		if err != nil {
			return MailSettings{}, err
		}
		if old.Password != "" && m.Host != "" && mailServer(m) != old.PasswordFor {
			return MailSettings{}, ErrMailPasswordAgain
		}
		m.Password, stored.PasswordFor = old.Password, old.PasswordFor
	}
	stored.MailSettings = m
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
