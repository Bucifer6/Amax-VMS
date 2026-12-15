package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"
)

// windowGrace is how long the window's browser must keep running, or end
// cleanly, before the tool counts the window as open. A browser that can't
// start (one with a missing library, or Chrome refusing to run as root)
// fails within this time, and the tool tries the default browser instead.
var windowGrace = 2 * time.Second

// openAppWindow opens url in a window of its own, without tabs or an
// address bar, using the Edge or Chrome on the computer in app mode (Edge
// comes with Windows 10 and 11). It has its own browser profile, so it
// opens as a separate window and not as a tab of the user's browser. When
// the tool was started with sudo, the window runs as the person who ran
// sudo, as Chrome and Edge won't run as root. It reports false when no such
// browser was found or it failed at once, and the caller opens the default
// browser instead.
func openAppWindow(url string) bool {
	exe := appBrowser()
	if exe == "" {
		return false
	}
	c := exec.Command(exe)
	base := runAsDesktopUser(c)
	if base == "" {
		base = appWindowProfileBase()
	}
	// The browser makes the profile folder itself, so under sudo it
	// belongs to the person and not to root.
	profile := filepath.Join(base, "Amax VMS", "Admin Tool window")
	c.Args = append(c.Args,
		"--app="+url,
		"--user-data-dir="+profile,
		"--window-size=1360,920",
		"--no-first-run",
		"--no-default-browser-check",
		// The tool runs as an administrator on Windows; keep the window
		// with it rather than reopening it as the signed-in user.
		"--do-not-de-elevate",
	)
	return windowStarted(c, windowGrace)
}

// windowStarted starts the window's browser and reports whether it opened:
// it is still running after grace, or it ended cleanly in that time, as
// Chrome does when it hands the link to a window that is already open. A
// browser that fails in that time reports false.
func windowStarted(c *exec.Cmd, grace time.Duration) bool {
	if err := c.Start(); err != nil {
		return false
	}
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	select {
	case err := <-done:
		return err == nil
	case <-time.After(grace):
		return true
	}
}

func appWindowProfileBase() string {
	if d, err := os.UserCacheDir(); err == nil {
		return d
	}
	return os.TempDir()
}

// appBrowser finds Edge or Chrome, or "" when neither is installed.
func appBrowser() string {
	var candidates []string
	switch runtime.GOOS {
	case "windows":
		for _, env := range []string{"ProgramFiles(x86)", "ProgramFiles", "LocalAppData"} {
			base := os.Getenv(env)
			if base == "" {
				continue
			}
			candidates = append(candidates,
				filepath.Join(base, "Microsoft", "Edge", "Application", "msedge.exe"),
				filepath.Join(base, "Google", "Chrome", "Application", "chrome.exe"))
		}
	case "darwin":
		candidates = []string{
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
		}
	default:
		for _, name := range []string{"microsoft-edge", "google-chrome", "google-chrome-stable", "chromium", "chromium-browser"} {
			if p, err := exec.LookPath(name); err == nil {
				candidates = append(candidates, p)
			}
		}
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	return ""
}
