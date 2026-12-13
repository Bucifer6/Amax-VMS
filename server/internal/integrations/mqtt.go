package integrations

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/events"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// A small MQTT 3.1.1 client: enough to subscribe to topics at QoS 0 or 1
// and publish at QoS 0, so no third-party library is needed.

const (
	mqttConnect    = 1
	mqttConnack    = 2
	mqttPublish    = 3
	mqttPuback     = 4
	mqttSubscribe  = 8
	mqttSuback     = 9
	mqttPingreq    = 12
	mqttPingresp   = 13
	mqttDisconnect = 14
	mqttKeepAlive  = 60 * time.Second
	mqttMaxPacket  = 256 << 10
	// mqttTooBig is what read returns for a PUBLISH over mqttMaxPacket:
	// its topic and packet id without the payload. MQTT packet types go
	// up to 15, so it is never a real one.
	mqttTooBig      = 16
	mqttWaitConnack = 10 * time.Second
)

type mqttConn struct {
	conn net.Conn
	r    *bufio.Reader
	wmu  sync.Mutex
}

func appendString(b []byte, s string) []byte {
	b = binary.BigEndian.AppendUint16(b, uint16(len(s)))
	return append(b, s...)
}

func (c *mqttConn) write(typ, flags byte, body []byte) error {
	b := []byte{typ<<4 | flags}
	n := len(body)
	for {
		d := byte(n % 128)
		n /= 128
		if n > 0 {
			d |= 0x80
		}
		b = append(b, d)
		if n == 0 {
			break
		}
	}
	b = append(b, body...)
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_ = c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	_, err := c.conn.Write(b)
	return err
}

func (c *mqttConn) read() (typ, flags byte, body []byte, err error) {
	h, err := c.r.ReadByte()
	if err != nil {
		return 0, 0, nil, err
	}
	n, mul := 0, 1
	for i := 0; ; i++ {
		d, err := c.r.ReadByte()
		if err != nil {
			return 0, 0, nil, err
		}
		n += int(d&0x7f) * mul
		if d&0x80 == 0 {
			break
		}
		mul *= 128
		if i == 3 {
			return 0, 0, nil, errors.New("mqtt: bad packet length")
		}
	}
	if n > mqttMaxPacket {
		if h>>4 != mqttPublish {
			return 0, 0, nil, fmt.Errorf("mqtt: packet of %d bytes is too big", n)
		}
		// A message too big to use, such as a camera snapshot on a
		// wildcard topic, is skipped rather than dropping the link: the
		// broker would send it again on every reconnect if it is
		// retained. Its topic and packet id are kept, to acknowledge it.
		keep := 2
		if h&0x06 != 0 {
			keep += 2 // QoS 1 or 2: a packet id follows the topic
		}
		head := make([]byte, 2)
		if _, err := io.ReadFull(c.r, head); err != nil {
			return 0, 0, nil, err
		}
		keep += int(binary.BigEndian.Uint16(head))
		if keep > n {
			return 0, 0, nil, errors.New("mqtt: short packet")
		}
		body = append(head, make([]byte, keep-2)...)
		if _, err := io.ReadFull(c.r, body[2:]); err != nil {
			return 0, 0, nil, err
		}
		if _, err := io.CopyN(io.Discard, c.r, int64(n-keep)); err != nil {
			return 0, 0, nil, err
		}
		return mqttTooBig, h & 0x0f, body, nil
	}
	body = make([]byte, n)
	if _, err := io.ReadFull(c.r, body); err != nil {
		return 0, 0, nil, err
	}
	return h >> 4, h & 0x0f, body, nil
}

func readString(b []byte) (string, []byte, error) {
	if len(b) < 2 {
		return "", nil, errors.New("mqtt: short packet")
	}
	n := int(binary.BigEndian.Uint16(b))
	if len(b) < 2+n {
		return "", nil, errors.New("mqtt: short packet")
	}
	return string(b[2 : 2+n]), b[2+n:], nil
}

// mqttDial connects and signs in. With a client id, the broker keeps the
// session while the server is away (clean session off), so the QoS 1
// messages that came meanwhile are handed over on reconnecting; without
// one, it is a fresh session with a random id.
func mqttDial(ctx context.Context, cfg store.IntegrationConfig, clientID string) (*mqttConn, error) {
	d := net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	var (
		conn net.Conn
		err  error
	)
	if cfg.TLS {
		host, _, _ := net.SplitHostPort(cfg.Address)
		td := tls.Dialer{NetDialer: &d, Config: &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}}
		conn, err = td.DialContext(ctx, "tcp", cfg.Address)
	} else {
		conn, err = d.DialContext(ctx, "tcp", cfg.Address)
	}
	if err != nil {
		return nil, err
	}
	c := &mqttConn{conn: conn, r: bufio.NewReader(conn)}
	flags := byte(0) // the broker keeps the session
	if clientID == "" {
		var id [6]byte
		_, _ = rand.Read(id[:])
		clientID = "amaxvms-" + hex.EncodeToString(id[:])
		flags = 0x02 // clean session
	}
	body := appendString(nil, "MQTT")
	if cfg.Username != "" {
		flags |= 0x80
		if cfg.Password != "" {
			flags |= 0x40
		}
	}
	body = append(body, 4, flags)
	body = binary.BigEndian.AppendUint16(body, uint16(mqttKeepAlive/time.Second))
	body = appendString(body, clientID)
	if cfg.Username != "" {
		body = appendString(body, cfg.Username)
		if cfg.Password != "" {
			body = appendString(body, cfg.Password)
		}
	}
	if err := c.write(mqttConnect, 0, body); err != nil {
		conn.Close()
		return nil, err
	}
	_ = conn.SetReadDeadline(time.Now().Add(mqttWaitConnack))
	typ, _, ack, err := c.read()
	if err != nil {
		conn.Close()
		return nil, err
	}
	if typ != mqttConnack || len(ack) < 2 {
		conn.Close()
		return nil, errors.New("mqtt: the broker did not accept the connection")
	}
	if ack[1] != 0 {
		conn.Close()
		reasons := map[byte]string{1: "protocol version refused", 2: "client id refused", 3: "broker unavailable", 4: "wrong user name or password", 5: "not authorised"}
		if r, ok := reasons[ack[1]]; ok {
			return nil, errors.New("mqtt: " + r)
		}
		return nil, fmt.Errorf("mqtt: connection refused (%d)", ack[1])
	}
	_ = conn.SetReadDeadline(time.Time{})
	return c, nil
}

func (c *mqttConn) subscribe(topics []string) error {
	body := binary.BigEndian.AppendUint16(nil, 1)
	for _, t := range topics {
		body = appendString(body, t)
		body = append(body, 1) // QoS 1 at most
	}
	return c.write(mqttSubscribe, 0x02, body)
}

func (c *mqttConn) publish(topic string, payload []byte) error {
	body := appendString(nil, topic)
	return c.write(mqttPublish, 0, append(body, payload...))
}

// mqttClientID names the server's session for an integration on the
// broker. It stays the same across reconnects and restarts, so the broker
// keeps the session, and differs between servers and integrations.
func mqttClientID(in store.Integration) string {
	if in.Created.IsZero() {
		return fmt.Sprintf("amaxvms-%d", in.ID)
	}
	return fmt.Sprintf("amaxvms-%d-%s", in.ID, strconv.FormatInt(in.Created.UnixMilli(), 36))
}

// UpdateFromMessage reads an MQTT message as a point change: the topic is
// the point, and the payload is a state word ("ON", "1", "alarm") or JSON
// such as {"state": "active", "text": "Smoke in kitchen", "kind": "smoke"}.
func UpdateFromMessage(topic string, payload []byte) Update {
	u := Update{Key: topic}
	var j struct {
		State any    `json:"state"`
		Text  string `json:"text"`
		Kind  string `json:"kind"`
	}
	if err := json.Unmarshal(payload, &j); err == nil && j.State != nil {
		u.State = StateFromText(fmt.Sprint(j.State))
		u.Text, u.Kind = j.Text, j.Kind
		return u
	}
	text := string(payload)
	if len(text) > 200 {
		text = text[:200]
	}
	u.State = StateFromText(text)
	return u
}

// runMQTT subscribes to the integration's topics and, with a publish
// prefix, sends the server's events. heard is called for each message
// that comes in on the topics.
func runMQTT(ctx context.Context, in store.Integration, bus *events.Bus, out <-chan outMsg, emit func(Update), heard, up func(), log *slog.Logger) error {
	c, err := mqttDial(ctx, in.Config, mqttClientID(in))
	if err != nil {
		return err
	}
	defer c.conn.Close()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(ctx, func() {
		_ = c.write(mqttDisconnect, 0, nil)
		c.conn.Close()
	})
	defer stop()
	if err := c.subscribe(in.Config.Topics); err != nil {
		return err
	}
	up()
	prefix := strings.TrimSuffix(in.Config.Publish, "/")
	go func() {
		t := time.NewTicker(mqttKeepAlive / 2)
		defer t.Stop()
		var feed <-chan events.Event
		if bus != nil && prefix != "" {
			ch, unsub := bus.Subscribe(64)
			defer unsub()
			feed = ch
		}
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if c.write(mqttPingreq, 0, nil) != nil {
					cancel()
					return
				}
			case e := <-feed:
				b, _ := json.Marshal(e)
				if c.publish(prefix+"/"+e.Type, b) != nil {
					cancel()
					return
				}
			case m := <-out:
				err := c.publish(m.topic, m.payload)
				m.done <- err
				if err != nil {
					cancel()
					return
				}
			}
		}
	}()
	tooBig := map[string]bool{} // topics already logged as too big
	for {
		// The broker answers pings, so silence for two keep-alives means
		// the link is gone.
		_ = c.conn.SetReadDeadline(time.Now().Add(2 * mqttKeepAlive))
		typ, flags, body, err := c.read()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		switch typ {
		case mqttSuback:
			for _, rc := range body[min(2, len(body)):] {
				if rc == 0x80 {
					return errors.New("mqtt: the broker refused a topic")
				}
			}
		case mqttTooBig:
			topic, rest, err := readString(body)
			if err != nil {
				return err
			}
			if (flags>>1)&3 > 0 && len(rest) >= 2 {
				if err := c.write(mqttPuback, 0, rest[:2]); err != nil {
					return err
				}
			}
			if !tooBig[topic] && len(tooBig) < 100 {
				tooBig[topic] = true
				log.Warn("integration: skipped an MQTT message too big to use", "topic", topic, "limit_bytes", mqttMaxPacket)
			}
		case mqttPublish:
			topic, rest, err := readString(body)
			if err != nil {
				return err
			}
			if qos := (flags >> 1) & 3; qos > 0 {
				if len(rest) < 2 {
					return errors.New("mqtt: short packet")
				}
				id := rest[:2]
				rest = rest[2:]
				if err := c.write(mqttPuback, 0, id); err != nil {
					return err
				}
			}
			// Leave out what this server published itself.
			if prefix != "" && strings.HasPrefix(topic, prefix+"/") {
				continue
			}
			// A retained message the broker hands over on subscribing may
			// be old, so it says nothing of whether anyone still publishes.
			if flags&1 == 0 {
				heard()
			}
			emit(UpdateFromMessage(topic, rest))
		case mqttPingresp:
		}
	}
}
