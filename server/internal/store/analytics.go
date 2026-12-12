package store

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Analytics are the server's own video analytics for a camera, run on
// still frames the camera serves.
type Analytics struct {
	// Motion turns on motion detection on the server.
	Motion bool `json:"motion"`
	// Sensitivity runs from 1 (only large, clear movement) to 10 (small
	// changes); 0 means the default, 5.
	Sensitivity int `json:"sensitivity"`
	// Zones limit detection to these areas; none means the whole picture.
	Zones []Zone `json:"zones"`
	// Objects turns on detecting people and vehicles, when the server has
	// a detection model.
	Objects bool `json:"objects"`
	// Targets are what object detection looks for: "person", "vehicle",
	// a kind of vehicle ("car", "truck", "bus", "motorcycle", "bicycle"),
	// "site" (anything the site's own trained model finds) or one of its
	// class names. None means people, vehicles and site classes.
	Targets []string `json:"targets"`
	// Rules are the enhanced analytics: line crossing, intrusion,
	// loitering, crowds and objects left behind. They need detection.
	Rules []AnalyticsRule `json:"rules"`
}

// Analytics rule types.
const (
	RuleLine      = "line_crossing"
	RuleIntrusion = "intrusion"
	RuleLoitering = "loitering"
	RuleCrowd     = "crowd"
	RuleLeft      = "left_object"
)

// RuleTypes are the enhanced analytics rule types; each raises alarms of
// the same kind.
var RuleTypes = []string{RuleLine, RuleIntrusion, RuleLoitering, RuleCrowd, RuleLeft}

// TargetKinds are the built-in detection targets.
var TargetKinds = []string{"person", "vehicle", "car", "truck", "bus", "motorcycle", "bicycle", "site"}

// AnalyticsRule is one enhanced analytics rule on a camera.
type AnalyticsRule struct {
	// Name is shown with the alarms it raises, such as "Gate line".
	Name string `json:"name"`
	// Type is one of RuleTypes.
	Type string `json:"type"`
	// Targets limit the rule to these targets (as Analytics.Targets);
	// none means the camera's targets. Left object watches bags and
	// cases, whatever this says.
	Targets []string `json:"targets"`
	// Line is the line crossed, from A to B, for line crossing.
	Line [2][2]float64 `json:"line"`
	// Direction is "both", "forward" (from the left of A to B to its
	// right, the way the app's arrow points) or "back".
	Direction string `json:"direction"`
	// Area is the polygon the rule watches; none means the whole picture.
	Area [][2]float64 `json:"area"`
	// Seconds is how long someone stays before loitering, or a bag
	// stays alone before it is left; 0 uses 30 (loitering) or 60.
	Seconds int `json:"seconds"`
	// Count is how many at once make a crowd; 0 uses 5.
	Count int `json:"count"`
	// Colour, when set, limits the rule to objects of that colour (a
	// vehicle's body, or a person's top or bottom), such as "red".
	Colour string `json:"colour"`
}

// Wait is how long the rule waits: loitering or a left object.
func (r AnalyticsRule) Wait() time.Duration {
	if r.Seconds > 0 {
		return time.Duration(r.Seconds) * time.Second
	}
	if r.Type == RuleLoitering {
		return 30 * time.Second
	}
	return time.Minute
}

// Crowd is how many at once make a crowd.
func (r AnalyticsRule) Crowd() int {
	if r.Count > 0 {
		return r.Count
	}
	return 5
}

// InArea reports whether x, y is in the rule's area; with none, it is.
func (r AnalyticsRule) InArea(x, y float64) bool {
	return len(r.Area) < 3 || Zone{Points: r.Area}.Contains(x, y)
}

// colourNames are the colours a rule can filter on, as the footage
// search names them.
var colourNames = []string{"black", "white", "grey", "red", "orange", "yellow", "green", "blue", "purple", "pink", "brown"}

func cleanTargets(ts []string) ([]string, error) {
	out := []string{}
	for _, t := range ts {
		t = strings.ToLower(strings.Join(strings.Fields(t), " "))
		if t == "" || len([]rune(t)) > 50 {
			return nil, fmt.Errorf("%w: a target is 1 to 50 characters", ErrBadAnalytics)
		}
		if !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	if len(out) > 20 {
		return nil, fmt.Errorf("%w: at most 20 targets", ErrBadAnalytics)
	}
	return out, nil
}

// Zone is an area of the picture, as a polygon with corners from 0,0
// (top left) to 1,1 (bottom right).
type Zone struct {
	Name   string       `json:"name"`
	Points [][2]float64 `json:"points"`
}

// ErrBadAnalytics is returned for invalid analytics settings.
var ErrBadAnalytics = errors.New("invalid analytics settings")

// Validate checks and tidies analytics settings.
func (a *Analytics) Validate() error {
	bad := func(msg string) error { return fmt.Errorf("%w: %s", ErrBadAnalytics, msg) }
	if a.Sensitivity == 0 {
		a.Sensitivity = 5
	}
	if a.Sensitivity < 1 || a.Sensitivity > 10 {
		return bad("sensitivity runs from 1 to 10")
	}
	if len(a.Zones) > 8 {
		return bad("at most 8 zones")
	}
	for i := range a.Zones {
		z := &a.Zones[i]
		z.Name = strings.Join(strings.Fields(z.Name), " ")
		if z.Name == "" {
			z.Name = fmt.Sprintf("Zone %d", i+1)
		}
		if len([]rune(z.Name)) > 50 {
			return bad("a zone name is at most 50 characters")
		}
		if len(z.Points) < 3 || len(z.Points) > 32 {
			return bad("a zone has 3 to 32 corners")
		}
		for _, p := range z.Points {
			if p[0] < 0 || p[0] > 1 || p[1] < 0 || p[1] > 1 {
				return bad("zone corners run from 0 to 1")
			}
		}
	}
	if a.Zones == nil {
		a.Zones = []Zone{}
	}
	var err error
	if a.Targets, err = cleanTargets(a.Targets); err != nil {
		return err
	}
	if len(a.Rules) > 16 {
		return bad("at most 16 analytics rules")
	}
	rules := make([]AnalyticsRule, 0, len(a.Rules))
	for i, r := range a.Rules {
		if err := r.clean(i); err != nil {
			return err
		}
		rules = append(rules, r)
	}
	a.Rules = rules
	return nil
}

func (r *AnalyticsRule) clean(i int) error {
	bad := func(format string, v ...any) error {
		return fmt.Errorf("%w: %s", ErrBadAnalytics, fmt.Sprintf(format, v...))
	}
	if !slices.Contains(RuleTypes, r.Type) {
		return bad("rule type is one of %s", strings.Join(RuleTypes, ", "))
	}
	r.Name = strings.Join(strings.Fields(r.Name), " ")
	if r.Name == "" {
		r.Name = fmt.Sprintf("Rule %d", i+1)
	}
	if len([]rune(r.Name)) > 50 {
		return bad("a rule name is at most 50 characters")
	}
	var err error
	if r.Targets, err = cleanTargets(r.Targets); err != nil {
		return err
	}
	in := func(p [2]float64) bool { return p[0] >= 0 && p[0] <= 1 && p[1] >= 0 && p[1] <= 1 }
	if r.Type == RuleLine {
		if !in(r.Line[0]) || !in(r.Line[1]) {
			return bad("line ends run from 0 to 1")
		}
		if r.Line[0] == r.Line[1] {
			return bad("%q needs a line with two different ends", r.Name)
		}
		switch r.Direction {
		case "":
			r.Direction = "both"
		case "both", "forward", "back":
		default:
			return bad("direction is both, forward or back")
		}
		r.Area = nil
	} else {
		r.Line, r.Direction = [2][2]float64{}, ""
	}
	if len(r.Area) > 0 && (len(r.Area) < 3 || len(r.Area) > 32) {
		return bad("an area has 3 to 32 corners")
	}
	for _, p := range r.Area {
		if !in(p) {
			return bad("area corners run from 0 to 1")
		}
	}
	if r.Area == nil {
		r.Area = [][2]float64{}
	}
	if r.Seconds < 0 || r.Seconds > 3600 {
		return bad("a wait is 0 to 3600 seconds")
	}
	if r.Count < 0 || r.Count > 500 {
		return bad("a crowd is 0 to 500")
	}
	r.Colour = strings.ToLower(strings.TrimSpace(r.Colour))
	if r.Colour != "" && !slices.Contains(colourNames, r.Colour) {
		return bad("colour is one of %s", strings.Join(colourNames, ", "))
	}
	return nil
}

// Wants reports whether a detection of this kind (person or vehicle, or
// "" for a site class) and class matches targets; none matches people,
// vehicles and site classes.
func Wants(targets []string, kind, class string, custom bool) bool {
	if len(targets) == 0 {
		return kind == "person" || kind == "vehicle" || custom
	}
	for _, t := range targets {
		switch {
		case custom && (t == "site" || strings.EqualFold(t, class)):
			return true
		case custom:
		case t == kind && kind != "":
			return true
		case kind == "vehicle" && strings.EqualFold(t, class):
			return true
		}
	}
	return false
}

// Contains reports whether the point x, y lies inside the zone.
func (z Zone) Contains(x, y float64) bool {
	in := false
	p := z.Points
	for i, j := 0, len(p)-1; i < len(p); j, i = i, i+1 {
		if (p[i][1] > y) != (p[j][1] > y) &&
			x < (p[j][0]-p[i][0])*(y-p[i][1])/(p[j][1]-p[i][1])+p[i][0] {
			in = !in
		}
	}
	return in
}
