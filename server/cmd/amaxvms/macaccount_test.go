package main

import (
	"reflect"
	"strconv"
	"testing"
)

// dscl lists a name and a number on each line; anything else is skipped.
func TestDsclIDs(t *testing.T) {
	out := "_amavisd                 83\n_analyticsd              263\nroot                     0\nnobody                   -2\n\nbroken line here\n"
	want := map[string]int{"_amavisd": 83, "_analyticsd": 263, "root": 0, "nobody": -2}
	if got := dsclIDs(out); !reflect.DeepEqual(got, want) {
		t.Fatalf("dsclIDs = %v, want %v", got, want)
	}
}

// The service's account takes a hidden system number that neither an
// account nor a group has, so its group can have the same number.
func TestFreeSystemID(t *testing.T) {
	cases := []struct {
		name    string
		users   map[string]int
		groups  map[string]int
		want    int
		wantErr bool
	}{
		{"nothing taken", nil, nil, 300, false},
		{"an account has the first", map[string]int{"_a": 300}, nil, 301, false},
		{"a group has the next", map[string]int{"_a": 300}, map[string]int{"_g": 301}, 302, false},
		{"low numbers are left to macOS", map[string]int{"_oahd": 241, "ann": 501}, nil, 300, false},
		{"all taken", allSystemIDs(), nil, 0, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := freeSystemID(tc.users, tc.groups)
			if (err != nil) != tc.wantErr || got != tc.want {
				t.Fatalf("freeSystemID = %d, %v; want %d, error %v", got, err, tc.want, tc.wantErr)
			}
		})
	}
}

func allSystemIDs() map[string]int {
	m := map[string]int{}
	for n := systemIDFirst; n <= systemIDLast; n++ {
		m["_u"+strconv.Itoa(n)] = n
	}
	return m
}
