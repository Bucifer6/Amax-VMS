package integrations

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

func TestMQTTMatch(t *testing.T) {
	for _, c := range []struct {
		filter, topic string
		want          bool
	}{
		{"site/doors/1", "site/doors/1", true},
		{"site/doors/1", "site/doors/2", false},
		{"site/doors/+", "site/doors/1", true},
		{"site/doors/+", "site/doors/", true},
		{"site/doors/+", "site/doors", false},
		{"site/doors/+", "site/doors/1/state", false},
		{"site/doors/+", "site/lights/1", false},
		{"site/+/1", "site/doors/1", true},
		{"site/#", "site/doors/1/state", true},
		{"site/#", "site", true},
		{"site/#", "sites/doors", false},
		{"#", "anything/at/all", true},
		{"+/+", "/finance", true},
		{"+", "site/doors", false},
		{"#", "$SYS/broker/load", false},
		{"+/broker/load", "$SYS/broker/load", false},
		{"$SYS/#", "$SYS/broker/load", true},
		{"site/#/x", "site/a/x", false},
	} {
		if got := mqttMatch(c.filter, c.topic); got != c.want {
			t.Errorf("mqttMatch(%q, %q) = %v, want %v", c.filter, c.topic, got, c.want)
		}
	}
}

func TestMQTTClientID(t *testing.T) {
	in := store.Integration{ID: 7, Created: time.UnixMilli(1700000000000), Config: store.IntegrationConfig{Topics: []string{"site/doors/+", "site/fire/#"}}}
	id := mqttClientID(in, "a1b2c3d4e5f6a7b8")
	// MQTT 3.1.1 brokers must take ids of up to 23 characters.
	if len(id) > 23 {
		t.Errorf("client id %q is %d characters", id, len(id))
	}
	same := in
	same.Config.Topics = []string{"site/fire/#", "site/doors/+", "site/doors/+"}
	same.Config.Address = "broker:1883"
	if got := mqttClientID(same, "a1b2c3d4e5f6a7b8"); got != id {
		t.Errorf("the same topics in another order give %q, want %q", got, id)
	}
	other := in
	other.Config.Topics = []string{"site/doors/+"}
	again := in
	again.Created = in.Created.Add(time.Second)
	for name, got := range map[string]string{
		"other topics":             mqttClientID(other, "a1b2c3d4e5f6a7b8"),
		"another server":           mqttClientID(in, "0000000000000000"),
		"an integration made anew": mqttClientID(again, "a1b2c3d4e5f6a7b8"),
	} {
		if got == id {
			t.Errorf("%s keep the client id %q", name, id)
		}
	}
}

// brokerConn is what a client did on one connection to sessionBroker.
type brokerConn struct {
	id     string
	clean  bool
	topics []string
}

// sessionBroker takes connections until ln closes. A client keeping its
// session subscribes, and is sent each of msgs (topic, QoS 1) in turn,
// which it must acknowledge; a clean-session client only signs in and
// out. Each connection goes to conns once its part is done.
func sessionBroker(ln net.Listener, msgs []string, conns chan<- brokerConn) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		go func() {
			defer conn.Close()
			c := &mqttConn{conn: conn, r: bufio.NewReader(conn)}
			typ, _, body, err := c.read()
			if err != nil || typ != mqttConnect {
				return
			}
			_, rest, _ := readString(body)
			bc := brokerConn{clean: rest[1]&0x02 != 0}
			bc.id, _, _ = readString(rest[4:])
			c.write(mqttConnack, 0, []byte{0, 0})
			if bc.clean {
				if typ, _, _, _ := c.read(); typ == mqttDisconnect {
					conns <- bc
				}
				return
			}
			typ, _, body, _ = c.read()
			if typ != mqttSubscribe {
				return
			}
			for b := body[2:]; len(b) > 0; {
				var topic string
				if topic, b, err = readString(b); err != nil || len(b) == 0 {
					return
				}
				bc.topics, b = append(bc.topics, topic), b[1:]
			}
			c.write(mqttSuback, 0, []byte{0, 1, 1})
			for i, topic := range msgs {
				msg := appendString(nil, topic)
				msg = binary.BigEndian.AppendUint16(msg, uint16(i+1))
				c.write(mqttPublish, 0x02, append(msg, "ON"...))
				typ, _, body, _ = c.read()
				if typ != mqttPuback || binary.BigEndian.Uint16(body) != uint16(i+1) {
					return
				}
			}
			conns <- bc
			for {
				if _, _, _, err := c.read(); err != nil {
					return
				}
			}
		}()
	}
}

func nextConn(t *testing.T, conns <-chan brokerConn) brokerConn {
	t.Helper()
	select {
	case bc := <-conns:
		return bc
	case <-time.After(5 * time.Second):
		t.Fatal("the broker saw no connection")
		return brokerConn{}
	}
}

// Messages on topics the integration no longer has, which a broker can
// still send on the session's old subscriptions, are acknowledged but
// set no point. Changing the topics starts a new session and drops the
// old one, and so does turning the integration off.
func TestMQTTKeepsToItsTopics(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	conns := make(chan brokerConn, 8)
	go sessionBroker(ln, []string{"site/lights/1", "site/doors/1"}, conns)
	in := store.Integration{ID: 3, Type: store.IntegrationMQTT, Name: "BMS", Enabled: true, Created: time.UnixMilli(1700000000000),
		Config: store.IntegrationConfig{Address: ln.Addr().String(), Topics: []string{"site/doors/+"}}}
	fs := &fakeStore{list: []store.Integration{in}}
	col := &collect{ch: make(chan struct{}, 16)}
	m := &Manager{Store: fs, Sink: col.sink, Log: slog.New(slog.DiscardHandler), InstallID: "a1b2c3d4e5f6a7b8"}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m.Start(ctx)

	first := nextConn(t, conns)
	if first.clean || len(first.topics) != 1 || first.topics[0] != "site/doors/+" {
		t.Fatalf("first connection %+v", first)
	}
	// The lights message came first, so it would be first here.
	if us := col.wait(t, 1); len(us) != 1 || us[0].Key != "site/doors/1" {
		t.Fatalf("updates %+v, want only site/doors/1", us)
	}

	in.Config.Topics = []string{"site/lights/+"}
	fs.list = []store.Integration{in}
	m.Reload()
	var forgot, second brokerConn
	for range 2 {
		if bc := nextConn(t, conns); bc.clean {
			forgot = bc
		} else {
			second = bc
		}
	}
	if forgot.id != first.id {
		t.Errorf("dropped session %q, want the old one %q", forgot.id, first.id)
	}
	if second.id == first.id || len(second.topics) != 1 || second.topics[0] != "site/lights/+" {
		t.Errorf("new session %+v, old one %q", second, first.id)
	}
	if us := col.wait(t, 2); us[1].Key != "site/lights/1" {
		t.Fatalf("updates %+v", us)
	}

	// A new password keeps the session.
	in.Config.Password = "new"
	fs.list = []store.Integration{in}
	m.Reload()
	if bc := nextConn(t, conns); bc.clean || bc.id != second.id {
		t.Errorf("after a new password: %+v, want session %q kept", bc, second.id)
	}

	in.Enabled = false
	fs.list = []store.Integration{in}
	m.Reload()
	if bc := nextConn(t, conns); !bc.clean || bc.id != second.id {
		t.Errorf("turned off: %+v, want session %q dropped", bc, second.id)
	}
	select {
	case bc := <-conns:
		t.Errorf("connected again after being turned off: %+v", bc)
	case <-time.After(200 * time.Millisecond):
	}
}

// redeliverBroker sends one QoS 1 message on each connection that keeps
// its session, marked as sent again (DUP) after the first, until the
// client acknowledges it. Each connection reports to acks whether the
// client acknowledged the message on it.
func redeliverBroker(ln net.Listener, topic string, acks chan<- bool) {
	for n := 0; ; n++ {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		c := &mqttConn{conn: conn, r: bufio.NewReader(conn)}
		if typ, _, _, err := c.read(); err != nil || typ != mqttConnect {
			conn.Close()
			continue
		}
		c.write(mqttConnack, 0, []byte{0, 0})
		if typ, _, _, _ := c.read(); typ != mqttSubscribe {
			conn.Close()
			continue
		}
		c.write(mqttSuback, 0, []byte{0, 1, 1})
		msg := binary.BigEndian.AppendUint16(appendString(nil, topic), 7)
		flags := byte(0x02)
		if n > 0 {
			flags |= 0x08 // DUP
		}
		c.write(mqttPublish, flags, append(msg, "ON"...))
		acked := false
		for {
			typ, _, body, err := c.read()
			if err != nil {
				break
			}
			if typ == mqttPuback && binary.BigEndian.Uint16(body) == 7 {
				acked = true
				break
			}
		}
		conn.Close()
		acks <- acked
		if acked {
			return
		}
	}
}

// TestMQTTAcknowledgesOnlyWhatWasRecorded checks that a QoS 1 message is
// acknowledged only once its point is saved: when saving fails, the
// client leaves it unacknowledged and reconnects, so the broker sends it
// again (finding QUAL-5). A message that could never be saved is
// acknowledged, so it can't hold up the rest.
func TestMQTTAcknowledgesOnlyWhatWasRecorded(t *testing.T) {
	for _, c := range []struct {
		name string
		err  error
		acks []bool
	}{
		{"busy database", errors.New("database is locked"), []bool{false, true}},
		{"bad point", fmt.Errorf("%w: a point key must be 1 to 100 characters", store.ErrBadIntegration), []bool{true}},
	} {
		t.Run(c.name, func(t *testing.T) {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			acks := make(chan bool, 4)
			go redeliverBroker(ln, "site/fire/1", acks)
			in := store.Integration{ID: 3, Type: store.IntegrationMQTT, Name: "BMS", Enabled: true, Created: time.UnixMilli(1700000000000),
				Config: store.IntegrationConfig{Address: ln.Addr().String(), Topics: []string{"site/fire/+"}}}
			var mu sync.Mutex
			var got []Update
			sink := func(_ context.Context, _ int64, u Update) error {
				mu.Lock()
				defer mu.Unlock()
				got = append(got, u)
				if len(got) == 1 {
					return c.err
				}
				return nil
			}
			m := &Manager{Store: &fakeStore{list: []store.Integration{in}}, Sink: sink, Log: slog.New(slog.DiscardHandler), InstallID: "a1b2c3d4e5f6a7b8"}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			m.Start(ctx)
			for i, want := range c.acks {
				select {
				case acked := <-acks:
					if acked != want {
						t.Fatalf("connection %d: acknowledged %v, want %v", i+1, acked, want)
					}
				case <-time.After(10 * time.Second):
					t.Fatalf("connection %d: the broker heard nothing", i+1)
				}
			}
			mu.Lock()
			defer mu.Unlock()
			if len(got) != len(c.acks) || got[0].Key != "site/fire/1" || got[0].Again {
				t.Fatalf("updates %+v", got)
			}
			if len(got) == 2 && !got[1].Again {
				t.Errorf("the message sent again isn't marked so: %+v", got[1])
			}
		})
	}
}
