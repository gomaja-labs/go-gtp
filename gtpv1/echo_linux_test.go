package gtpv1

import (
	"net"
	"testing"

	"github.com/gomaja-labs/go-gtp/gtpv1/message"
)

func TestEchoDualStackWildcardSource(t *testing.T) {
	sock, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv6unspecified})
	if err != nil {
		t.Fatal(err)
	}
	u := serveUDP(t, sock, nil)
	local := u.LocalAddr().(*net.UDPAddr)
	if local.IP.To4() != nil || !local.IP.IsUnspecified() {
		t.Skipf("IPv6 wildcard unavailable: %v", local)
	}

	// TS 29.281 §§4.4.2.2, 4.4.3.2. The default IPv4 route back to
	// 127.0.0.1 would pick the wrong source for a request to 127.0.0.2.
	for _, tc := range []struct{ network, peer, target string }{
		{"udp4", "127.0.0.1", "127.0.0.2"},
		{"udp6", "::1", "::1"},
	} {
		t.Run(tc.network, func(t *testing.T) {
			peer, err := net.ListenUDP(tc.network, &net.UDPAddr{IP: net.ParseIP(tc.peer)})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = peer.Close() }()
			dst := &net.UDPAddr{IP: net.ParseIP(tc.target), Port: local.Port}
			sendUDP(t, peer, dst, message.NewEchoRequest(0x1234))
			res, from := readUDP(t, peer)
			if res.MessageType() != message.MsgTypeEchoResponse || res.Sequence() != 0x1234 || !from.IP.Equal(dst.IP) || from.Port != dst.Port {
				t.Fatalf("got %v from %v, want Echo Response 0x1234 from %v", res, from, dst)
			}
		})
	}
}
