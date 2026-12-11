package relay

import (
	"context"
	"encoding/binary"
	"net"
)

// STUN answers STUN binding requests (RFC 5389) on a UDP connection: it
// tells each caller the public address it came from. Servers and apps use
// it to find addresses at which they can send video to each other
// directly, peer to peer. It runs until ctx ends.
func STUN(ctx context.Context, conn net.PacketConn) error {
	go func() {
		<-ctx.Done()
		conn.Close()
	}()
	buf := make([]byte, 1500)
	for {
		n, addr, err := conn.ReadFrom(buf)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		ua, ok := addr.(*net.UDPAddr)
		if !ok {
			continue
		}
		if resp := stunAnswer(buf[:n], ua); resp != nil {
			conn.WriteTo(resp, addr)
		}
	}
}

const stunCookie = 0x2112A442

// stunAnswer builds the success response to a binding request, or returns
// nil for anything else.
func stunAnswer(req []byte, from *net.UDPAddr) []byte {
	if len(req) < 20 || req[0]&0xC0 != 0 ||
		binary.BigEndian.Uint16(req[0:2]) != 0x0001 ||
		binary.BigEndian.Uint32(req[4:8]) != stunCookie ||
		int(binary.BigEndian.Uint16(req[2:4]))+20 != len(req) {
		return nil
	}
	ip := from.IP.To4()
	family := byte(1)
	if ip == nil {
		ip = from.IP.To16()
		family = 2
	}
	// XOR-MAPPED-ADDRESS: the port and address XORed with the cookie (and,
	// for IPv6, the transaction ID).
	key := make([]byte, 16)
	binary.BigEndian.PutUint32(key, stunCookie)
	copy(key[4:], req[8:20])
	val := make([]byte, 4+len(ip))
	val[1] = family
	binary.BigEndian.PutUint16(val[2:4], uint16(from.Port)^uint16(stunCookie>>16))
	for i := range ip {
		val[4+i] = ip[i] ^ key[i]
	}
	resp := make([]byte, 20+4+len(val))
	binary.BigEndian.PutUint16(resp[0:2], 0x0101)
	binary.BigEndian.PutUint16(resp[2:4], uint16(4+len(val)))
	copy(resp[4:20], req[4:20])
	binary.BigEndian.PutUint16(resp[20:22], 0x0020)
	binary.BigEndian.PutUint16(resp[22:24], uint16(len(val)))
	copy(resp[24:], val)
	return resp
}
