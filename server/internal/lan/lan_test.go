package lan

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"testing"
	"time"
)

func TestResponderAnswersPaddedQuestions(t *testing.T) {
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := &Responder{Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Answer: func(context.Context) Answer {
		return Answer{Service: "amaxvms", Name: "nvr1", Port: 7443, SetupNeeded: true}
	}}
	go r.serve(ctx, conn)
	defer conn.Close()

	app, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	ask := func(q []byte) *Answer {
		time.Sleep(60 * time.Millisecond) // past the rate limit
		app.WriteTo(q, conn.LocalAddr())
		app.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
		buf := make([]byte, 2048)
		n, _, err := app.ReadFrom(buf)
		if err != nil {
			return nil
		}
		var a Answer
		if err := json.Unmarshal(buf[:n], &a); err != nil {
			t.Fatal(err)
		}
		return &a
	}
	if a := ask([]byte(Question)); a != nil {
		t.Errorf("unpadded question answered: %+v", a)
	}
	if a := ask(bytes.Repeat([]byte("x"), MinQuestion)); a != nil {
		t.Errorf("wrong question answered: %+v", a)
	}
	q := append([]byte(Question), bytes.Repeat([]byte(" "), MinQuestion)...)
	a := ask(q)
	if a == nil || a.Name != "nvr1" || !a.SetupNeeded || a.Port != 7443 {
		t.Fatalf("answer = %+v", a)
	}
}

func TestLocal(t *testing.T) {
	for ip, want := range map[string]bool{"127.0.0.1": true, "192.168.1.5": true, "10.1.2.3": true, "169.254.3.4": true, "8.8.8.8": false, "::1": true} {
		if got := local(&net.UDPAddr{IP: net.ParseIP(ip)}); got != want {
			t.Errorf("%s: %v", ip, got)
		}
	}
}
