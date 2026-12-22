package gtpv1

import (
	"context"
	"io"
	"net"
	"testing"

	"github.com/gomaja-labs/go-gtp/gtpv1/message"
)

func BenchmarkRelayExtensions(b *testing.B) {
	for _, tc := range []struct {
		name string
		typ  uint8
	}{{"Keep", 0x11}, {"Strip", 0x7f}} {
		b.Run(tc.name, func(b *testing.B) {
			h := message.NewHeaderWithExtensionHeaders(0x36, 255, 1, 123, make([]byte, 1400),
				message.NewExtensionHeader(tc.typ, []byte{1, 2}, 0x86),
				message.NewExtensionHeader(0x86, []byte{3, 4}, 0))
			wire, err := h.Marshal()
			if err != nil {
				b.Fatal(err)
			}
			header, err := message.ParseHeader(wire)
			if err != nil {
				b.Fatal(err)
			}
			buf := make([]byte, len(wire))
			for b.Loop() {
				copy(buf, wire)
				relayExtensions(buf, header)
			}
		})
	}
}

// Exercise receive, validation and forwarding without timing UDP scheduling.
type relaySocket struct {
	pktConn
	addr              net.Addr
	wire              []byte
	remaining, writes int
}

func (s *relaySocket) ReadFrom(dst []byte) (int, net.Addr, error) {
	if s.remaining == 0 {
		return 0, nil, io.EOF
	}
	s.remaining--
	return copy(dst, s.wire), s.addr, nil
}

func (s *relaySocket) WriteToWithDSCPECN(b []byte, _ net.Addr, _ int) (int, error) {
	s.writes++
	return len(b), nil
}

func (s *relaySocket) Close() error { return nil }

func BenchmarkRelayLoop(b *testing.B) {
	wire, err := message.NewTPDUWithExtentionHeader(1, make([]byte, 1400), message.NewExtensionHeader(0x11, []byte{1, 2}, 0)).Marshal()
	if err != nil {
		b.Fatal(err)
	}
	s := &relaySocket{wire: wire, addr: &net.UDPAddr{IP: net.IPv4(192, 0, 2, 1), Port: 2152}, remaining: b.N}
	u := NewUPlaneConn(nil)
	u.pktConn = s
	if err := u.RelayTo(u, 1, 2, s.addr); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	if err := u.serveLoop(context.Background()); err != nil {
		b.Fatal(err)
	}
	if s.writes != b.N {
		b.Fatalf("forwarded %d of %d packets", s.writes, b.N)
	}
}
