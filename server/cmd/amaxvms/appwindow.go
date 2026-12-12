package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// openAppWindow opens url in a window of its own, without tabs or an
// address bar, using the Edge or Chrome on the computer in app mode (Edge
// comes with Windows 10 and 11). It has its own browser profile, so it
// opens as a separate window and not as a tab of the user's browser. It
// reports false when no such browser was found, and the caller opens the
// default browser instead.
func openAppWindow(url string) bool {
	exe := appBrowser()
	if exe == "" {
		return false
	}
	profile := filepath.Join(appWindowProfileBase(), "Amax VMS", "Admin Tool window")
	_ = os.MkdirAll(profile, 0o700)
	c := exec.Command(exe,
		"--app="+url,
		"--user-data-dir="+profile,
		"--window-size=1360,920",
		"--no-first-run",
		"--no-default-browser-check",
		// The tool runs as an administrator on Windows; keep the window
		// with it rather than reopening it as the signed-in user.
		"--do-not-de-elevate",
	)
	if err := c.Start(); err != nil {
		return false
	}
	go c.Wait()
	return true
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
