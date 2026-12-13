package main

import (
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// desktopUser is the person who started the tool with sudo, whose
// desktop the Admin Tool window opens on.
type desktopUser struct {
	name       string
	uid, gid   uint32
	groups     []uint32
	home       string
	runtimeDir string // their /run/user folder, or "" when there is none
}

// runAsDesktopUser makes the window's browser run as the person who
// started the tool with sudo, not as root: Chrome and Edge refuse to run
// as root, and a browser should not have root's power anyway. It returns
// the cache folder for the window's profile in that person's home, or ""
// when the tool was not started with sudo.
func runAsDesktopUser(c *exec.Cmd) string {
	u, ok := sudoUser(os.Getenv, os.Geteuid(), user.LookupId)
	if !ok {
		return ""
	}
	if st, err := os.Stat(u.runtimeDir); err != nil || !st.IsDir() {
		u.runtimeDir = ""
	}
	c.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: u.uid, Gid: u.gid, Groups: u.groups}}
	c.Env = desktopEnv(os.Environ(), u)
	return filepath.Join(u.home, ".cache")
}

// sudoUser finds who started the tool with sudo, from the SUDO_UID and
// SUDO_GID that sudo sets. It reports false when the tool runs as root
// without sudo, as an ordinary user, or the account can't be found.
func sudoUser(getenv func(string) string, euid int, lookup func(string) (*user.User, error)) (desktopUser, bool) {
	uidText, gidText := getenv("SUDO_UID"), getenv("SUDO_GID")
	if euid != 0 || uidText == "" || gidText == "" {
		return desktopUser{}, false
	}
	uid, err1 := strconv.ParseUint(uidText, 10, 32)
	gid, err2 := strconv.ParseUint(gidText, 10, 32)
	if err1 != nil || err2 != nil || uid == 0 {
		return desktopUser{}, false
	}
	acct, err := lookup(uidText)
	if err != nil || acct.HomeDir == "" {
		return desktopUser{}, false
	}
	u := desktopUser{
		name:       acct.Username,
		uid:        uint32(uid),
		gid:        uint32(gid),
		home:       acct.HomeDir,
		runtimeDir: "/run/user/" + uidText,
	}
	if ids, err := acct.GroupIds(); err == nil {
		for _, id := range ids {
			if g, err := strconv.ParseUint(id, 10, 32); err == nil {
				u.groups = append(u.groups, uint32(g))
			}
		}
	}
	return u, true
}

// desktopEnv is the tool's environment as the person's desktop would have
// it: their home and name, and their runtime folder, which sudo leaves
// out and which Wayland and the session bus live in. The display settings
// sudo kept stay as they are.
func desktopEnv(base []string, u desktopUser) []string {
	set := map[string]string{"HOME": u.home, "USER": u.name, "LOGNAME": u.name}
	if u.runtimeDir != "" {
		set["XDG_RUNTIME_DIR"] = u.runtimeDir
	}
	env := make([]string, 0, len(base)+len(set))
	for _, kv := range base {
		k, _, _ := strings.Cut(kv, "=")
		if _, ok := set[k]; ok {
			continue
		}
		// Root's own folders would put the browser's files where the
		// person can't write.
		if k == "XDG_CACHE_HOME" || k == "XDG_CONFIG_HOME" || k == "XDG_DATA_HOME" {
			continue
		}
		env = append(env, kv)
	}
	for _, k := range []string{"HOME", "USER", "LOGNAME", "XDG_RUNTIME_DIR"} {
		if v, ok := set[k]; ok {
			env = append(env, k+"="+v)
		}
	}
	return env
}
