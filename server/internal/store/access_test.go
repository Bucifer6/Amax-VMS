package store

import (
	"context"
	"testing"
)

func TestCameraAccessAllows(t *testing.T) {
	a := &CameraAccess{Cameras: []int64{7}, Groups: []string{"Site A"}}
	for _, c := range []struct {
		cam  Camera
		want bool
	}{
		{Camera{ID: 1, Group: "Site A"}, true},
		{Camera{ID: 2, Group: "Site A/Car park"}, true},
		{Camera{ID: 3, Group: "Site AB"}, false},
		{Camera{ID: 4, Group: ""}, false},
		{Camera{ID: 7, Group: "Site B"}, true},
	} {
		if got := a.Allows(c.cam); got != c.want {
			t.Errorf("%+v: %v", c.cam, got)
		}
	}
	var all *CameraAccess
	if !all.Allows(Camera{ID: 9}) {
		t.Error("nil access should allow every camera")
	}
	if d := decodeAccess("{broken"); d == nil || d.Allows(Camera{ID: 1}) {
		t.Error("a damaged list must allow nothing")
	}
}

func TestUserCameraAccess(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	u, err := s.AddUser(ctx, "guard", "long password 1", RoleViewer)
	if err != nil {
		t.Fatal(err)
	}
	if u.Access != nil {
		t.Fatal("new users see every camera")
	}
	u, err = s.UpdateUser(ctx, u.ID, UserUpdate{SetAccess: true, Access: &CameraAccess{Cameras: []int64{3, 1, 3}, Groups: []string{"B ", "A"}}})
	if err != nil {
		t.Fatal(err)
	}
	got, _ := s.UserByID(ctx, u.ID)
	if got.Access == nil || len(got.Access.Cameras) != 2 || got.Access.Cameras[0] != 1 || got.Access.Groups[0] != "A" || got.Access.Groups[1] != "B" {
		t.Errorf("saved access = %+v", got.Access)
	}
	if _, err := s.UpdateUser(ctx, u.ID, UserUpdate{SetAccess: true, Access: &CameraAccess{Groups: []string{""}}}); err != ErrBadAccess {
		t.Errorf("empty group: %v", err)
	}
	if u, _ = s.UpdateUser(ctx, u.ID, UserUpdate{SetAccess: true}); u.Access != nil {
		t.Error("clearing should give every camera")
	}
}
