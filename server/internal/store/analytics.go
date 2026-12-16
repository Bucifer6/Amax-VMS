package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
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
	// MotionSeconds is how long movement must last before it is a motion
	// event, 1 to 10 seconds. 0 keeps the old rule of 2 pictures in a row
	// (2 seconds at the default analytics interval).
	MotionSeconds int `json:"motion_seconds"`
	// DetectSensitivity runs from 1 (only clear people and vehicles) to
	// 10 (more finds, and more false ones); 0 keeps the detector's old
	// confidence floor, 0.45. See DetectFloor.
	DetectSensitivity int `json:"detect_sensitivity"`
	// Threshold is how much of the zones must change at once for motion,
	// 1 (a small part) to 10 (a large part), apart from how much each
	// spot must change (Sensitivity); 0 follows Sensitivity, as before.
	// See MotionArea.
	Threshold int `json:"threshold"`
	// Zones limit detection to these areas; none means the whole picture.
	Zones []Zone `json:"zones"`
	// IgnoreZones are areas to ignore: nothing in them counts as motion,
	// and a person or vehicle standing in one raises no event, even
	// inside a zone. A separate list, so code that doesn't know it drops
	// them rather than watching them.
	IgnoreZones []Zone `json:"ignore_zones"`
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

// DefaultDetectFloor is the lowest confidence a detection needs on a
// camera left at detection sensitivity 0, and at 5.
const DefaultDetectFloor = 0.45

// LowestDetectFloor is the lowest confidence any detection sensitivity
// asks for (10). The shared detector reports down to this, and each
// camera's floor is applied after detection.
const LowestDetectFloor = 0.30

// detectFloors are the floors for detection sensitivity 1 to 10: 0.70 at
// 1, 0.45 at 5, 0.30 at 10, in even steps either side of 5.
var detectFloors = [10]float64{0.70, 0.6375, 0.575, 0.5125, DefaultDetectFloor, 0.42, 0.39, 0.36, 0.33, LowestDetectFloor}

// DetectFloor is the lowest confidence a detection needs at a detection
// sensitivity (1 to 10); 0, or anything out of range, gives
// DefaultDetectFloor.
func DetectFloor(sensitivity int) float64 {
	if sensitivity < 1 || sensitivity > 10 {
		return DefaultDetectFloor
	}
	return detectFloors[sensitivity-1]
}

// Floor is the lowest confidence a detection needs on this camera.
func (a Analytics) Floor() float64 { return DetectFloor(a.DetectSensitivity) }

// MotionPixel is how much a spot of the picture must change, in grey
// levels of 255, to count as changed at a motion sensitivity (1 to 10;
// anything else is 5).
func MotionPixel(sensitivity int) float32 {
	if sensitivity < 1 || sensitivity > 10 {
		sensitivity = 5
	}
	return float32(45 - 3*sensitivity)
}

// MotionArea is the share of the watched picture that must change at
// once for motion: 0.15% a threshold step, from 0.15% (1) to 1.5% (10).
// Threshold 0 follows the sensitivity (1 to 10; anything else is 5) as
// threshold 11 - sensitivity, as before thresholds were set apart.
func MotionArea(sensitivity, threshold int) float64 {
	if threshold < 1 || threshold > 10 {
		if sensitivity < 1 || sensitivity > 10 {
			sensitivity = 5
		}
		threshold = 11 - sensitivity
	}
	return 0.0015 * float64(threshold)
}

// Watches reports whether x, y is watched: in a zone (or there are none)
// and in no area to ignore.
func Watches(zones, ignore []Zone, x, y float64) bool {
	in := len(zones) == 0
	for _, z := range zones {
		if z.Contains(x, y) {
			in = true
			break
		}
	}
	if !in {
		return false
	}
	for _, z := range ignore {
		if z.Contains(x, y) {
			return false
		}
	}
	return true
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
	// stays alone before it is left; 0 uses 30 (loitering) or 60. For
	// area intrusion it is how long each object must be in the area
	// first; 0 is at once.
	Seconds int `json:"seconds"`
	// Count is how many at once make a crowd; 0 uses 5. For area
	// intrusion it is how many objects must be in the area; 0 is 1.
	Count int `json:"count"`
	// Colour, when set, limits the rule to objects of that colour (a
	// vehicle's body, or a person's top or bottom), such as "red".
	Colour string `json:"colour"`
	// Off turns the rule off: it is kept but raises nothing.
	Off bool `json:"off"`
	// TimeoutSeconds ends the rule's event this long after it starts,
	// 10 to 86400 seconds; it starts again only once what it watches
	// for has stopped. 0 keeps the event on until then. Line crossing,
	// which raises a moment, ignores it.
	TimeoutSeconds int `json:"timeout_seconds"`
	// Sensitivity is the rule's own detection sensitivity, 1 to 10, as
	// Analytics.DetectSensitivity; 0 uses the camera's.
	Sensitivity int `json:"sensitivity"`
}

// MaxRuleTimeout is the longest a rule's timeout can be, in seconds.
const MaxRuleTimeout = 86400

// MinRuleTimeout is the shortest a rule's timeout can be, in seconds.
const MinRuleTimeout = 10

// Floor is the lowest confidence a detection needs for this rule, on a
// camera whose own floor is camera.
func (r AnalyticsRule) Floor(camera float64) float64 {
	if r.Sensitivity > 0 {
		return DetectFloor(r.Sensitivity)
	}
	return camera
}

// Timeout is how long the rule's event lasts at most; 0 until what it
// watches for stops.
func (r AnalyticsRule) Timeout() time.Duration {
	if r.Type == RuleLine {
		return 0
	}
	return time.Duration(r.TimeoutSeconds) * time.Second
}

// Objects is how many objects area intrusion needs in the area at once.
func (r AnalyticsRule) Objects() int { return max(r.Count, 1) }

// Dwell is how long each object must be in the area before area
// intrusion counts it; 0 is at once.
func (r AnalyticsRule) Dwell() time.Duration { return time.Duration(r.Seconds) * time.Second }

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

// PatchAnalytics reads the analytics a camera change sends, laid over the
// camera's stored ones: a field the request leaves out keeps its stored
// value, so a save from an older app, which doesn't know the fields added
// since, doesn't reset them. Fields are matched as JSON decoding matches
// them, without regard to case. It doesn't validate; the store does.
func PatchAnalytics(stored *Analytics, sent []byte) (*Analytics, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(sent, &fields); err != nil || fields == nil {
		return nil, ErrBadAnalytics
	}
	merged := map[string]json.RawMessage{}
	if stored != nil {
		b, err := json.Marshal(stored)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(b, &merged); err != nil {
			return nil, err
		}
	}
	for k, v := range fields {
		for old := range merged {
			if strings.EqualFold(old, k) {
				delete(merged, old)
			}
		}
		if strings.EqualFold(k, "rules") && stored != nil {
			v = patchRules(stored.Rules, v)
		}
		merged[k] = v
	}
	b, err := json.Marshal(merged)
	if err != nil {
		return nil, err
	}
	out := &Analytics{}
	if err := json.Unmarshal(b, out); err != nil {
		return nil, ErrBadAnalytics
	}
	return out, nil
}

// patchRules lays each rule sent over the stored rule it stands for, as
// PatchAnalytics does for the analytics: so an older app, which doesn't
// send a rule's off switch, timeout or sensitivity, can't reset them. A
// sent rule stands for the stored rule of the same type, name and
// drawing (the same area, or the same line and direction), or, when
// renamed, the one of the same type, place and drawing whose name no
// sent rule has. A rule with neither is new, and gets the defaults: so a
// rule removed and another added in its place in an older app is not
// switched off by the one removed, even with the same name, as both apps
// name a new rule after its type. For the same reason a rule whose
// drawing an older app changed gets the defaults too: from the request
// alone it can't be told from a rule added in place of one removed, and
// a rule wrongly on raises events the admin sees, where one wrongly off
// raises nothing. A drawing an older app gives a new rule as it is (no
// area, or its first line) doesn't count for a renamed rule. What can't
// be read is left as sent, for decoding to refuse.
func patchRules(stored []AnalyticsRule, sent json.RawMessage) json.RawMessage {
	var rules []map[string]json.RawMessage
	if len(stored) == 0 || json.Unmarshal(sent, &rules) != nil {
		return sent
	}
	text := func(m map[string]json.RawMessage, key string) string {
		for k, v := range m {
			if strings.EqualFold(k, key) {
				var s string
				if json.Unmarshal(v, &s) == nil {
					return strings.Join(strings.Fields(s), " ")
				}
			}
		}
		return ""
	}
	names := map[string]bool{}
	for _, r := range rules {
		names[strings.ToLower(text(r, "name"))] = true
	}
	used := make([]bool, len(stored))
	match := make([]int, len(rules))
	for i, r := range rules {
		match[i] = -1
		name, typ := text(r, "name"), text(r, "type")
		for j, o := range stored {
			if !used[j] && name != "" && o.Type == typ && strings.EqualFold(o.Name, name) && drawnAs(o, r) {
				used[j], match[i] = true, j
				break
			}
		}
	}
	for i, r := range rules {
		if match[i] < 0 && i < len(stored) && !used[i] && stored[i].Type == text(r, "type") && !names[strings.ToLower(stored[i].Name)] && sameDrawing(stored[i], r) {
			used[i], match[i] = true, i
		}
	}
	for i, r := range rules {
		if match[i] < 0 || r == nil {
			continue
		}
		b, err := json.Marshal(stored[match[i]])
		if err != nil {
			return sent
		}
		var old map[string]json.RawMessage
		if json.Unmarshal(b, &old) != nil {
			return sent
		}
		for k, v := range old {
			if !hasKey(r, k) {
				r[k] = v
			}
		}
	}
	out, err := json.Marshal(rules)
	if err != nil {
		return sent
	}
	return out
}

// appLine is the line an older app gives a new line crossing rule.
var appLine = [2][2]float64{{0.2, 0.6}, {0.8, 0.6}}

// sameDrawing reports whether a rule sent stands where the stored rule
// does: the same area, or the same line and direction. A drawing an
// older app gives a new rule as it is (no area, or its first line, both
// ways) is not the stored rule's, as a new rule could have it too.
func sameDrawing(o AnalyticsRule, sent map[string]json.RawMessage) bool {
	if !drawnAs(o, sent) {
		return false
	}
	if o.Type == RuleLine {
		return !(nearPoint(o.Line[0], appLine[0]) && nearPoint(o.Line[1], appLine[1]) && lineDirection(o.Direction) == "both")
	}
	return len(o.Area) > 0
}

// drawnAs reports whether a rule sent has the stored rule's drawing: its
// line and direction for line crossing, else its area (none for the
// whole picture), whatever it is.
func drawnAs(o AnalyticsRule, sent map[string]json.RawMessage) bool {
	var r AnalyticsRule
	b, err := json.Marshal(sent)
	if err != nil || json.Unmarshal(b, &r) != nil {
		return false
	}
	if o.Type == RuleLine {
		return lineDirection(r.Direction) == lineDirection(o.Direction) && nearPoint(r.Line[0], o.Line[0]) && nearPoint(r.Line[1], o.Line[1])
	}
	if len(r.Area) != len(o.Area) {
		return false
	}
	for k := range o.Area {
		if !nearPoint(r.Area[k], o.Area[k]) {
			return false
		}
	}
	return true
}

func nearPoint(a, b [2]float64) bool {
	return math.Abs(a[0]-b[0]) < 1e-6 && math.Abs(a[1]-b[1]) < 1e-6
}

// lineDirection is a line's direction, "both" when none is set.
func lineDirection(d string) string {
	if d == "" {
		return "both"
	}
	return d
}

// hasKey reports whether m has key, matched as JSON decoding matches it,
// without regard to case.
func hasKey(m map[string]json.RawMessage, key string) bool {
	for k := range m {
		if strings.EqualFold(k, key) {
			return true
		}
	}
	return false
}

// Validate checks and tidies analytics settings.
func (a *Analytics) Validate() error {
	bad := func(msg string) error { return fmt.Errorf("%w: %s", ErrBadAnalytics, msg) }
	if a.Sensitivity == 0 {
		a.Sensitivity = 5
	}
	if a.Sensitivity < 1 || a.Sensitivity > 10 {
		return bad("sensitivity runs from 1 to 10")
	}
	if a.MotionSeconds < 0 || a.MotionSeconds > 10 {
		return bad("motion_seconds runs from 1 to 10 (0 for the default)")
	}
	if a.DetectSensitivity < 0 || a.DetectSensitivity > 10 {
		return bad("detect_sensitivity runs from 1 to 10 (0 for the default)")
	}
	if a.Threshold < 0 || a.Threshold > 10 {
		return bad("threshold runs from 1 to 10 (0 to follow sensitivity)")
	}
	if len(a.Zones) > 8 {
		return bad("at most 8 zones")
	}
	if len(a.IgnoreZones) > 8 {
		return bad("at most 8 areas to ignore")
	}
	for _, list := range []struct {
		zones []Zone
		name  string
	}{{a.Zones, "Zone %d"}, {a.IgnoreZones, "Ignored %d"}} {
		for i := range list.zones {
			z := &list.zones[i]
			z.Name = strings.Join(strings.Fields(z.Name), " ")
			if z.Name == "" {
				z.Name = fmt.Sprintf(list.name, i+1)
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
	}
	if a.Zones == nil {
		a.Zones = []Zone{}
	}
	if a.IgnoreZones == nil {
		a.IgnoreZones = []Zone{}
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
		return bad("a count is 0 to 500")
	}
	if r.TimeoutSeconds != 0 && (r.TimeoutSeconds < MinRuleTimeout || r.TimeoutSeconds > MaxRuleTimeout) {
		return bad("timeout_seconds is %d to %d (0 for when it stops)", MinRuleTimeout, MaxRuleTimeout)
	}
	if r.Sensitivity < 0 || r.Sensitivity > 10 {
		return bad("a rule's sensitivity runs from 1 to 10 (0 for the camera's)")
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
