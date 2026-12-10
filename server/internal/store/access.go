package store

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

// CameraAccess limits a user to some cameras: the ones listed by id and
// every camera in the listed groups (a group includes its subgroups, so
// "Head office" covers "Head office/Car park"). A nil *CameraAccess means
// all cameras. Admins always see every camera.
type CameraAccess struct {
	Cameras []int64  `json:"cameras"`
	Groups  []string `json:"groups"`
}

// ErrBadAccess means a camera access list had a bad camera id or group.
var ErrBadAccess = errors.New("camera access lists camera ids (above 0) and groups")

// maxAccessItems bounds an access list.
const maxAccessItems = 1000

// Allows reports whether the user may see camera c.
func (a *CameraAccess) Allows(c Camera) bool {
	if a == nil {
		return true
	}
	if slices.Contains(a.Cameras, c.ID) {
		return true
	}
	for _, g := range a.Groups {
		if c.Group == g || strings.HasPrefix(c.Group, g+"/") {
			return true
		}
	}
	return false
}

// clean checks an access list and puts it in a fixed form: groups cleaned,
// both lists sorted with repeats removed.
func (a *CameraAccess) clean() error {
	if len(a.Cameras)+len(a.Groups) > maxAccessItems {
		return ErrBadAccess
	}
	for _, id := range a.Cameras {
		if id <= 0 {
			return ErrBadAccess
		}
	}
	groups := make([]string, 0, len(a.Groups))
	for _, g := range a.Groups {
		c, err := CleanGroup(g)
		if err != nil || c == "" {
			return ErrBadAccess
		}
		groups = append(groups, c)
	}
	slices.Sort(a.Cameras)
	a.Cameras = slices.Compact(a.Cameras)
	if a.Cameras == nil {
		a.Cameras = []int64{}
	}
	slices.Sort(groups)
	a.Groups = slices.Compact(groups)
	return nil
}

// encodeAccess stores nil (all cameras) as an empty string.
func encodeAccess(a *CameraAccess) (string, error) {
	if a == nil {
		return "", nil
	}
	b, err := json.Marshal(a)
	return string(b), err
}

// decodeAccess reads what encodeAccess wrote. A value that can't be read
// gives an empty list, so a damaged row shows no cameras rather than all.
func decodeAccess(s string) *CameraAccess {
	if s == "" {
		return nil
	}
	a := &CameraAccess{}
	if err := json.Unmarshal([]byte(s), a); err != nil {
		return &CameraAccess{Cameras: []int64{}, Groups: []string{}}
	}
	if a.Cameras == nil {
		a.Cameras = []int64{}
	}
	if a.Groups == nil {
		a.Groups = []string{}
	}
	return a
}

// Restriction is a list of camera ids for filtering alarm and bookmark
// lists. A nil Restriction lets every camera through; an empty one none.
type Restriction []int64

func (r Restriction) sqlArgs() (int, string) {
	if r == nil {
		return 0, "[]"
	}
	b, _ := json.Marshal([]int64(r))
	return 1, string(b)
}
