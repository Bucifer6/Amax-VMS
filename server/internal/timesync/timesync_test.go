package timesync

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

func TestPosixTZ(t *testing.T) {
	cases := map[string]string{
		"Europe/London":       "GMT0BST,M3.5.0/1,M10.5.0",
		"Europe/Bucharest":    "EET-2EEST,M3.5.0/3,M10.5.0/4",
		"America/New_York":    "EST5EDT,M3.2.0,M11.1.0",
		"Australia/Sydney":    "AEST-10AEDT,M10.1.0,M4.1.0/3",
		"Asia/Kolkata":        "IST-5:30",
		"UTC":                 "UTC0",
		"Asia/Dubai":          "<+04>-4",
		"America/Sao_Paulo":   "<-03>3",
		"Pacific/Chatham":     "<+1245>-12:45<+1345>,M9.5.0/2:45,M4.1.0/3:45",
		"Australia/Lord_Howe": "<+1030>-10:30<+11>-11,M10.1.0,M4.1.0",
	}
	now := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	for name, want := range cases {
		loc, err := time.LoadLocation(name)
		if err != nil {
			t.Skipf("no zone data: %v", err)
		}
		got, _ := PosixTZ(loc, now)
		if got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
}

func TestNTPServerAnswers(t *testing.T) {
	srv := &NTPServer{Addr: "127.0.0.1:0", Now: func() time.Time { return time.Now().Add(90 * time.Second) }}
	if err := srv.Listen(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go srv.Serve(ctx)
	off, err := Query(ctx, srv.LocalAddr().String())
	if err != nil {
		t.Fatal(err)
	}
	if off < 89*time.Second || off > 91*time.Second {
		t.Fatalf("offset %v, want about 90 s", off)
	}
	if srv.Answers() != 1 {
		t.Fatalf("answers %d", srv.Answers())
	}
	// Anything but a client request is ignored.
	c, _ := net.Dial("udp", srv.LocalAddr().String())
	defer c.Close()
	bad := make([]byte, 48)
	bad[0] = 4<<3 | 4
	c.Write(bad)
	c.Write([]byte("short"))
	c.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
	if n, err := c.Read(make([]byte, 64)); err == nil {
		t.Fatalf("answered a non-request with %d bytes", n)
	}
}

// fakeCam is an ONVIF camera with a clock that is off by offset.
type fakeCam struct {
	mu      sync.Mutex
	offset  time.Duration
	ntp     bool
	server  string
	tz      string
	sets    int
	refuseN bool // refuses SetNTP
	calls   []string
}

var reField = func(tag string) *regexp.Regexp { return regexp.MustCompile(`<tt:` + tag + `>([^<]*)</tt:` + tag + `>`) }

func field(tag, body string) string {
	m := reField(tag).FindStringSubmatch(body)
	if m == nil {
		return ""
	}
	return m[1]
}

func (f *fakeCam) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	body := string(b)
	f.mu.Lock()
	defer f.mu.Unlock()
	out := func(s string) {
		fmt.Fprintf(w, `<?xml version="1.0"?><s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope" xmlns:tds="http://www.onvif.org/ver10/device/wsdl" xmlns:tt="http://www.onvif.org/ver10/schema"><s:Body>%s</s:Body></s:Envelope>`, s)
	}
	switch {
	case strings.Contains(body, "GetSystemDateAndTime"):
		now := time.Now().Add(f.offset).UTC()
		kind := "Manual"
		if f.ntp {
			kind = "NTP"
		}
		out(fmt.Sprintf(`<tds:GetSystemDateAndTimeResponse><tds:SystemDateAndTime><tt:DateTimeType>%s</tt:DateTimeType><tt:DaylightSavings>false</tt:DaylightSavings><tt:TimeZone><tt:TZ>%s</tt:TZ></tt:TimeZone><tt:UTCDateTime><tt:Time><tt:Hour>%d</tt:Hour><tt:Minute>%d</tt:Minute><tt:Second>%d</tt:Second></tt:Time><tt:Date><tt:Year>%d</tt:Year><tt:Month>%d</tt:Month><tt:Day>%d</tt:Day></tt:Date></tt:UTCDateTime></tds:SystemDateAndTime></tds:GetSystemDateAndTimeResponse>`,
			kind, f.tz, now.Hour(), now.Minute(), now.Second(), now.Year(), int(now.Month()), now.Day()))
	case strings.Contains(body, "SetSystemDateAndTime"):
		f.calls = append(f.calls, "set-"+field("TZ", body))
		f.sets++
		if tz := field("TZ", body); tz != "" {
			f.tz = tz
		}
		if strings.Contains(body, "<tds:DateTimeType>NTP<") {
			f.ntp = true
			f.offset = 0 // as if NTP put it right
		} else {
			f.ntp = false
			at := func(tag string) int { v, _ := strconv.Atoi(field(tag, body)); return v }
			set := time.Date(at("Year"), time.Month(at("Month")), at("Day"), at("Hour"), at("Minute"), at("Second"), 0, time.UTC)
			f.offset = set.Sub(time.Now())
		}
		out(`<tds:SetSystemDateAndTimeResponse/>`)
	case strings.Contains(body, "GetNTP"):
		out(`<tds:GetNTPResponse><tds:NTPInformation><tt:FromDHCP>false</tt:FromDHCP><tt:NTPManual><tt:Type>IPv4</tt:Type><tt:IPv4Address>` + f.server + `</tt:IPv4Address></tt:NTPManual></tds:NTPInformation></tds:GetNTPResponse>`)
	case strings.Contains(body, "SetNTP"):
		f.calls = append(f.calls, "ntp")
		if f.refuseN {
			w.WriteHeader(http.StatusBadRequest)
			out(`<s:Fault><s:Reason><s:Text>not supported</s:Text></s:Reason></s:Fault>`)
			return
		}
		f.server = field("IPv4Address", body)
		out(`<tds:SetNTPResponse/>`)
	default:
		w.WriteHeader(http.StatusBadRequest)
	}
}

func setup(t *testing.T, cam *fakeCam) (*Syncer, store.Camera) {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	srv := httptest.NewServer(cam)
	t.Cleanup(srv.Close)
	c := store.Camera{Name: "Gate", DeviceURL: srv.URL + "/onvif/device_service", Username: "admin", Password: "pw"}
	if err := db.AddCamera(context.Background(), &c); err != nil {
		t.Fatal(err)
	}
	london, _ := time.LoadLocation("Europe/London")
	return &Syncer{Store: db, Location: london, SystemNTP: "127.0.0.1:1"}, c
}

func TestSyncDirect(t *testing.T) {
	cam := &fakeCam{offset: 95 * time.Second, tz: "UTC0"}
	s, c := setup(t, cam)
	k := s.SyncCamera(context.Background(), c)
	if k.Error != "" || k.Method != store.ClockDirect {
		t.Fatalf("got %+v", k)
	}
	if k.OffsetMs == nil || *k.OffsetMs > 1500 || *k.OffsetMs < -1500 {
		t.Fatalf("offset after setting: %v", k.OffsetMs)
	}
	if cam.tz != "GMT0BST,M3.5.0/1,M10.5.0" || cam.ntp {
		t.Fatalf("camera zone %q ntp %v", cam.tz, cam.ntp)
	}
	// In time and given the zone already: left alone.
	sets := cam.sets
	s.SyncCamera(context.Background(), c)
	if cam.sets != sets {
		t.Fatalf("set again when in time")
	}
	// Turned off for this camera: measured only.
	cam.offset = -40 * time.Second
	if err := s.Store.SetCameraClockSync(context.Background(), c.ID, false); err != nil {
		t.Fatal(err)
	}
	k = s.SyncCamera(context.Background(), c)
	if cam.sets != sets || k.Method != "" || *k.OffsetMs > -38000 {
		t.Fatalf("changed an opted-out camera: %+v sets %d", k, cam.sets)
	}
	if k.Sync {
		t.Fatal("sync should be off")
	}
}

func TestSyncByNTP(t *testing.T) {
	ntp := &NTPServer{Addr: "127.0.0.1:0"}
	if err := ntp.Listen(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go ntp.Serve(ctx)
	cam := &fakeCam{offset: -42 * time.Second}
	s, c := setup(t, cam)
	s.NTP = ntp
	k := s.SyncCamera(ctx, c)
	if k.Error != "" || k.Method != store.ClockNTP || !cam.ntp || cam.server != "127.0.0.1" {
		t.Fatalf("got %+v; camera ntp %v server %q", k, cam.ntp, cam.server)
	}
	// Already on our NTP and in time: nothing sent.
	n := len(cam.calls)
	s.SyncCamera(ctx, c)
	if len(cam.calls) != n {
		t.Fatalf("sent %v again", cam.calls[n:])
	}

	// A camera that won't use NTP is set directly.
	cam2 := &fakeCam{offset: 30 * time.Second, refuseN: true}
	s2, c2 := setup(t, cam2)
	s2.NTP = ntp
	k = s2.SyncCamera(ctx, c2)
	if k.Method != store.ClockDirect || cam2.ntp || *k.OffsetMs > 1500 {
		t.Fatalf("got %+v", k)
	}
}

func TestSyncOffMeasuresOnly(t *testing.T) {
	cam := &fakeCam{offset: 10 * time.Second}
	s, c := setup(t, cam)
	if _, err := s.Store.SetTimeSync(context.Background(), store.TimeSync{Mode: store.TimeSyncOff}); err != nil {
		t.Fatal(err)
	}
	k := s.SyncCamera(context.Background(), c)
	if cam.sets != 0 || k.OffsetMs == nil || *k.OffsetMs < 9000 || *k.OffsetMs > 11500 {
		t.Fatalf("got %+v sets %d", k, cam.sets)
	}
}

func TestUnreachableCamera(t *testing.T) {
	s, c := setup(t, &fakeCam{})
	c.DeviceURL = "http://127.0.0.1:1/onvif/device_service"
	k := s.SyncCamera(context.Background(), c)
	if k.Error == "" || k.OffsetMs != nil {
		t.Fatalf("got %+v", k)
	}
}
