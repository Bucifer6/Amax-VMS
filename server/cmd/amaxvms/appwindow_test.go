package main

import (
	"os"
	"os/exec"
	"testing"
	"time"
)

// TestStandInBrowser is not a test of its own: the window tests run the
// test binary as a stand-in browser, which then acts as asked here.
func TestStandInBrowser(t *testing.T) {
	switch os.Getenv("AMAX_STAND_IN_BROWSER") {
	case "":
		return
	case "fails":
		os.Exit(1)
	case "hands-over":
		os.Exit(0)
	case "stays":
		time.Sleep(time.Second)
		os.Exit(0)
	}
}

// A browser that fails at once, as Chrome does when sudo runs it as root,
// must not count as an open window, or the tool never tries the default
// browser and nothing appears.
func TestWindowThatFailsAtOnceIsNotOpen(t *testing.T) {
	cases := []struct {
		name    string
		browser string
		want    bool
	}{
		{"a browser that fails at once", "fails", false},
		{"a browser that hands the link to an open window", "hands-over", true},
		{"a browser that keeps running", "stays", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := exec.Command(os.Args[0], "-test.run=^TestStandInBrowser$")
			c.Env = append(os.Environ(), "AMAX_STAND_IN_BROWSER="+tc.browser)
			if got := windowStarted(c, 300*time.Millisecond); got != tc.want {
				t.Fatalf("windowStarted = %v, want %v", got, tc.want)
			}
		})
	}
	if windowStarted(exec.Command("/no/such/browser"), time.Second) {
		t.Fatal("a browser that can't start counted as an open window")
	}
}
