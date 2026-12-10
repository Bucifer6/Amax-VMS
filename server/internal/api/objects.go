package api

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// ObjectQuery is what a footage search such as "red car" or "person with
// a backpack" asks for.
type ObjectQuery struct {
	Filter store.ObjectFilter
	// Understood says what was searched for, in words.
	Understood string
	// Ignored are words the search did not understand.
	Ignored []string
}

var (
	queryKinds = map[string]string{
		"person": "person", "people": "person", "persons": "person", "man": "person", "men": "person",
		"woman": "person", "women": "person", "someone": "person", "somebody": "person", "pedestrian": "person",
		"child": "person", "children": "person", "kid": "person", "kids": "person", "boy": "person", "girl": "person",
		"vehicle": "vehicle", "vehicles": "vehicle",
	}
	queryClasses = map[string]string{
		"car": "car", "cars": "car", "taxi": "car",
		"van": "truck", "vans": "truck", "truck": "truck", "trucks": "truck", "lorry": "truck", "lorries": "truck", "pickup": "truck",
		"bus": "bus", "buses": "bus", "coach": "bus",
		"motorbike": "motorcycle", "motorbikes": "motorcycle", "motorcycle": "motorcycle", "motorcycles": "motorcycle", "scooter": "motorcycle", "moped": "motorcycle",
		"bike": "bicycle", "bikes": "bicycle", "bicycle": "bicycle", "bicycles": "bicycle", "cycle": "bicycle",
	}
	queryColours = map[string]string{
		"black": "black", "white": "white", "grey": "grey", "gray": "grey", "silver": "grey",
		"red": "red", "maroon": "red", "orange": "orange", "yellow": "yellow", "green": "green",
		"blue": "blue", "navy": "blue", "purple": "purple", "violet": "purple", "pink": "pink", "brown": "brown", "beige": "brown",
	}
	queryUpper = []string{"top", "tops", "shirt", "tshirt", "t-shirt", "jacket", "coat", "hoodie", "jumper", "sweater", "vest", "jersey", "blouse", "fleece"}
	queryLower = []string{"trousers", "pants", "jeans", "shorts", "skirt", "leggings", "bottoms"}
	queryCarry = map[string]string{
		"backpack": "backpack", "backpacks": "backpack", "rucksack": "backpack", "rucksacks": "backpack",
		"bag": "handbag", "bags": "handbag", "handbag": "handbag", "handbags": "handbag", "purse": "handbag",
		"suitcase": "suitcase", "suitcases": "suitcase", "luggage": "suitcase",
		"umbrella": "umbrella", "umbrellas": "umbrella",
	}
	queryFiller = []string{"a", "an", "the", "with", "in", "wearing", "carrying", "and", "on", "of", "dressed", "holding",
		"has", "having", "who", "is", "that", "any", "all", "coloured", "colored", "colour", "color", "find", "show", "me"}
)

// ParseObjectQuery reads a footage search in plain words.
func ParseObjectQuery(q string) ObjectQuery {
	var out ObjectQuery
	f := &out.Filter
	words := strings.FieldsFunc(strings.ToLower(q), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-')
	})
	pending := "" // a colour not yet tied to clothing
	general := []string{}
	for _, w := range words {
		switch {
		case queryColours[w] != "":
			if pending != "" {
				general = append(general, pending)
			}
			pending = queryColours[w]
		case slices.Contains(queryUpper, w):
			if pending != "" {
				f.Upper, pending = pending, ""
			}
			f.Kind = "person"
		case slices.Contains(queryLower, w):
			if pending != "" {
				f.Lower, pending = pending, ""
			}
			f.Kind = "person"
		case queryKinds[w] != "":
			f.Kind = queryKinds[w]
		case queryClasses[w] != "":
			f.Kind = "vehicle"
			if c := queryClasses[w]; !slices.Contains(f.Classes, c) {
				f.Classes = append(f.Classes, c)
			}
		case queryCarry[w] != "":
			f.Kind = "person"
			if c := queryCarry[w]; !slices.Contains(f.Carrying, c) {
				f.Carrying = append(f.Carrying, c)
			}
		case slices.Contains(queryFiller, w):
		default:
			out.Ignored = append(out.Ignored, w)
		}
	}
	if pending != "" {
		general = append(general, pending)
	}
	if len(general) > 0 {
		f.Colour = general[0]
		if len(general) > 1 {
			// "red and black": the first for the top, the second for the bottom.
			f.Colour = ""
			if f.Upper == "" {
				f.Upper = general[0]
			}
			if f.Lower == "" {
				f.Lower = general[1]
			}
			f.Kind = "person"
		}
	}
	out.Understood = describeQuery(f)
	return out
}

func describeQuery(f *store.ObjectFilter) string {
	var parts []string
	if f.Colour != "" && f.Kind != "person" {
		parts = append(parts, f.Colour)
	}
	switch {
	case len(f.Classes) > 0:
		names := map[string]string{"car": "cars", "truck": "vans and trucks", "bus": "buses", "motorcycle": "motorbikes", "bicycle": "bicycles"}
		var cs []string
		for _, c := range f.Classes {
			cs = append(cs, names[c])
		}
		parts = append(parts, strings.Join(cs, " or "))
	case f.Kind == "person":
		parts = append(parts, "people")
	case f.Kind == "vehicle":
		parts = append(parts, "vehicles")
	default:
		parts = append(parts, "people and vehicles")
	}
	var with []string
	if f.Colour != "" && f.Kind == "person" {
		with = append(with, f.Colour)
	}
	if f.Upper != "" {
		with = append(with, f.Upper+" top")
	}
	if f.Lower != "" {
		with = append(with, f.Lower+" bottoms")
	}
	if len(with) > 0 {
		parts = append(parts, "in "+strings.Join(with, " and "))
	}
	if len(f.Carrying) > 0 {
		parts = append(parts, "with a "+strings.Join(f.Carrying, " and a "))
	}
	return strings.Join(parts, " ")
}

// listObjects searches the people and vehicles the server's analytics saw:
// ?q=red car&camera=1&after=...&before=...&limit=100.
func (s *Server) listObjects(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	parsed := ParseObjectQuery(q.Get("q"))
	f := parsed.Filter
	f.Before = time.Now().Add(time.Minute)
	if v := q.Get("camera"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n <= 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid camera"})
			return
		}
		f.CameraID = n
	}
	for name, dst := range map[string]*time.Time{"before": &f.Before, "after": &f.After} {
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
	var err error
	if f.Only, err = s.restriction(r.Context(), who(r)); err != nil {
		s.internalError(w, "list objects", err)
		return
	}
	list, err := s.Store.Objects(r.Context(), f)
	if err != nil {
		s.internalError(w, "list objects", err)
		return
	}
	ignored := parsed.Ignored
	if ignored == nil {
		ignored = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"objects": list, "understood": parsed.Understood, "ignored": ignored})
}

// objectPicture returns the small JPEG of an object at its clearest.
func (s *Server) objectPicture(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid object id"})
		return
	}
	pic, camID, err := s.Store.ObjectPicture(r.Context(), id)
	if err == nil {
		_, err = s.camera(r.Context(), who(r), camID)
	}
	if err != nil || len(pic) == 0 {
		if err == nil || err == store.ErrNotFound || err == errNoCamera {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "picture not found"})
			return
		}
		s.internalError(w, "read object picture", err)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Write(pic)
}
