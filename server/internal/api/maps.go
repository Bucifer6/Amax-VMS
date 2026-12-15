package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	_ "image/jpeg" // plan images may be JPEG
	"image/png"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/dxf"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// MapChanged tells clients to reload a map; data.deleted is true when it is gone.
const MapChanged = "map.changed"

// MaxMapImage is the largest plan image accepted.
const MaxMapImage = 15 << 20

// dxfSlot lets one DXF plan be drawn at a time: drawing one takes a core,
// and up to a few hundred megabytes, for up to a few seconds.
var dxfSlot = make(chan struct{}, 1)

// dxfTimeout is the longest a DXF upload waits for its turn and is drawn.
var dxfTimeout = time.Minute

// dxfHeld lets a few DXF uploads hold their file at once while they wait
// for dxfSlot: the one being drawn and two more. Others are refused as
// soon as the start of the file shows a DXF, before the rest is read, so
// uploads waiting their turn hold at most this many times MaxMapImage.
var dxfHeld = make(chan struct{}, 3)

// listMaps lists the site maps.
func (s *Server) listMaps(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.Maps(r.Context())
	if err != nil {
		s.internalError(w, "list maps", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"maps": list})
}

// getMap returns a site map and its layout, keeping only the cameras the
// user may see.
func (s *Server) getMap(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	m, err := s.Store.Map(r.Context(), id)
	if s.mapErr(w, err, "read map") {
		return
	}
	if p := who(r); !p.allowsAll() && m.Layout != nil {
		ids, err := s.restriction(r.Context(), p)
		if err != nil {
			s.internalError(w, "read map", err)
			return
		}
		kept := []store.MapCamera{}
		for _, c := range m.Layout.Cameras {
			if slices.Contains(ids, c.CameraID) {
				kept = append(kept, c)
			}
		}
		m.Layout.Cameras = kept
		for i, d := range m.Layout.Devices {
			m.Layout.Devices[i].Cameras = slices.DeleteFunc(slices.Clone(d.Cameras), func(c int64) bool { return !slices.Contains(ids, c) })
		}
	}
	writeJSON(w, http.StatusOK, m)
}

type mapRequest struct {
	Name   *string          `json:"name"`
	Layout *store.MapLayout `json:"layout"`
}

// createMap adds an empty site map with a name.
func (s *Server) createMap(w http.ResponseWriter, r *http.Request) {
	var req mapRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	name := ""
	if req.Name != nil {
		name = strings.TrimSpace(*req.Name)
	}
	if name == "" || len(name) > 100 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "a map needs a name of up to 100 characters"})
		return
	}
	m, err := s.Store.CreateMap(r.Context(), name)
	if err != nil {
		s.internalError(w, "create map", err)
		return
	}
	s.audit(r, "", "map.create", "map "+strconv.FormatInt(m.ID, 10))
	s.publish(MapChanged, 0, map[string]any{"map_id": m.ID})
	writeJSON(w, http.StatusCreated, m)
}

// updateMap renames a site map or replaces its layout.
func (s *Server) updateMap(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req mapRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body (layouts are limited to 1 MB)"})
		return
	}
	cur, err := s.Store.Map(r.Context(), id)
	if s.mapErr(w, err, "read map") {
		return
	}
	name := cur.Name
	if req.Name != nil {
		name = strings.TrimSpace(*req.Name)
		if name == "" || len(name) > 100 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "a map needs a name of up to 100 characters"})
			return
		}
	}
	if req.Layout != nil {
		if err := req.Layout.Validate(); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
	}
	m, err := s.Store.UpdateMap(r.Context(), id, name, req.Layout)
	if s.mapErr(w, err, "update map") {
		return
	}
	s.audit(r, "", "map.update", "map "+strconv.FormatInt(id, 10))
	s.publish(MapChanged, 0, map[string]any{"map_id": id})
	writeJSON(w, http.StatusOK, m)
}

// deleteMap removes a site map and its plan image.
func (s *Server) deleteMap(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if s.mapErr(w, s.Store.DeleteMap(r.Context(), id), "delete map") {
		return
	}
	s.audit(r, "", "map.delete", "map "+strconv.FormatInt(id, 10))
	s.publish(MapChanged, 0, map[string]any{"map_id": id, "deleted": true})
	w.WriteHeader(http.StatusNoContent)
}

// putMapImage takes a PNG or JPEG floor plan, or a DXF drawing, as the raw
// request body.
func (s *Server) putMapImage(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	body := http.MaxBytesReader(w, r.Body, MaxMapImage)
	tooBig := func() {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "the image must be at most 15 MB"})
	}
	head := make([]byte, dxf.HeadLen)
	n, err := io.ReadFull(body, head)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		tooBig()
		return
	}
	if dxf.MightBe(head[:n]) {
		// A DXF drawing waits its turn to be drawn holding all of it.
		select {
		case dxfHeld <- struct{}{}:
			defer func() { <-dxfHeld }()
		default:
			w.Header().Set("Retry-After", "60")
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "other plans are being drawn; try again in a minute"})
			return
		}
	}
	buf := bytes.NewBuffer(head[:n])
	if _, err := buf.ReadFrom(body); err != nil {
		tooBig()
		return
	}
	data := buf.Bytes()
	if dxf.Looks(data) {
		// A CAD plan: draw it once here and keep the picture.
		img, status, err := drawDXF(r.Context(), data)
		if err != nil {
			writeJSON(w, status, map[string]string{"error": err.Error()})
			return
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			s.internalError(w, "draw DXF plan", err)
			return
		}
		data = buf.Bytes()
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "png" && format != "jpeg") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "the plan must be a PNG or JPEG image, or a DXF drawing"})
		return
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 20000 || cfg.Height > 20000 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "the image must be at most 20000 pixels on each side"})
		return
	}
	err = s.Store.SetMapImage(r.Context(), id, data, "image/"+format, cfg.Width, cfg.Height)
	if s.mapErr(w, err, "save map image") {
		return
	}
	s.audit(r, "", "map.image", "map "+strconv.FormatInt(id, 10))
	s.publish(MapChanged, 0, map[string]any{"map_id": id})
	m, err := s.Store.Map(r.Context(), id)
	if s.mapErr(w, err, "read map") {
		return
	}
	writeJSON(w, http.StatusOK, m)
}

// drawDXF draws a DXF plan, one at a time and for at most dxfTimeout. It
// stops early when the request ends. On error it gives the status to
// answer with.
func drawDXF(ctx context.Context, data []byte) (image.Image, int, error) {
	ctx, cancel := context.WithTimeout(ctx, dxfTimeout)
	defer cancel()
	select {
	case dxfSlot <- struct{}{}:
		defer func() { <-dxfSlot }()
	case <-ctx.Done():
		return nil, http.StatusServiceUnavailable, errors.New("another plan is being drawn; try again in a minute")
	}
	d, err := dxf.Parse(ctx, bytes.NewReader(data))
	if err != nil {
		return nil, http.StatusBadRequest, errors.New(strings.TrimPrefix(err.Error(), "dxf: "))
	}
	img, err := d.Render(ctx, 4000)
	if err != nil {
		return nil, http.StatusBadRequest, errors.New(strings.TrimPrefix(err.Error(), "dxf: "))
	}
	return img, 0, nil
}

// getMapImage sends a site map's plan image.
func (s *Server) getMapImage(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	data, typ, err := s.Store.MapImage(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "this map has no plan image"})
		return
	}
	if err != nil {
		s.internalError(w, "read map image", err)
		return
	}
	w.Header().Set("Content-Type", typ)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Write(data)
}

// mapErr writes an error response and reports whether there was one.
func (s *Server) mapErr(w http.ResponseWriter, err error, what string) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, store.ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "map not found"})
	default:
		s.internalError(w, what, err)
	}
	return true
}
