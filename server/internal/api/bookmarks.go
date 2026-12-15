package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// Bookmark events tell clients to refresh their bookmark lists.
const (
	BookmarkAdded   = "bookmark.added"
	BookmarkRemoved = "bookmark.removed"
)

// listBookmarks answers GET /api/v1/bookmarks?camera=&after=&before=&q=&limit=.
// after and before are RFC 3339 times and filter on the bookmark's start.
func (s *Server) listBookmarks(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var f store.BookmarkFilter
	var err error
	if v := q.Get("camera"); v != "" {
		if f.CameraID, err = strconv.ParseInt(v, 10, 64); err != nil || f.CameraID <= 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "camera must be a camera id"})
			return
		}
	}
	for _, p := range []struct {
		name string
		to   *time.Time
	}{{"after", &f.After}, {"before", &f.Before}} {
		if v := q.Get(p.name); v != "" {
			if *p.to, err = time.Parse(time.RFC3339, v); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": p.name + " must be an RFC 3339 time"})
				return
			}
		}
	}
	f.Text = q.Get("q")
	f.Limit, _ = strconv.Atoi(q.Get("limit"))
	if f.Only, err = s.restriction(r.Context(), who(r)); err != nil {
		s.internalError(w, "list bookmarks", err)
		return
	}
	list, err := s.Store.Bookmarks(r.Context(), f)
	if err != nil {
		s.internalError(w, "list bookmarks", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"bookmarks": list})
}

type bookmarkRequest struct {
	CameraID int64      `json:"camera_id"`
	Start    time.Time  `json:"start"`
	End      *time.Time `json:"end"`
	Note     string     `json:"note"`
}

// addBookmark marks a moment, or a stretch, of a camera's video with an
// optional note, in the user's name. It can't start in the future.
func (s *Server) addBookmark(w http.ResponseWriter, r *http.Request) {
	var req bookmarkRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	if req.Start.IsZero() {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "a bookmark needs a start time"})
		return
	}
	if req.Start.After(time.Now().Add(time.Minute)) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "a bookmark cannot start in the future"})
		return
	}
	cam, ok := s.cameraOr404(w, r, req.CameraID)
	if !ok {
		return
	}
	b := store.Bookmark{CameraID: cam.ID, Start: req.Start, End: req.End, Note: req.Note, By: who(r).Name}
	if err := s.Store.AddBookmark(r.Context(), &b); err != nil {
		if errors.Is(err, store.ErrBadBookmark) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		s.internalError(w, "add bookmark", err)
		return
	}
	s.audit(r, "", "bookmark.add", fmt.Sprintf("bookmark %d on camera %d (%s) at %s", b.ID, cam.ID, cam.Name, b.Start.Format(time.RFC3339)))
	s.publish(BookmarkAdded, cam.ID, map[string]any{"id": b.ID, "start": b.Start, "note": b.Note, "by": b.By})
	writeJSON(w, http.StatusCreated, b)
}

// deleteBookmark lets operators remove their own bookmarks and admins any.
func (s *Server) deleteBookmark(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	b, err := s.Store.Bookmark(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "bookmark not found"})
		return
	}
	if err != nil {
		s.internalError(w, "read bookmark", err)
		return
	}
	p := who(r)
	if _, err := s.camera(r.Context(), p, b.CameraID); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "bookmark not found"})
		return
	}
	if p.Role != store.RoleAdmin && p.Name != b.By {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "only an admin can remove someone else's bookmark"})
		return
	}
	// A bookmark keeps the video it marks past the camera's retention.
	// Someone else's asks for the admin's password again, unless they
	// signed in moments ago, so a stolen session can't let that video go;
	// your own doesn't.
	if p.Name != b.By && !s.confirmIdentity(w, r, "", "", "remove someone else's bookmark") {
		return
	}
	err = s.Store.DeleteBookmark(r.Context(), id)
	var held store.BookmarkInIncidentError
	if errors.As(err, &held) {
		// It keeps video for an incident.
		writeJSON(w, http.StatusConflict, map[string]string{"error": held.Error()})
		return
	}
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.internalError(w, "delete bookmark", err)
		return
	}
	s.audit(r, "", "bookmark.remove", fmt.Sprintf("bookmark %d on camera %d by %s: %q", b.ID, b.CameraID, b.By, b.Note))
	s.publish(BookmarkRemoved, b.CameraID, map[string]any{"id": b.ID})
	w.WriteHeader(http.StatusNoContent)
}
