package onvif

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// Clock is a camera's clock as GetSystemDateAndTime reports it.
type Clock struct {
	// UTC is the camera's time, to the second.
	UTC time.Time
	// NTP is true when the camera sets its clock from NTP servers, false
	// when it was set by hand (DateTimeType Manual).
	NTP bool
	// TZ is the camera's time zone as a POSIX TZ string, such as
	// "GMT0BST,M3.5.0/1,M10.5.0"; empty when it reports none.
	TZ string
	// DST is the camera's daylight saving flag.
	DST bool
	// Offset is the camera's clock minus ours, measured at the middle of
	// the request. Cameras report whole seconds, so it is right to about
	// half a second.
	Offset time.Duration
	// RoundTrip is how long the camera took to answer.
	RoundTrip time.Duration
}

// ReadClock reads the camera's clock and measures how far it is from
// ours. Cameras answer it without a password.
func (c *Client) ReadClock(ctx context.Context) (Clock, error) {
	var r struct {
		Body struct {
			Resp struct {
				Info struct {
					Type string `xml:"DateTimeType"`
					DST  string `xml:"DaylightSavings"`
					Zone struct {
						TZ string `xml:"TZ"`
					} `xml:"TimeZone"`
					UTC   onvifDateTime `xml:"UTCDateTime"`
					Local onvifDateTime `xml:"LocalDateTime"`
				} `xml:"SystemDateAndTime"`
			} `xml:"GetSystemDateAndTimeResponse"`
		} `xml:"Body"`
	}
	start := c.now()
	if err := c.call(ctx, c.DeviceURL, false, `<tds:GetSystemDateAndTime/>`, &r); err != nil {
		return Clock{}, err
	}
	rtt := c.now().Sub(start)
	info := r.Body.Resp.Info
	out := Clock{
		NTP:       strings.EqualFold(strings.TrimSpace(info.Type), "NTP"),
		TZ:        strings.TrimSpace(info.Zone.TZ),
		DST:       strings.EqualFold(strings.TrimSpace(info.DST), "true"),
		RoundTrip: rtt,
	}
	t, ok := info.UTC.time()
	if !ok {
		return out, fmt.Errorf("the camera did not report its time")
	}
	out.UTC = t
	// The camera read its clock somewhere in the round trip, and its
	// seconds were somewhere between the whole second and the next one.
	mid := start.Add(rtt / 2)
	out.Offset = t.Add(500 * time.Millisecond).Sub(mid.UTC())
	c.clockSkew = t.Sub(mid.UTC())
	return out, nil
}

type onvifDateTime struct {
	Time struct {
		Hour   int `xml:"Hour"`
		Minute int `xml:"Minute"`
		Second int `xml:"Second"`
	} `xml:"Time"`
	Date struct {
		Year  int `xml:"Year"`
		Month int `xml:"Month"`
		Day   int `xml:"Day"`
	} `xml:"Date"`
}

func (d onvifDateTime) time() (time.Time, bool) {
	if d.Date.Year < 2000 || d.Date.Month < 1 || d.Date.Day < 1 {
		return time.Time{}, false
	}
	return time.Date(d.Date.Year, time.Month(d.Date.Month), d.Date.Day, d.Time.Hour, d.Time.Minute, d.Time.Second, 0, time.UTC), true
}

func dateTimeXML(t time.Time) string {
	t = t.UTC()
	return fmt.Sprintf(`<tt:Time><tt:Hour>%d</tt:Hour><tt:Minute>%d</tt:Minute><tt:Second>%d</tt:Second></tt:Time>`+
		`<tt:Date><tt:Year>%d</tt:Year><tt:Month>%d</tt:Month><tt:Day>%d</tt:Day></tt:Date>`,
		t.Hour(), t.Minute(), t.Second(), t.Year(), int(t.Month()), t.Day())
}

func setDateTimeXML(ntp bool, tz string, dst bool, utc string) string {
	kind := "Manual"
	if ntp {
		kind = "NTP"
	}
	var b strings.Builder
	b.WriteString(`<tds:SetSystemDateAndTime><tds:DateTimeType>` + kind + `</tds:DateTimeType>`)
	fmt.Fprintf(&b, `<tds:DaylightSavings>%t</tds:DaylightSavings>`, dst)
	if tz != "" {
		b.WriteString(`<tds:TimeZone><tt:TZ>` + xmlEscape(tz) + `</tt:TZ></tds:TimeZone>`)
	}
	if utc != "" {
		b.WriteString(`<tds:UTCDateTime>` + utc + `</tds:UTCDateTime>`)
	}
	b.WriteString(`</tds:SetSystemDateAndTime>`)
	return b.String()
}

// SetClock sets the camera's clock by hand to our time, which turns its
// own NTP off. tz is the POSIX time zone to give it; empty leaves the
// camera's zone as it is. oneWay is about how long a request takes to
// reach the camera (half the round trip): the time is sent so that it is
// right on the whole second when it arrives.
func (c *Client) SetClock(ctx context.Context, tz string, dst bool, oneWay time.Duration) error {
	if oneWay < 0 || oneWay > 2*time.Second {
		oneWay = 0
	}
	// Send second S when our clock reads S minus the trip.
	arrive := c.now().Add(oneWay)
	target := arrive.Truncate(time.Second).Add(time.Second)
	if wait := target.Sub(arrive); wait > 0 {
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-t.C:
		}
	}
	var r struct{}
	err := c.call(ctx, c.DeviceURL, true, setDateTimeXML(false, tz, dst, dateTimeXML(target)), &r)
	if err == nil {
		c.clockSkew = 0
	}
	return err
}

// NTPServers lists the NTP servers the camera is set to use, and whether
// it takes them from DHCP.
func (c *Client) NTPServers(ctx context.Context) (servers []string, fromDHCP bool, err error) {
	type host struct {
		Type string `xml:"Type"`
		IPv4 string `xml:"IPv4Address"`
		IPv6 string `xml:"IPv6Address"`
		DNS  string `xml:"DNSname"`
	}
	var r struct {
		Body struct {
			Resp struct {
				Info struct {
					FromDHCP string `xml:"FromDHCP"`
					Manual   []host `xml:"NTPManual"`
					DHCP     []host `xml:"NTPFromDHCP"`
				} `xml:"NTPInformation"`
			} `xml:"GetNTPResponse"`
		} `xml:"Body"`
	}
	if err := c.call(ctx, c.DeviceURL, true, `<tds:GetNTP/>`, &r); err != nil {
		return nil, false, err
	}
	info := r.Body.Resp.Info
	fromDHCP = strings.EqualFold(strings.TrimSpace(info.FromDHCP), "true")
	list := info.Manual
	if fromDHCP {
		list = info.DHCP
	}
	for _, h := range list {
		for _, a := range []string{h.IPv4, h.IPv6, h.DNS} {
			if a = strings.TrimSpace(a); a != "" {
				servers = append(servers, a)
			}
		}
	}
	return servers, fromDHCP, nil
}

// UseNTP has the camera set its clock from one NTP server, given as an
// IPv4 address or a host name, and turns its NTP on. tz is the POSIX
// time zone to give it; empty leaves the camera's zone as it is.
func (c *Client) UseNTP(ctx context.Context, server, tz string, dst bool) error {
	server = strings.TrimSpace(server)
	if server == "" {
		return fmt.Errorf("no NTP server given")
	}
	addr := `<tt:Type>DNS</tt:Type><tt:DNSname>` + xmlEscape(server) + `</tt:DNSname>`
	if isIPv4(server) {
		addr = `<tt:Type>IPv4</tt:Type><tt:IPv4Address>` + server + `</tt:IPv4Address>`
	}
	var r struct{}
	req := `<tds:SetNTP><tds:FromDHCP>false</tds:FromDHCP><tds:NTPManual>` + addr + `</tds:NTPManual></tds:SetNTP>`
	if err := c.call(ctx, c.DeviceURL, true, req, &r); err != nil {
		return err
	}
	return c.call(ctx, c.DeviceURL, true, setDateTimeXML(true, tz, dst, ""), &r)
}

func isIPv4(s string) bool {
	parts := strings.Split(s, ".")
	if len(parts) != 4 {
		return false
	}
	for _, p := range parts {
		if p == "" || len(p) > 3 || strings.Trim(p, "0123456789") != "" {
			return false
		}
	}
	return true
}
