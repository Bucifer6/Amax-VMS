package analytics

import (
	"context"
	"image"
	"log/slog"
	"slices"

	"github.com/Bucifer6/amax-vms/server/internal/onvif"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// objectKinds are the kinds the server's detection reports.
var objectKinds = []string{onvif.AlarmPerson, onvif.AlarmVehicle}

// objects keeps whether a person or vehicle is in view, from detections
// in the zones, starting at once and ending after a few empty frames.
type objects struct {
	det   Detector
	zones []store.Zone
	// ignore are the areas to ignore, even inside a zone.
	ignore []store.Zone
	// targets are what raises alarms; see store.Analytics.Targets.
	targets []string
	on      map[string]bool
	misses  map[string]int
	// custom are the kinds a site model has raised, in the order seen.
	custom []string
	// Hold is how many frames without a kind end it; default 3.
	hold   int
	failed bool
	// floor is the lowest confidence that counts on this camera; see
	// store.Analytics.Floor. rulesFloor is the lowest the camera's rules
	// ask for; see RulesFloor.
	floor, rulesFloor float64
	// focus, when set, is where something moves in the next picture fed,
	// for a closer look there; see detectCloser.
	focus *[4]float64
}

type change struct {
	kind   string
	active bool
}

func newObjects(a *store.Analytics, det Detector) *objects {
	if det == nil || !a.Objects {
		return nil
	}
	return &objects{det: det, zones: a.Zones, ignore: a.IgnoreZones, targets: a.Targets, on: map[string]bool{}, misses: map[string]int{}, hold: 3, floor: a.Floor(), rulesFloor: RulesFloor(a)}
}

func (o *objects) active() []string {
	if o == nil {
		return nil
	}
	var out []string
	for _, k := range o.kinds() {
		if o.on[k] {
			out = append(out, k)
		}
	}
	return out
}

func (o *objects) kinds() []string {
	return append(slices.Clip(objectKinds), o.custom...)
}

func (o *objects) anyActive() bool { return len(o.active()) > 0 }

// inZones reports whether a box's bottom middle, where an object stands,
// is in a zone (with no zones, everywhere counts) and in no area to
// ignore.
func (o *objects) inZones(box [4]float64) bool {
	return store.Watches(o.zones, o.ignore, (box[0]+box[2])/2, box[3])
}

// feed looks for objects in a picture and returns the alarm changes,
// everything the detector found that is sure enough for this camera, and
// everything sure enough for any of its rules (each rule then keeps what
// is sure enough for it).
func (o *objects) feed(ctx context.Context, img image.Image, log *slog.Logger, cam int64) ([]change, []Detection, []Detection) {
	found, err := detectCloser(ctx, o.det, img, o.focus)
	if err != nil {
		if !o.failed {
			log.Warn("analytics: object detection failed", "camera", cam, "err", err)
			o.failed = true
		}
		return nil, nil, nil
	}
	o.failed = false
	forRules := AboveFloor(found, min(o.floor, o.rulesFloor))
	found = AboveFloor(forRules, o.floor)
	seen := map[string]bool{}
	for _, d := range found {
		kind := d.Kind
		if d.Custom {
			// What a site model finds raises alarms of its own kind.
			kind = d.Class
			if !slices.Contains(o.custom, kind) && !slices.Contains(objectKinds, kind) {
				o.custom = append(o.custom, kind)
			}
		}
		if slices.Contains(o.kinds(), kind) && store.Wants(o.targets, d.Kind, d.Class, d.Custom) && o.inZones(d.Box) {
			seen[kind] = true
		}
	}
	var out []change
	for _, k := range o.kinds() {
		switch {
		case seen[k]:
			o.misses[k] = 0
			if !o.on[k] {
				o.on[k] = true
				out = append(out, change{k, true})
			}
		case o.on[k]:
			if o.misses[k]++; o.misses[k] >= o.hold {
				o.on[k] = false
				out = append(out, change{k, false})
			}
		}
	}
	return out, found, forRules
}

// AboveFloor keeps the detections at or above floor, in order. The
// shared detector reports down to store.LowestDetectFloor so that each
// camera can ask for its own floor.
func AboveFloor(dets []Detection, floor float64) []Detection {
	out := dets[:0:0]
	for _, d := range dets {
		if d.Score >= floor {
			out = append(out, d)
		}
	}
	return out
}
