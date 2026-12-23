package gtpv1

import (
	"context"
	"errors"
	"net"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gomaja-labs/go-gtp/gtpv1/ie"
	"github.com/gomaja-labs/go-gtp/gtpv1/message"
)

func TestEchoCorrelationOnWire(t *testing.T) {
	const probes = 16
	delivered := make(chan uint16, 2*probes)
	u := serveUDP(t, listenUDP(t, "127.0.0.1", 0), func(u *UPlaneConn) {
		u.AddHandler(message.MsgTypeEchoResponse, func(_ Conn, _ net.Addr, m message.Message) error { delivered <- m.Sequence(); return nil })
	})
	peer := listenUDP(t, "127.0.0.1", 0)
	var wg sync.WaitGroup
	for range probes {
		wg.Go(func() {
			if err := u.EchoRequest(peer.LocalAddr()); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	seen := make(map[uint16]bool)
	for range probes {
		req, _ := readUDP(t, peer)
		seq := req.Sequence()
		if req.MessageType() != message.MsgTypeEchoRequest || !req.GetHeader().HasSequence() || seq == 0 || seq > probes || seen[seq] {
			t.Fatalf("invalid or duplicate request: %v", req)
		}
		seen[seq] = true
	}
	// No other endpoint can consume this path's outstanding sequence.
	if err := u.handleMessage(u.LocalAddr(), message.NewEchoResponse(1, ie.NewRecovery(0))); err != nil {
		t.Fatal(err)
	}
	for seq := uint16(probes); seq > 0; seq-- {
		res := message.NewEchoResponse(seq, ie.NewRecovery(0))
		sendUDP(t, peer, u.LocalAddr(), res)
		sendUDP(t, peer, u.LocalAddr(), res)
		select {
		case got := <-delivered:
			if got != seq {
				t.Fatalf("got %d, want %d", got, seq)
			}
		case <-time.After(time.Second):
			t.Fatal("reply lost")
		}
	}
	// The request is a barrier for the final duplicate on the same socket.
	sendUDP(t, peer, u.LocalAddr(), message.NewEchoRequest(0xbeef))
	reply, _ := readUDP(t, peer)
	if reply.Sequence() != 0xbeef || len(delivered) != 0 {
		t.Fatal("duplicate response delivered")
	}
	if err := u.EchoResponseTo(peer.LocalAddr(), message.NewEchoRequest(0x8123)); err != nil {
		t.Fatal(err)
	}
	if err := u.EchoResponse(peer.LocalAddr()); err != nil {
		t.Fatal(err)
	}
	for _, want := range []uint16{0x8123, 0} {
		res, _ := readUDP(t, peer)
		if res.MessageType() != message.MsgTypeEchoResponse || !res.GetHeader().HasSequence() || res.Sequence() != want {
			t.Fatalf("wrong Echo Response: %v", res)
		}
	}
	if err := u.EchoResponseTo(peer.LocalAddr(), nil); err == nil {
		t.Fatal("nil request accepted")
	}
}

type echoSocket struct {
	pktConn
	closed chan struct{}
}

func (p *echoSocket) WriteToWithDSCPECN(b []byte, _ net.Addr, _ int) (int, error) { return len(b), nil }
func (p *echoSocket) ReadFrom([]byte) (int, net.Addr, error) {
	<-p.closed
	return 0, nil, net.ErrClosed
}
func (p *echoSocket) Close() error { close(p.closed); return nil }

func TestEchoLifecycle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		u := NewUPlaneConn(nil)
		u.pktConn = &echoSocket{closed: make(chan struct{})}
		a := &net.UDPAddr{IP: net.IPv4(192, 0, 2, 1), Port: 2152}
		b := &net.UDPAddr{IP: net.IPv4(192, 0, 2, 2), Port: 2152}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		stopped := make(chan error, 1)
		go func() { stopped <- u.serve(ctx) }()
		synctest.Wait()
		send := func(addr net.Addr, want uint16) {
			t.Helper()
			if seq, err := u.SendEchoRequest(addr); err != nil || seq != want {
				t.Fatalf("sequence %d, want %d: %v", seq, want, err)
			}
		}
		send(a, 1)
		send(b, 1)
		u.mu.Lock()
		u.echoPaths[a.String()].last = 0xffff
		u.mu.Unlock()
		send(a, 0)
		send(a, 2)
		if !u.completeEcho(b, 1) || u.completeEcho(b, 1) {
			t.Fatal("duplicate completion")
		}
		time.Sleep(echoResponseWindow)
		synctest.Wait()
		if u.completeEcho(a, 1) {
			t.Fatal("expired probe matched")
		}
		u.mu.Lock()
		u.echoPaths[a.String()].last = 0
		u.mu.Unlock()
		send(a, 1)
		cancel()
		if err := <-stopped; err != nil {
			t.Fatal(err)
		}
		for range 3 {
			if err := u.Close(); err != nil {
				t.Fatal(err)
			}
		}
		if len(u.echoPaths) != 0 {
			t.Fatal("outstanding probes after close")
		}
		if err := u.EchoRequest(a); !errors.Is(err, net.ErrClosed) {
			t.Fatal(err)
		}
	})
}

func TestManualEchoWildcardSource(t *testing.T) {
	requireDestinationAddresses(t, "udp4")
	alias, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 2)})
	if err != nil {
		t.Skipf("second loopback address unavailable: %v", err)
	}
	if err := alias.Close(); err != nil {
		t.Fatal(err)
	}
	type request struct {
		peer net.Addr
		msg  *message.EchoRequest
	}
	requests := make(chan request, 2)
	u := serveUDP(t, listenUDP(t, "0.0.0.0", 0), func(u *UPlaneConn) {
		u.AddHandler(message.MsgTypeEchoRequest, func(_ Conn, peer net.Addr, m message.Message) error {
			requests <- request{peer, m.(*message.EchoRequest)}
			return nil
		})
	})
	sender := listenUDP(t, "127.0.0.1", 0)
	// Retain both requests from the same peer and reply in reverse order.
	var pending [2]request
	for j := range pending {
		dst := &net.UDPAddr{IP: net.IPv4(127, 0, 0, byte(j+1)), Port: u.LocalAddr().(*net.UDPAddr).Port}
		sendUDP(t, sender, dst, message.NewEchoRequest(0x1234))
		select {
		case pending[j] = <-requests:
		case <-time.After(time.Second):
			t.Fatal("manual handler did not receive request")
		}
	}
	for _, reply := range []struct {
		name string
		send func(net.Addr, *message.EchoRequest) error
	}{
		{"EchoResponseTo", u.EchoResponseTo},
		{"RespondTo", func(peer net.Addr, req *message.EchoRequest) error {
			return u.RespondTo(peer, req, message.NewEchoResponse(0, ie.NewRecovery(0)))
		}},
	} {
		t.Run(reply.name, func(t *testing.T) {
			for j := len(pending) - 1; j >= 0; j-- {
				r := pending[j]
				if err := reply.send(r.peer, r.msg); err != nil {
					t.Fatal(err)
				}
				m, from := readUDP(t, sender)
				if m.MessageType() != message.MsgTypeEchoResponse || m.Sequence() != 0x1234 || !from.IP.Equal(net.IPv4(127, 0, 0, byte(j+1))) {
					t.Fatalf("wrong manual echo response for 127.0.0.%d: %v from %v", j+1, m, from)
				}
			}
		})
	}
}

func TestEchoIdlePaths(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		u := NewUPlaneConn(nil)
		defer func() { _ = u.Close() }()
		a := &net.UDPAddr{IP: net.IPv4(192, 0, 2, 1), Port: 2152}
		if _, err := u.SendEchoRequest(a); !errors.Is(err, net.ErrClosed) {
			t.Fatalf("missing socket: %v", err)
		}
		u.pktConn = &echoSocket{closed: make(chan struct{})}
		for port := 1; port <= 100; port++ {
			peer := &net.UDPAddr{IP: a.IP, Port: port}
			if err := u.EchoRequest(peer); err != nil {
				t.Fatal(err)
			}
			if port%2 == 0 && !u.completeEcho(peer, 1) {
				t.Fatal("missing probe")
			}
		}
		checkPaths := func(want int, retained net.Addr) {
			t.Helper()
			synctest.Wait()
			u.mu.Lock()
			defer u.mu.Unlock()
			if len(u.echoPaths) != want {
				t.Fatalf("retained %d paths, want %d", len(u.echoPaths), want)
			}
			if retained != nil && u.echoPaths[retained.String()] == nil {
				t.Fatalf("lost sequence history for %s", retained)
			}
		}
		time.Sleep(echoIdleTimeout - time.Second)
		checkPaths(101, a)
		peer := &net.UDPAddr{IP: a.IP, Port: 2}
		u.mu.Lock()
		idle := u.echoPaths[peer.String()].idle
		u.mu.Unlock()
		seq, err := u.SendEchoRequest(peer)
		if idle == nil || idle.Stop() {
			t.Fatal("resuming a path must cancel its idle timer")
		}
		if err != nil || seq != 2 || u.completeEcho(peer, 1) {
			t.Fatalf("reused a recent sequence: %d, %v", seq, err)
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if !u.completeEcho(peer, seq) {
			t.Fatal("idle timer deleted an active path")
		}
		checkPaths(51, peer) // The 50 expired probes entered cooldown five seconds later.
		time.Sleep(echoResponseWindow)
		checkPaths(1, peer)
		time.Sleep(echoIdleTimeout - echoResponseWindow)
		checkPaths(0, nil)
	})
}

func TestSendEchoRequestInvalidConnection(t *testing.T) {
	peer := &net.UDPAddr{IP: net.IPv4(192, 0, 2, 1), Port: 2152}
	for _, u := range []*UPlaneConn{{}, nil} {
		if seq, err := u.SendEchoRequest(peer); seq != 0 || !errors.Is(err, ErrInvalidConnection) {
			t.Fatalf("SendEchoRequest = (%d, %v), want (0, ErrInvalidConnection)", seq, err)
		}
	}
}
