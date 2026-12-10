package api

import (
	"encoding/json"
	"errors"
	"math/rand/v2"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/Bucifer6/amax-vms/server/internal/embed"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// minExamples is how many examples of a class users need to pick.
const minExamples = 3

// background is how many other objects a class is also trained against,
// as examples of what it isn't, besides the ones users picked.
const background = 300

var className = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N} '\-]{0,39}$`)

type classRequest struct {
	Name      string  `json:"name"`
	Kind      string  `json:"kind"`
	Positives []int64 `json:"positives"`
	Negatives []int64 `json:"negatives"`
}

// listClasses lists the classes users taught.
func (s *Server) listClasses(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.Classes(r.Context())
	if err != nil {
		s.internalError(w, "list classes", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"classes": list})
}

// saveClass teaches a class from examples (POST) or teaches it again
// (PUT /{id}). The search model must have looked at the examples.
func (s *Server) saveClass(w http.ResponseWriter, r *http.Request) {
	var req classRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	req.Name = strings.ToLower(strings.Join(strings.Fields(req.Name), " "))
	if !className.MatchString(req.Name) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "a class name is 1 to 40 letters, digits, spaces, hyphens or apostrophes"})
		return
	}
	if req.Kind != "" && req.Kind != "person" && req.Kind != "vehicle" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "kind is person, vehicle or empty"})
		return
	}
	if len(req.Positives) > 500 || len(req.Negatives) > 500 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "at most 500 examples of each"})
		return
	}
	c := store.Class{Name: req.Name, Kind: req.Kind, By: who(r).Name}
	if v := r.PathValue("id"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id <= 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid class id"})
			return
		}
		c.ID = id
	}
	// Only examples on cameras this user may see.
	only, err := s.restriction(r.Context(), who(r))
	if err != nil {
		s.internalError(w, "teach class", err)
		return
	}
	load := func(ids []int64) ([]store.Object, error) {
		if len(ids) == 0 {
			return nil, nil
		}
		return s.Store.Objects(r.Context(), store.ObjectFilter{IDs: ids, Only: only, WithEmbedding: true, Before: farFuture, Limit: 1000})
	}
	pos, err := load(req.Positives)
	if err != nil {
		s.internalError(w, "teach class", err)
		return
	}
	neg, err := load(req.Negatives)
	if err != nil {
		s.internalError(w, "teach class", err)
		return
	}
	if len(pos) < minExamples {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "pick at least 3 examples that the search model has looked at"})
		return
	}
	var ex []embed.Example
	var picked []int64
	for _, o := range pos {
		ex = append(ex, embed.Example{V: embed.Unpack(o.Embedding), Yes: true, Weight: 1})
		c.Positives = append(c.Positives, o.ID)
		picked = append(picked, o.ID)
	}
	for _, o := range neg {
		ex = append(ex, embed.Example{V: embed.Unpack(o.Embedding), Weight: 1})
		c.Negatives = append(c.Negatives, o.ID)
		picked = append(picked, o.ID)
	}
	// Other objects of the kind, most of which aren't examples of it,
	// count a little as examples of what it isn't.
	others, err := s.Store.Objects(r.Context(), store.ObjectFilter{Kind: req.Kind, WithEmbedding: true, Before: farFuture, Limit: 1000})
	if err != nil {
		s.internalError(w, "teach class", err)
		return
	}
	rand.Shuffle(len(others), func(i, j int) { others[i], others[j] = others[j], others[i] })
	n := 0
	for _, o := range others {
		if n == background {
			break
		}
		if slices.Contains(picked, o.ID) {
			continue
		}
		ex = append(ex, embed.Example{V: embed.Unpack(o.Embedding), Weight: 0.2, Background: true})
		n++
	}
	if len(ex) == len(pos) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "pick some examples of what it isn't too: there are no other pictures to compare with yet"})
		return
	}
	c.Weights, c.Accuracy = embed.Train(ex)
	if err := s.Store.SaveClass(r.Context(), &c); err != nil {
		switch {
		case errors.Is(err, store.ErrClassExists):
			writeJSON(w, http.StatusConflict, map[string]string{"error": "a class with that name exists"})
		case errors.Is(err, store.ErrNotFound):
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "class not found"})
		default:
			s.internalError(w, "save class", err)
		}
		return
	}
	s.audit(r, who(r).Name, "ai.class.save", c.Name)
	if s.SearchModel != nil {
		s.SearchModel.Relabel()
	}
	status := http.StatusCreated
	if r.Method == http.MethodPut {
		status = http.StatusOK
	}
	writeJSON(w, status, c)
}

// deleteClass forgets a class.
func (s *Server) deleteClass(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid class id"})
		return
	}
	if err := s.Store.DeleteClass(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "class not found"})
			return
		}
		s.internalError(w, "delete class", err)
		return
	}
	s.audit(r, who(r).Name, "ai.class.delete", strconv.FormatInt(id, 10))
	if s.SearchModel != nil {
		s.SearchModel.Relabel()
	}
	w.WriteHeader(http.StatusNoContent)
}

// takeClasses finds taught class names in a search, whole words, longest
// first, and returns their IDs, their names and the search without them.
func takeClasses(q string, classes []store.Class) ([]int64, []string, string) {
	sorted := slices.Clone(classes)
	slices.SortFunc(sorted, func(a, b store.Class) int { return len(b.Name) - len(a.Name) })
	lower := " " + strings.Join(strings.Fields(strings.ToLower(q)), " ") + " "
	var ids []int64
	var names []string
	for _, c := range sorted {
		for _, form := range []string{c.Name, c.Name + "s", c.Name + "es"} {
			if i := strings.Index(lower, " "+form+" "); i >= 0 {
				lower = lower[:i] + " " + lower[i+len(form)+2:]
				ids = append(ids, c.ID)
				names = append(names, c.Name)
				break
			}
		}
	}
	return ids, names, strings.TrimSpace(lower)
}
