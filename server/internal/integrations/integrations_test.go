package integrations

import (
	"bufio"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"log/slog"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

func TestFirePanelPatterns(t *testing.T) {
	p, err := NewParser(FirePanelPatterns, "smoke")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		line  string
		key   string
		state string
		reset bool
		kind  string
	}{
		{"12:01 10/12/26 FIRE L1 D012 Kitchen smoke", "L1D12", store.PointActive, false, "fire"},
		{"FIRE ALARM Loop 2 Device 7 Zone 3 Plant room", "L2D7", store.PointActive, false, "fire"},
		{"Fire Zone 3 Plant room", "Z3", store.PointActive, false, "fire"},
		{"FAULT 1/045 Open circuit", "L1D45", store.PointFault, false, ""},
		{"Fault zone 12", "Z12", store.PointFault, false, ""},
		{"FIRE RESTORED L1 D012", "L1D12", store.PointNormal, false, ""},
		{"SYSTEM RESET by level 2 user", "", "", true, ""},
	}
	for _, c := range cases {
		u, ok := p.Parse(CleanLine(c.line))
		if !ok {
			t.Errorf("%q: no match", c.line)
			continue
		}
		if u.Reset != c.reset || u.Key != c.key || (!c.reset && u.State != c.state) {
			t.Errorf("%q: got %+v", c.line, u)
		}
		if c.kind != "" && u.Kind != c.kind {
			t.Errorf("%q: kind %q", c.line, u.Kind)
		}
	}
	if _, ok := p.Parse("Printer online"); ok {
		t.Error("an unrelated line matched")
	}
}

func TestCleanLine(t *testing.T) {
	got := CleanLine("\x1b@\x1bE FIRE\t L1  D3\x0c\x07")
	if got != "FIRE L1 D3" {
		t.Errorf("got %q", got)
	}
}

func TestStateFromText(t *testing.T) {
	for in, want := range map[string]string{"ON": store.PointActive, "1": store.PointActive, "alarm": store.PointActive, "off": store.PointNormal, "0": store.PointNormal, "Trouble": store.PointFault} {
		if got := StateFromText(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
	u := UpdateFromMessage("site/smoke1", []byte(`{"state":true,"text":"Kitchen","kind":"smoke"}`))
	if u.Key != "site/smoke1" || u.State != store.PointActive || u.Text != "Kitchen" || u.Kind != "smoke" {
		t.Errorf("json: %+v", u)
	}
}

type fakeStore struct {
	list []store.Integration
	mu   sync.Mutex
	// touched are the times saved by TouchIntegration, by id.
	touched map[int64][]time.Time
}

func (f *fakeStore) Integrations(context.Context, bool) ([]store.Integration, error) {
	return f.list, nil
}

func (f *fakeStore) TouchIntegration(_ context.Context, id int64, at time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.touched == nil {
		f.touched = map[int64][]time.Time{}
	}
	f.touched[id] = append(f.touched[id], at)
	return nil
}

func (f *fakeStore) touches(id int64) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.touched[id])
}

type collect struct {
	mu sync.Mutex
	us []Update
	ch chan struct{}
}

func (c *collect) sink(_ context.Context, _ int64, u Update) error {
	c.mu.Lock()
	c.us = append(c.us, u)
	c.mu.Unlock()
	c.ch <- struct{}{}
	return nil
}

func (c *collect) wait(t *testing.T, n int) []Update {
	t.Helper()
	for {
		c.mu.Lock()
		got := len(c.us)
		c.mu.Unlock()
		if got >= n {
			c.mu.Lock()
			defer c.mu.Unlock()
			return append([]Update(nil), c.us...)
		}
		select {
		case <-c.ch:
		case <-time.After(5 * time.Second):
			t.Fatalf("got %d updates, want %d", got, n)
		}
	}
}

func TestSerialPanelThroughConverter(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		io.WriteString(c, "\x1b@PANEL START\r\nFIRE L1 D012 Kitchen\r\n")
		time.Sleep(50 * time.Millisecond)
		io.WriteString(c, "RESET\r\n")
		time.Sleep(time.Second)
	}()
	col := &collect{ch: make(chan struct{}, 16)}
	fs := &fakeStore{list: []store.Integration{{ID: 1, Type: store.IntegrationSerial, Name: "Panel", Enabled: true,
		Config: store.IntegrationConfig{Address: ln.Addr().String(), Patterns: FirePanelPatterns, Kind: "smoke"}}}}
	m := &Manager{
		Store: fs,
		Sink:  col.sink,
		Log:   slog.New(slog.DiscardHandler),
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m.Start(ctx)
	us := col.wait(t, 2)
	if us[0].Key != "L1D12" || us[0].State != store.PointActive || !us[1].Reset {
		t.Fatalf("updates %+v", us)
	}
	st := m.Status()[1]
	if !st.Connected || len(st.Lines) != 3 || st.Lines[0] != "PANEL START" {
		t.Errorf("status %+v", st)
	}
	// Every line, matched or not, shows the panel is alive; the time is
	// saved once for the three lines.
	if time.Since(st.LastMessage) > time.Minute || fs.touches(1) != 1 {
		t.Errorf("last message %v, saved %d times", st.LastMessage, fs.touches(1))
	}
}

// fakeBroker accepts one client, checks its sign-in and subscription, then
// sends a QoS 1 message (retained, as on subscribing, when retain is set)
// and expects the acknowledgement.
func fakeBroker(t *testing.T, ln net.Listener, done chan<- string, retain bool) {
	conn, err := ln.Accept()
	if err != nil {
		return
	}
	defer conn.Close()
	c := &mqttConn{conn: conn, r: bufio.NewReader(conn)}
	typ, _, body, err := c.read()
	if err != nil || typ != mqttConnect {
		done <- "no connect"
		return
	}
	_, rest, _ := readString(body)
	clean := rest[1]&0x02 != 0
	rest = rest[4:] // level, flags, keep-alive
	id, rest, _ := readString(rest)
	user, rest, _ := readString(rest)
	pass, _, _ := readString(rest)
	if user != "vms" || pass != "pw" {
		c.write(mqttConnack, 0, []byte{0, 4})
		done <- "bad password"
		return
	}
	c.write(mqttConnack, 0, []byte{0, 0})
	typ, _, body, _ = c.read()
	if typ != mqttSubscribe {
		done <- "no subscribe"
		return
	}
	topic, _, _ := readString(body[2:])
	c.write(mqttSuback, 0, []byte{0, 1, 1})
	// A retained camera snapshot too big to use is skipped, but still
	// acknowledged, and the link stays up.
	big := appendString(nil, "site/snapshot")
	big = binary.BigEndian.AppendUint16(big, 6)
	big = append(big, make([]byte, mqttMaxPacket+1000)...)
	c.write(mqttPublish, 0x03, big)
	typ, _, body, _ = c.read()
	if typ != mqttPuback || binary.BigEndian.Uint16(body) != 6 {
		done <- "no puback for the big message"
		return
	}
	msg := appendString(nil, "site/door1")
	msg = binary.BigEndian.AppendUint16(msg, 7)
	msg = append(msg, "ON"...)
	flags := byte(0x02)
	if retain {
		flags |= 0x01
	}
	c.write(mqttPublish, flags, msg)
	typ, _, body, _ = c.read()
	if typ != mqttPuback || binary.BigEndian.Uint16(body) != 7 {
		done <- "no puback"
		return
	}
	done <- fmt.Sprintf("ok %s %s clean=%v", topic, id, clean)
	time.Sleep(time.Second)
}

func TestMQTTSubscribe(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	done := make(chan string, 1)
	go fakeBroker(t, ln, done, false)
	col := &collect{ch: make(chan struct{}, 16)}
	fs := &fakeStore{list: []store.Integration{{ID: 2, Type: store.IntegrationMQTT, Name: "BMS", Enabled: true, Created: time.UnixMilli(1700000000000),
		Config: store.IntegrationConfig{Address: ln.Addr().String(), Username: "vms", Password: "pw", Topics: []string{"site/#"}}}}}
	m := &Manager{
		Store: fs,
		Sink:  col.sink,
		Log:   slog.New(slog.DiscardHandler),
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m.Start(ctx)
	us := col.wait(t, 1)
	if us[0].Key != "site/door1" || us[0].State != store.PointActive {
		t.Fatalf("update %+v", us[0])
	}
	if st := m.Status()[2]; time.Since(st.LastMessage) > time.Minute || fs.touches(2) != 1 {
		t.Errorf("last message %v, saved %d times", st.LastMessage, fs.touches(2))
	}
	select {
	case r := <-done:
		// The broker keeps the session for the same client id, so QoS 1
		// messages sent while the server is away are not lost.
		if r != "ok site/# amaxvms-2-892d75dd73 clean=false" {
			t.Fatal(r)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("broker did not finish")
	}
}

// A retained message, which the broker hands over on subscribing however
// old it is, sets its point but doesn't count as the integration being
// alive.
func TestMQTTRetainedMessageIsNotHeard(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	done := make(chan string, 1)
	go fakeBroker(t, ln, done, true)
	col := &collect{ch: make(chan struct{}, 16)}
	fs := &fakeStore{list: []store.Integration{{ID: 4, Type: store.IntegrationMQTT, Name: "BMS", Enabled: true,
		Config: store.IntegrationConfig{Address: ln.Addr().String(), Username: "vms", Password: "pw", Topics: []string{"site/#"}}}}}
	m := &Manager{Store: fs, Sink: col.sink, Log: slog.New(slog.DiscardHandler)}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m.Start(ctx)
	if us := col.wait(t, 1); us[0].Key != "site/door1" {
		t.Fatalf("update %+v", us[0])
	}
	if st := m.Status()[4]; !st.LastMessage.IsZero() || fs.touches(4) != 0 {
		t.Errorf("a retained message counted: %+v, saved %d times", st, fs.touches(4))
	}
}
