package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/timesync"
)

// Camera clocks: each simulated camera starts a little out (camera 1 well
// fast, camera 2 slow) and the odd ones drift half a second a minute, like
// cheap camera clocks do. Setting the time by ONVIF, or pointing a camera
// at an NTP server, puts it right, as on a real camera.

var ntpPort = flag.Int("ntp-port", 123, "UDP port cameras ask their NTP server on (real cameras use 123)")

type simClock struct {
	mu     sync.Mutex
	n      int
	offset time.Duration // camera minus real time, at base
	base   time.Time
	rate   float64 // seconds gained per second
	ntp    bool
	server string
	tz     string
	dst    bool
}

var (
	clocksMu sync.Mutex
	clocks   = map[int]*simClock{}
)

func clockFor(n int) *simClock {
	clocksMu.Lock()
	defer clocksMu.Unlock()
	if c, ok := clocks[n]; ok {
		return c
	}
	starts := []time.Duration{95 * time.Second, -42 * time.Second, 7 * time.Second, 0}
	c := &simClock{n: n, offset: starts[(n-1)%len(starts)], base: time.Now(), tz: "UTC0"}
	if n%2 == 1 {
		c.rate = 0.5 / 60
	}
	clocks[n] = c
	go c.runNTP()
	return c
}

// now is the camera's time; call with mu held.
func (c *simClock) now() time.Time {
	real := time.Now()
	drift := time.Duration(float64(real.Sub(c.base)) * c.rate)
	return real.Add(c.offset + drift).UTC()
}

// set makes the camera read t now; call with mu held.
func (c *simClock) set(t time.Time) {
	c.base = time.Now()
	c.offset = t.Sub(c.base)
}

func xmlTime(t time.Time) string {
	return fmt.Sprintf(`<tt:Time><tt:Hour>%d</tt:Hour><tt:Minute>%d</tt:Minute><tt:Second>%d</tt:Second></tt:Time><tt:Date><tt:Year>%d</tt:Year><tt:Month>%d</tt:Month><tt:Day>%d</tt:Day></tt:Date>`,
		t.Hour(), t.Minute(), t.Second(), t.Year(), int(t.Month()), t.Day())
}

// get answers GetSystemDateAndTime.
func (c *simClock) get(w http.ResponseWriter) {
	c.mu.Lock()
	defer c.mu.Unlock()
	kind := "Manual"
	if c.ntp {
		kind = "NTP"
	}
	reply(w, fmt.Sprintf(`<tds:GetSystemDateAndTimeResponse><tds:SystemDateAndTime><tt:DateTimeType>%s</tt:DateTimeType><tt:DaylightSavings>%t</tt:DaylightSavings><tt:TimeZone><tt:TZ>%s</tt:TZ></tt:TimeZone><tt:UTCDateTime>%s</tt:UTCDateTime></tds:SystemDateAndTime></tds:GetSystemDateAndTimeResponse>`,
		kind, c.dst, c.tz, xmlTime(c.now())))
}

var (
	reKind = regexp.MustCompile(`<tds:DateTimeType>([^<]*)</tds:DateTimeType>`)
	reTZ   = regexp.MustCompile(`<tt:TZ>([^<]*)</tt:TZ>`)
	reDST  = regexp.MustCompile(`<tds:DaylightSavings>([^<]*)</tds:DaylightSavings>`)
	reNum  = func(tag string) *regexp.Regexp { return regexp.MustCompile(`<tt:` + tag + `>(\d+)</tt:` + tag + `>`) }
	reY    = reNum("Year")
	reMo   = reNum("Month")
	reD    = reNum("Day")
	reH    = reNum("Hour")
	reMi   = reNum("Minute")
	reS    = reNum("Second")
	reNTP  = regexp.MustCompile(`<tt:(?:IPv4Address|DNSname)>([^<]*)</tt:`)
)

func num(re *regexp.Regexp, s string) int {
	m := re.FindStringSubmatch(s)
	if m == nil {
		return -1
	}
	v, _ := strconv.Atoi(m[1])
	return v
}

// handle answers the signed-in clock requests; false for any other.
func (c *simClock) handle(w http.ResponseWriter, body string) bool {
	switch {
	case strings.Contains(body, "SetSystemDateAndTime"):
		c.mu.Lock()
		defer c.mu.Unlock()
		if m := reTZ.FindStringSubmatch(body); m != nil {
			c.tz = m[1]
		}
		if m := reDST.FindStringSubmatch(body); m != nil {
			c.dst = m[1] == "true"
		}
		kind := ""
		if m := reKind.FindStringSubmatch(body); m != nil {
			kind = m[1]
		}
		c.ntp = kind == "NTP"
		if kind == "Manual" {
			y, mo, d, h, mi, s := num(reY, body), num(reMo, body), num(reD, body), num(reH, body), num(reMi, body), num(reS, body)
			if y < 2000 || mo < 1 || d < 1 || h < 0 || mi < 0 || s < 0 {
				w.WriteHeader(http.StatusBadRequest)
				reply(w, `<env:Fault><env:Code><env:Value>env:Sender</env:Value></env:Code><env:Reason><env:Text>Invalid date and time</env:Text></env:Reason></env:Fault>`)
				return true
			}
			was := c.now()
			c.set(time.Date(y, time.Month(mo), d, h, mi, s, 0, time.UTC))
			log.Printf("camera %d: clock set by hand, was %+.1f s out (zone %s)", c.n, was.Sub(time.Now()).Seconds(), c.tz)
		} else {
			log.Printf("camera %d: clock now from NTP %s (zone %s)", c.n, c.server, c.tz)
		}
		reply(w, `<tds:SetSystemDateAndTimeResponse/>`)
		return true
	case strings.Contains(body, "GetNTP"):
		c.mu.Lock()
		defer c.mu.Unlock()
		manual := ""
		if c.server != "" {
			manual = `<tt:NTPManual><tt:Type>IPv4</tt:Type><tt:IPv4Address>` + c.server + `</tt:IPv4Address></tt:NTPManual>`
		}
		reply(w, `<tds:GetNTPResponse><tds:NTPInformation><tt:FromDHCP>false</tt:FromDHCP>`+manual+`</tds:NTPInformation></tds:GetNTPResponse>`)
		return true
	case strings.Contains(body, "SetNTP"):
		c.mu.Lock()
		defer c.mu.Unlock()
		if m := reNTP.FindStringSubmatch(body); m != nil {
			c.server = m[1]
		}
		reply(w, `<tds:SetNTPResponse/>`)
		return true
	}
	return false
}

// runNTP sets the clock from its NTP server every half minute while the
// camera is set to use NTP.
func (c *simClock) runNTP() {
	for range time.Tick(30 * time.Second) {
		c.mu.Lock()
		on, server := c.ntp, c.server
		c.mu.Unlock()
		if !on || server == "" {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		off, err := timesync.Query(ctx, net.JoinHostPort(server, strconv.Itoa(*ntpPort)))
		cancel()
		if err != nil {
			log.Printf("camera %d: NTP server %s did not answer: %v", c.n, server, err)
			continue
		}
		c.mu.Lock()
		was := c.now().Sub(time.Now())
		c.set(time.Now().Add(off))
		c.mu.Unlock()
		if was > time.Second || was < -time.Second {
			log.Printf("camera %d: clock stepped by NTP, was %+.1f s out", c.n, was.Seconds())
		}
	}
}
