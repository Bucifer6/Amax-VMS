package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// Mailer sends an email; it is rules.SMTP in production.
type Mailer func(ctx context.Context, m store.MailSettings, to []string, subject, body string) error

// listRules lists the rules.
func (s *Server) listRules(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.Rules(r.Context())
	if err != nil {
		s.internalError(w, "list rules", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rules": list})
}

// saveRule adds a rule (POST) or replaces one (PUT /api/v1/rules/{id}),
// after checking the cameras, doors and other things it names exist. A
// replacement that leaves out when.source_names, as apps before 0.21 do,
// keeps the rule's saved source names.
func (s *Server) saveRule(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	var rule store.Rule
	if err == nil {
		err = json.NewDecoder(bytes.NewReader(body)).Decode(&rule)
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	rule.ID = 0
	status, action := http.StatusCreated, "rule.add"
	if r.PathValue("id") != "" {
		id, ok := pathID(w, r)
		if !ok {
			return
		}
		rule.ID, status, action = id, http.StatusOK, "rule.update"
		var sent struct {
			When struct {
				SourceNames json.RawMessage `json:"source_names"`
			} `json:"when"`
		}
		_ = json.NewDecoder(bytes.NewReader(body)).Decode(&sent)
		if sent.When.SourceNames == nil {
			old, err := s.Store.Rule(r.Context(), id)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				s.internalError(w, "save rule", err)
				return
			}
			rule.When.SourceNames = old.When.SourceNames
		}
	}
	if msg := s.checkRuleLinks(r, rule); msg != "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": msg})
		return
	}
	err = s.Store.SaveRule(r.Context(), &rule)
	switch {
	case errors.Is(err, store.ErrBadRule):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": strings.TrimPrefix(err.Error(), store.ErrBadRule.Error()+": ")})
		return
	case errors.Is(err, store.ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "rule not found"})
		return
	case err != nil:
		s.internalError(w, "save rule", err)
		return
	}
	s.audit(r, "", action, fmt.Sprintf("rule %d %q enabled=%v", rule.ID, rule.Name, rule.Enabled))
	writeJSON(w, status, rule)
}

// deleteRule removes a rule.
func (s *Server) deleteRule(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	rule, err := s.Store.Rule(r.Context(), id)
	if err == nil {
		err = s.Store.DeleteRule(r.Context(), id)
	}
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "rule not found"})
		return
	}
	if err != nil {
		s.internalError(w, "delete rule", err)
		return
	}
	s.audit(r, "", "rule.delete", fmt.Sprintf("rule %d %q", id, rule.Name))
	w.WriteHeader(http.StatusNoContent)
}

// getMail returns the email server settings, without the password.
func (s *Server) getMail(w http.ResponseWriter, r *http.Request) {
	m, err := s.Store.Mail(r.Context())
	if err != nil {
		s.internalError(w, "read email settings", err)
		return
	}
	m.Password = ""
	writeJSON(w, http.StatusOK, m)
}

// putMail saves the email server settings. An empty password keeps the saved
// one unless clear_password is set; another server, port or security needs
// it again.
func (s *Server) putMail(w http.ResponseWriter, r *http.Request) {
	var req struct {
		store.MailSettings
		// ClearPassword removes the saved password; an empty password
		// otherwise keeps it.
		ClearPassword bool `json:"clear_password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	m, err := s.Store.SetMail(r.Context(), req.MailSettings, req.ClearPassword)
	if errors.Is(err, store.ErrMailPasswordAgain) {
		s.audit(r, "", "mail.update.refused", fmt.Sprintf("saved password not sent to %s:%d (%s)", strings.TrimSpace(req.Host), req.Port, req.Security))
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if errors.Is(err, store.ErrBadMail) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err != nil {
		s.internalError(w, "save email settings", err)
		return
	}
	s.audit(r, "", "mail.update", m.Host)
	m.Password = ""
	writeJSON(w, http.StatusOK, m)
}

// testMail sends a test email with the saved settings and says how it went.
func (s *Server) testMail(w http.ResponseWriter, r *http.Request) {
	var req struct {
		To string `json:"to"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	to, err := mail.ParseAddress(strings.TrimSpace(req.To))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "that is not an email address"})
		return
	}
	m, err := s.Store.Mail(r.Context())
	if err != nil {
		s.internalError(w, "read email settings", err)
		return
	}
	if !m.Configured() || s.Mail == nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "set up the email server first"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	err = s.Mail(ctx, m, []string{to.Address}, "[Amax VMS] Test email",
		"This is a test from Amax VMS. Rules can send email through this server.\n")
	s.audit(r, "", "mail.test", to.Address)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// checkRuleLinks checks that the integrations and points a rule's actions
// name exist and are of the right type, so a typo shows when saving
// rather than when the rule runs.
func (s *Server) checkRuleLinks(r *http.Request, rule store.Rule) string {
	for _, a := range rule.Actions {
		switch a.Type {
		case store.ActionMQTT:
			in, err := s.Store.Integration(r.Context(), a.IntegrationID, false)
			if err != nil || in.Type != store.IntegrationMQTT {
				return "publishing to MQTT needs one of the MQTT integrations"
			}
		case store.ActionSetPoint:
			p, err := s.Store.Point(r.Context(), a.PointID)
			if err != nil {
				return "the point to set no longer exists"
			}
			in, err := s.Store.Integration(r.Context(), p.IntegrationID, false)
			if err != nil || in.Type != store.IntegrationHTTP {
				return "only points of HTTP integrations can be set by rules; others follow their panel"
			}
		}
	}
	return ""
}
