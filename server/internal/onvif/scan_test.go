package onvif

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestExpandRange(t *testing.T) {
	for in, want := range map[string][]string{
		"192.168.1.20":        {"192.168.1.20"},
		"192.168.1.10-12":     {"192.168.1.10", "192.168.1.11", "192.168.1.12"},
		"10.0.0.254-10.0.1.1": {"10.0.0.254", "10.0.0.255", "10.0.1.0", "10.0.1.1"},
		"192.168.5.0/30":      {"192.168.5.1", "192.168.5.2"},
		" 172.16.0.9/32 ":     {"172.16.0.9"},
		// The forms people type.
		"192.168.100.50/24 - 192.168.100.52/24": {"192.168.100.50", "192.168.100.51", "192.168.100.52"},
		"192.168.100.50 - 52":                   {"192.168.100.50", "192.168.100.51", "192.168.100.52"},
		"192.168.100.50 to 192.168.100.51":      {"192.168.100.50", "192.168.100.51"},
		"192.168.100.50–192.168.100.51":         {"192.168.100.50", "192.168.100.51"},
		"192.168.100.50..51":                    {"192.168.100.50", "192.168.100.51"},
		"10.0.0.5, 10.0.0.3 10.0.0.4-5":         {"10.0.0.3", "10.0.0.4", "10.0.0.5"},
	} {
		got, err := ExpandRange(in)
		if err != nil || strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("%q: %v %v, want %v", in, got, err, want)
		}
	}
	if got, err := ExpandRange("10.0.0.0/24"); err != nil || len(got) != 254 {
		t.Errorf("/24: %d %v", len(got), err)
	}
	for _, in := range []string{"10.0.0.*", "10.0.0.x", "10.0.0", "10.0.0.7/24", "10.0.0.1 - 10.0.0.254"} {
		if got, err := ExpandRange(in); err != nil || len(got) != 254 || got[0] != "10.0.0.1" {
			t.Errorf("%q: %d %v", in, len(got), err)
		}
	}
	for _, in := range []string{"", "cam.local", "10.0.0.0/16", "10.0.0.9-3", "::1", "10.0.0.1-300"} {
		if _, err := ExpandRange(in); err == nil {
			t.Errorf("%q: no error", in)
		}
	}
}

func TestScanFindsHTTPDevices(t *testing.T) {
	cam := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`<s:Envelope><s:Body><tds:GetSystemDateAndTimeResponse/></s:Body></s:Envelope>`))
	}))
	defer cam.Close()
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("<html>router</html>"))
	}))
	defer other.Close()
	urls := map[string]string{"127.0.0.1": cam.URL, "127.0.0.2": other.URL}
	found, err := scan(context.Background(), []string{"127.0.0.1", "127.0.0.2", "127.0.0.3"}, 300*time.Millisecond, 1,
		func(h string) string {
			if u, ok := urls[h]; ok {
				return u + "/onvif/device_service"
			}
			return "http://127.0.0.1:1/onvif/device_service"
		})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || found[0].XAddrs[0] != cam.URL+"/onvif/device_service" {
		t.Fatalf("found %+v", found)
	}
}

// The whole IPv4 space as a span used to wrap the address count to 0
// and slip past MaxScan, so the server filled memory with 2^32
// addresses (finding INPUT-3).
func TestExpandRangeRefusesHugeSpans(t *testing.T) {
	try := func(in string) ([]string, error) {
		type result struct {
			hosts []string
			err   error
		}
		done := make(chan result, 1)
		go func() {
			h, err := ExpandRange(in)
			done <- result{h, err}
		}()
		select {
		case r := <-done:
			return r.hosts, r.err
		case <-time.After(5 * time.Second):
			t.Fatalf("%q: still expanding after 5 s", in)
			return nil, nil
		}
	}
	for _, in := range []string{
		"0.0.0.0-255.255.255.255",
		"0.0.0.0 - 255.255.255.255",
		"0.0.0.0 to 255.255.255.255",
		"0.0.0.0..255.255.255.255",
		"0.0.0.0/24-255.255.255.255/24",
		"0.0.0.1-255.255.255.255",
		"0.0.0.0-255.255.255.254",
		"10.0.0.0-10.0.4.0",                 // MaxScan + 1
		"10.0.0.1, 0.0.0.0-255.255.255.255", // after another part
		"0.0.0.0-255.255.255.255, 10.0.0.1",
		"10.0.0.0-10.0.3.255 10.0.4.0", // MaxScan + 1 over two parts
		"255.255.255.255-0.0.0.0",      // reversed
		"10.0.0.9-10.0.0.3",
		"::-ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff", // IPv6 is not taken
		"::ffff:0.0.0.0-::ffff:255.255.255.255",
		"::/0",
	} {
		if h, err := try(in); err == nil {
			t.Errorf("%q: %d addresses, no error", in, len(h))
		}
	}
	// The edges that fit are still taken.
	for in, want := range map[string]int{
		"10.0.0.0-10.0.3.255":             MaxScan,
		"255.255.255.255":                 1,
		"255.255.252.0-255.255.255.255":   MaxScan,
		"0.0.0.0-0.0.3.255":               MaxScan,
		"255.255.255.254-255.255.255.255": 2,
	} {
		if h, err := try(in); err != nil || len(h) != want {
			t.Errorf("%q: %d addresses, %v; want %d", in, len(h), err, want)
		}
	}
}
