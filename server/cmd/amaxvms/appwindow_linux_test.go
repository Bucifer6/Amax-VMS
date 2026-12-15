package main

import (
	"errors"
	"os/user"
	"reflect"
	"testing"
)

// Under sudo the window must run as the person who ran sudo, as Chrome
// and Edge won't run as root; without sudo nothing changes.
func TestWindowRunsAsTheSudoUser(t *testing.T) {
	ann := &user.User{Uid: "1000", Gid: "1000", Username: "ann", HomeDir: "/home/ann"}
	lookup := func(uid string) (*user.User, error) {
		if uid == "1000" {
			return ann, nil
		}
		return nil, errors.New("no such user")
	}
	cases := []struct {
		name string
		env  map[string]string
		euid int
		want bool
	}{
		{"sudo from a desktop user", map[string]string{"SUDO_UID": "1000", "SUDO_GID": "1000"}, 0, true},
		{"root without sudo", nil, 0, false},
		{"sudo from root", map[string]string{"SUDO_UID": "0", "SUDO_GID": "0"}, 0, false},
		{"an ordinary user", map[string]string{"SUDO_UID": "1000", "SUDO_GID": "1000"}, 1000, false},
		{"an account that can't be found", map[string]string{"SUDO_UID": "1001", "SUDO_GID": "1001"}, 0, false},
		{"a damaged SUDO_UID", map[string]string{"SUDO_UID": "ann", "SUDO_GID": "1000"}, 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			u, ok := sudoUser(func(k string) string { return tc.env[k] }, tc.euid, lookup)
			if ok != tc.want {
				t.Fatalf("sudoUser ok = %v, want %v", ok, tc.want)
			}
			if ok && (u.uid != 1000 || u.gid != 1000 || u.home != "/home/ann" || u.name != "ann") {
				t.Fatalf("sudoUser = %+v", u)
			}
		})
	}
}

// The browser gets the person's home, name and runtime folder, keeps the
// display sudo passed on, and loses root's own folders.
func TestWindowEnvironmentIsTheDesktopUsers(t *testing.T) {
	base := []string{"HOME=/root", "USER=root", "LOGNAME=root", "DISPLAY=:0", "XAUTHORITY=/home/ann/.Xauthority", "XDG_CACHE_HOME=/root/.cache", "PATH=/usr/bin"}
	u := desktopUser{name: "ann", uid: 1000, gid: 1000, home: "/home/ann", runtimeDir: "/run/user/1000"}
	got := desktopEnv(base, u)
	want := []string{"DISPLAY=:0", "XAUTHORITY=/home/ann/.Xauthority", "PATH=/usr/bin", "HOME=/home/ann", "USER=ann", "LOGNAME=ann", "XDG_RUNTIME_DIR=/run/user/1000"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("desktopEnv =\n%q\nwant\n%q", got, want)
	}
	u.runtimeDir = ""
	for _, kv := range desktopEnv(base, u) {
		if kv == "XDG_RUNTIME_DIR=" {
			t.Fatal("an empty runtime folder was set")
		}
	}
}
