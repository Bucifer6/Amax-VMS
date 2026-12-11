package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"slices"
	"strings"
)

// EmailGroup is a named list of people to email, such as "Monitoring" or
// "Facilities", that rules send to by name. Changing the group changes
// who every rule using it emails.
type EmailGroup struct {
	Name string   `json:"name"`
	To   []string `json:"to"`
}

// Limits on email groups.
const (
	MaxEmailGroups       = 50
	MaxEmailGroupMembers = 50
)

// ErrBadEmailGroup is wrapped by every email group validation error.
var ErrBadEmailGroup = errors.New("invalid email group")

const emailGroupsKey = "email_groups"

// CleanEmailGroups checks groups and puts them in a fixed form: names
// trimmed and unique, addresses parsed and unique.
func CleanEmailGroups(groups []EmailGroup) ([]EmailGroup, error) {
	bad := func(format string, a ...any) error {
		return fmt.Errorf("%w: %s", ErrBadEmailGroup, fmt.Sprintf(format, a...))
	}
	if len(groups) > MaxEmailGroups {
		return nil, bad("at most %d email groups", MaxEmailGroups)
	}
	out := make([]EmailGroup, 0, len(groups))
	seen := map[string]bool{}
	for _, g := range groups {
		name := strings.Join(strings.Fields(g.Name), " ")
		if name == "" || len([]rune(name)) > 60 {
			return nil, bad("a group needs a name of up to 60 characters")
		}
		if seen[strings.ToLower(name)] {
			return nil, bad("two groups are called %q", name)
		}
		seen[strings.ToLower(name)] = true
		if len(g.To) == 0 || len(g.To) > MaxEmailGroupMembers {
			return nil, bad("%q needs 1 to %d email addresses", name, MaxEmailGroupMembers)
		}
		to := make([]string, 0, len(g.To))
		for _, a := range g.To {
			addr, err := mail.ParseAddress(strings.TrimSpace(a))
			if err != nil {
				return nil, bad("%q is not an email address", a)
			}
			if !slices.Contains(to, addr.Address) {
				to = append(to, addr.Address)
			}
		}
		out = append(out, EmailGroup{Name: name, To: to})
	}
	slices.SortFunc(out, func(a, b EmailGroup) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return out, nil
}

// EmailGroups returns the email groups, by name.
func (s *Store) EmailGroups(ctx context.Context) ([]EmailGroup, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, emailGroupsKey).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return []EmailGroup{}, nil
	}
	if err != nil {
		return nil, err
	}
	var out []EmailGroup
	if err := json.Unmarshal([]byte(v), &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = []EmailGroup{}
	}
	return out, nil
}

// SetEmailGroups replaces the email groups.
func (s *Store) SetEmailGroups(ctx context.Context, groups []EmailGroup) ([]EmailGroup, error) {
	groups, err := CleanEmailGroups(groups)
	if err != nil {
		return nil, err
	}
	b, err := json.Marshal(groups)
	if err != nil {
		return nil, err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, emailGroupsKey, string(b))
	return groups, err
}

// Recipients returns the addresses an email action sends to: its own and
// its groups' members, each once. Groups that no longer exist are named
// in missing.
func Recipients(a RuleAction, groups []EmailGroup) (to, missing []string) {
	add := func(addr string) {
		if !slices.Contains(to, addr) {
			to = append(to, addr)
		}
	}
	for _, addr := range a.To {
		add(addr)
	}
	for _, name := range a.Groups {
		i := slices.IndexFunc(groups, func(g EmailGroup) bool { return strings.EqualFold(g.Name, name) })
		if i < 0 {
			missing = append(missing, name)
			continue
		}
		for _, addr := range groups[i].To {
			add(addr)
		}
	}
	return to, missing
}
