package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// DataReceived is the event sent for each record of external data.
const DataReceived = "data.received"

// inboundData takes a record of external data, such as a number plate
// read or a till receipt, from another system signed in with its HTTP
// integration's token. Body: {"text": "...", "fields": {"plate": "..."},
// "cameras": [ids] or "camera": "name", "at": RFC 3339}.
func (s *Server) inboundData(w http.ResponseWriter, r *http.Request) {
	in, ok := s.integrationFromToken(w, r, "data record")
	if !ok {
		return
	}
	var req struct {
		Text    string         `json:"text"`
		Fields  map[string]any `json:"fields"`
		Cameras []int64        `json:"cameras"`
		Camera  string         `json:"camera"`
		At      string         `json:"at"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	d := store.DataRecord{SourceID: in.ID, Source: in.Name, Text: req.Text, Cameras: req.Cameras, Fields: map[string]string{}}
	for k, v := range req.Fields {
		switch v := v.(type) {
		case string:
			d.Fields[k] = v
		case nil:
		default:
			b, _ := json.Marshal(v)
			d.Fields[k] = string(b)
		}
	}
	now := time.Now()
	d.At = now
	if req.At != "" {
		t, err := time.Parse(time.RFC3339Nano, req.At)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "at must be an RFC 3339 time"})
			return
		}
		// Clocks drift; a time far from now is the sender's mistake.
		if t.After(now.Add(5*time.Minute)) || t.Before(now.AddDate(0, 0, -7)) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "at must be within the last 7 days"})
			return
		}
		d.At = t
	}
	cams, err := s.Store.Cameras(r.Context())
	if err != nil {
		s.internalError(w, "data record", err)
		return
	}
	if name := strings.TrimSpace(req.Camera); name != "" {
		found := false
		for _, c := range cams {
			if strings.EqualFold(c.Name, name) {
				d.Cameras, found = append(d.Cameras, c.ID), true
			}
		}
		if !found {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("no camera is called %q", name)})
			return
		}
	}
	for _, id := range d.Cameras {
		if !slices.ContainsFunc(cams, func(c store.Camera) bool { return c.ID == id }) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("there is no camera %d", id)})
			return
		}
	}
	if s.integrationError(w, "data record", s.Store.AddData(r.Context(), &d)) {
		return
	}
	s.publishAt(DataReceived, 0, d.At, map[string]any{
		"record_id": d.ID, "source_id": d.SourceID, "source": d.Source,
		"text": d.Text, "fields": d.Fields, "cameras": d.Cameras,
	})
	writeJSON(w, http.StatusCreated, map[string]any{"id": d.ID})
}

// listData searches external data, newest first. Query: q (text), source,
// camera, after, before (RFC 3339), before_id (paging), limit. A user
// limited to some cameras sees records of those cameras only.
func (s *Server) listData(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := store.DataQuery{Text: q.Get("q")}
	for name, dst := range map[string]*int64{"source": &f.SourceID, "camera": &f.CameraID, "before_id": &f.Before} {
		if v := q.Get(name); v != "" {
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil || n < 0 {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": name + " must be a number"})
				return
			}
			*dst = n
		}
	}
	for name, dst := range map[string]*time.Time{"after": &f.From, "before": &f.To} {
		if v := q.Get(name); v != "" {
			t, err := time.Parse(time.RFC3339Nano, v)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": name + " must be an RFC 3339 time"})
				return
			}
			*dst = t
		}
	}
	f.Limit, _ = strconv.Atoi(q.Get("limit"))
	only, err := s.restriction(r.Context(), who(r))
	if err != nil {
		s.internalError(w, "list data", err)
		return
	}
	// The store leaves out other cameras' records before it counts the
	// page, so a restricted user's pages are full while records remain.
	f.Only = only
	list, err := s.Store.Data(r.Context(), f)
	if err != nil {
		s.internalError(w, "list data", err)
		return
	}
	if only != nil {
		for i := range list {
			list[i].Cameras = slices.DeleteFunc(list[i].Cameras, func(id int64) bool { return !slices.Contains(only, id) })
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"records": list})
}

// dataSources lists the HTTP integrations, which are what send data, for
// the search page's filter.
func (s *Server) dataSources(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.Integrations(r.Context(), false)
	if err != nil {
		s.internalError(w, "list data sources", err)
		return
	}
	type source struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	}
	out := []source{}
	for _, in := range list {
		if in.Type == store.IntegrationHTTP {
			out = append(out, source{in.ID, in.Name})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"sources": out})
}
