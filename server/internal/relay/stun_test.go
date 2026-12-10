package relay

import (
	"context"
	"encoding/binary"
	"net"
	"testing"
	"time"
)

func TestSTUN(t *testing.T) {
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go STUN(ctx, pc)

	c, err := net.Dial("udp", pc.LocalAddr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	req := make([]byte, 20)
	binary.BigEndian.PutUint16(req, 0x0001)
	binary.BigEndian.PutUint32(req[4:], stunCookie)
	copy(req[8:], "transaction!")
	c.Write(req)
	c.SetReadDeadline(time.Now().Add(2 * time.Second))
	resp := make([]byte, 100)
	n, err := c.Read(resp)
	if err != nil {
		t.Fatal(err)
	}
	resp = resp[:n]
	if binary.BigEndian.Uint16(resp) != 0x0101 || string(resp[8:20]) != "transaction!" || binary.BigEndian.Uint16(resp[20:]) != 0x0020 {
		t.Fatalf("response = %x", resp)
	}
	port := binary.BigEndian.Uint16(resp[26:]) ^ uint16(stunCookie>>16)
	ip := make(net.IP, 4)
	for i := range ip {
		ip[i] = resp[28+i] ^ byte(uint32(stunCookie)>>(24-8*i))
	}
	local := c.LocalAddr().(*net.UDPAddr)
	if int(port) != local.Port || !ip.Equal(local.IP) {
		t.Errorf("mapped %v:%d, want %v", ip, port, local)
	}
	// Anything else gets no answer.
	if stunAnswer([]byte("hello, this is not stun"), local) != nil {
		t.Error("answered garbage")
	}
}
