package api

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// backup sends an encrypted settings backup: cameras, users, rules, maps,
// doors, integrations and the rest, without recordings or detection
// history. The passphrase is needed to restore it.
//
// The file holds the key to every camera password and the server's TLS
// key, so the admin's password (and code, with two-factor sign-in) is
// asked for again unless they signed in moments ago.
func (s *Server) backup(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Passphrase string `json:"passphrase"`
		// Password and Code confirm it is the admin asking.
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	if len(req.Passphrase) < store.MinBackupPassphrase {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": store.ErrShortPhrase.Error()})
		return
	}
	if !s.confirmIdentity(w, r, req.Password, req.Code, "make a backup") {
		return
	}
	data, m, err := s.Store.Backup(r.Context(), req.Passphrase, Version)
	if errors.Is(err, store.ErrShortPhrase) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if errors.Is(err, store.ErrBackupTooBig) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	if err != nil {
		s.internalError(w, "make backup", err)
		return
	}
	s.audit(r, "", "settings.backup", fmt.Sprintf("%d cameras, %d users, %d rules", m.Cameras, m.Users, m.Rules))
	// For the health page, which warns when the last backup is old.
	if err := s.Store.SetLastBackup(r.Context(), time.Now()); err != nil {
		s.Log.Warn("cannot save when the settings were backed up", "err", err)
	}
	name := "amax-vms-settings-" + time.Now().Format("2006-01-02") + ".amaxbackup"
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Content-Length", fmt.Sprint(len(data)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// restore checks an uploaded backup (the body) with the passphrase in the
// X-Backup-Passphrase header (base64url), and keeps it to replace this server's
// settings when the server restarts. With ?restart=1 the server then
// restarts by itself, if it can. It replaces every user and setting, so
// unless the admin signed in moments ago it asks for their password again,
// in the X-Confirm-Password and X-Confirm-Code headers. The server's
// history stays, and every session ends (see store.ApplyRestore).
func (s *Server) restore(w http.ResponseWriter, r *http.Request) {
	if s.DataDir == "" {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "restoring is not available on this server"})
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, store.MaxBackupSize))
	if err != nil {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "the file is too big for a settings backup"})
		return
	}
	// The passphrase comes base64url-encoded, so any text fits in a header.
	phrase, err := base64.URLEncoding.DecodeString(r.Header.Get("X-Backup-Passphrase"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "the passphrase header is not base64"})
		return
	}
	if !s.confirmIdentity(w, r, "", "", "restore a backup") {
		return
	}
	// Who restored it goes in the restored database's audit log.
	m, err := store.StageRestore(r.Context(), s.DataDir, data, string(phrase), store.RestoredBy{Actor: who(r).Name, IP: clientIP(r)})
	if errors.Is(err, store.ErrBadPassphrase) || errors.Is(err, store.ErrBadBackup) {
		s.audit(r, "", "settings.restore_failed", "")
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
		return
	}
	if err != nil {
		s.internalError(w, "stage restore", err)
		return
	}
	s.audit(r, "", "settings.restore", fmt.Sprintf("backup of %s from %s (%s): %d cameras, %d users, %d rules",
		m.Host, m.Created.Format(time.RFC3339), m.Version, m.Cameras, m.Users, m.Rules))
	restarting := r.URL.Query().Get("restart") == "1" && s.Restart != nil
	writeJSON(w, http.StatusOK, map[string]any{"manifest": m, "restarting": restarting})
	if restarting {
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		go func() {
			time.Sleep(time.Second) // let the answer reach the app
			s.Restart()
		}()
	}
}
