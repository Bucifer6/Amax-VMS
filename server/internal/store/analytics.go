package store

import (
	"errors"
	"fmt"
	"strings"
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
	return nil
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
