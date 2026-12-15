package integrations

import (
	"bufio"
	"context"
	"log/slog"
	"net"
	"testing"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

func TestPublish(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	got := make(chan string, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		c := &mqttConn{conn: conn, r: bufio.NewReader(conn)}
		c.read()
		c.write(mqttConnack, 0, []byte{0, 0})
		c.read()
		c.write(mqttSuback, 0, []byte{0, 1, 1})
		for {
			typ, _, body, err := c.read()
			if err != nil {
				return
			}
			if typ == mqttPublish {
				topic, rest, _ := readString(body)
				got <- topic + " " + string(rest)
			}
		}
	}()
	m := &Manager{
		Store: &fakeStore{list: []store.Integration{{ID: 3, Type: store.IntegrationMQTT, Name: "BMS", Enabled: true,
			Config: store.IntegrationConfig{Address: ln.Addr().String(), Topics: []string{"x"}}}}},
		Log: slog.New(slog.DiscardHandler),
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := m.Publish(ctx, 3, "a", nil); err != ErrNotConnected {
		t.Errorf("before start: %v", err)
	}
	m.Start(ctx)
	deadline := time.Now().Add(5 * time.Second)
	for !m.Status()[3].Connected {
		if time.Now().After(deadline) {
			t.Fatal("not connected")
		}
		time.Sleep(10 * time.Millisecond)
	}
	pctx, pcancel := context.WithTimeout(ctx, 5*time.Second)
	defer pcancel()
	if err := m.Publish(pctx, 3, "lights/yard", []byte("ON")); err != nil {
		t.Fatal(err)
	}
	select {
	case s := <-got:
		if s != "lights/yard ON" {
			t.Errorf("got %q", s)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("broker got nothing")
	}
	if err := m.Publish(pctx, 9, "a", nil); err != ErrNotConnected {
		t.Errorf("unknown integration: %v", err)
	}
}
