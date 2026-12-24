package gtpv2

import (
	"errors"
	"net"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/gomaja-labs/go-gtp/gtpv2/ie"
	"github.com/gomaja-labs/go-gtp/gtpv2/message"
)

func TestSenderTEIDOwnership(t *testing.T) {
	c, p := testConnection(t)
	reserve := func() *ie.IE {
		t.Helper()
		i := c.NewSenderFTEID("192.0.2.1", "")
		if i == nil || i.MustTEID() == 0 {
			t.Fatal("reservation failed")
		}
		return i
	}
	check := func(want int) {
		t.Helper()
		if len(c.reservedTEIDs) != want || len(c.reservedByIE) != want {
			t.Fatalf("reservations %d/%d, want %d", len(c.reservedTEIDs), len(c.reservedByIE), want)
		}
	}
	a, b := reserve(), reserve()
	check(2)
	c.ReleaseReservedTEID(a.MustTEID())
	c.ReleaseReservedTEID(a.MustTEID())
	check(1)
	// A peer-supplied IE bearing the same number does not own the reservation.
	foreign := ie.NewFullyQualifiedTEID(11, b.MustTEID(), "192.0.2.2", "")
	for _, ies := range [][]*ie.IE{
		{ie.NewIMSI(""), reserve(), foreign},
		{reserve(), ie.NewIMSI("")},
	} {
		if _, err := c.ParseCreateSession(testPeer(), ies...); err == nil {
			t.Fatal("accepted invalid IMSI")
		}
	}
	check(1)
	if c.reservedTEIDs[b.MustTEID()] != b {
		t.Fatal("released another preparation's reservation")
	}
	p.hook = func([]byte) error { return net.ErrClosed }
	if _, _, err := c.CreateSession(testPeer(), reserve()); !errors.Is(err, net.ErrClosed) {
		t.Fatal(err)
	}
	if len(c.Sessions()) != 0 {
		t.Fatal("failed write retained registration")
	}
	check(1)
	s, err := c.ParseCreateSession(testPeer(), b, reserve())
	if err != nil {
		t.Fatal(err)
	}
	check(0)
	c.ReleaseReservedTEID(b.MustTEID())
	if got, err := c.GetSessionByTEID(b.MustTEID()); err != nil || got != s {
		t.Fatal("release removed a registered session")
	}
	reserve()
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	check(0)
	if c.NewSenderFTEID("192.0.2.1", "") != nil {
		t.Fatal("reservation after close")
	}
}

func TestSessionIndexesOnRemap(t *testing.T) {
	c, _ := testConnection(t)
	a, b, d := testSession("a"), testSession("a"), testSession("a")
	c.RegisterSession(1, a)
	c.RegisterSession(2, b)
	c.RegisterSession(3, d)
	snapshot := c.GetSessionsByIMSI("a")
	snapshot[0] = nil
	if _, err := c.GetSessionByIMSI("a"); !errors.Is(err, ErrAmbiguousIMSI) {
		t.Fatal(err)
	}
	c.RegisterSession(1, b)
	c.RemoveSession(a)
	if _, err := c.GetSessionByTEID(2); err == nil {
		t.Fatal("stale TEID")
	}
	d.IMSI = "d"
	c.RegisterSession(4, d)
	if got, err := c.GetSessionByIMSI("a"); err != nil || got != b {
		t.Fatal("wrong PDN after replacement")
	}
	c.RemoveSessionByIMSI("a")
	if len(c.Sessions()) != 1 {
		t.Fatal("wrong session count")
	}
	if got, err := c.GetSessionByIMSI("d"); err != nil || got != d {
		t.Fatal("missing remapped subscriber")
	}
}

func TestConcurrentConnectionIndexes(t *testing.T) {
	c, _ := testConnection(t)
	if err := c.SetRetransmission(time.Hour, 0); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			s := testSession(strconv.Itoa(i))
			peer := testPeer()
			for j := range 100 {
				id := uint32(2*i + 1 + j%2)
				c.RegisterSession(id, s)
				if got, err := c.GetSessionByTEID(id); err != nil || got != s {
					t.Error("wrong TEID mapping")
					return
				}
				if got, err := c.GetSessionByIMSI(s.IMSI); err != nil || got != s {
					t.Error("wrong IMSI mapping")
					return
				}
				seq, err := c.EchoRequest(peer)
				if err != nil || !c.matchReply(peer, seq, message.MsgTypeEchoResponse) {
					t.Errorf("unmatched sequence %d: %v", seq, err)
					return
				}
			}
			c.RemoveSession(s)
		})
	}
	wg.Wait()
	if len(c.transactions)+len(c.sequenceOwners)+len(c.sessions)+len(c.sessionsByTEID)+len(c.sessionsByIMSI) != 0 {
		t.Fatal("leaked index entries")
	}
}

func TestReplyIndexEndpointAndWrap(t *testing.T) {
	c, _ := testConnection(t)
	a := testPeer()
	b := &net.UDPAddr{IP: net.IP{192, 0, 2, 2}, Port: 2123}
	// TS 29.274 §7.6: use distinct initial sequences on one Conn.
	for seq, peer := range []net.Addr{b, a} {
		if err := c.SendRawTo(mustMarshal(t, message.NewEchoRequest(uint32(seq), ie.NewRecovery(0))), peer); err != nil {
			t.Fatal(err)
		}
	}
	if c.matchReply(b, 0, message.MsgTypeModifyBearerResponse) || !c.matchReply(a, 42, message.MsgTypeVersionNotSupportedIndication) {
		t.Fatal("wrong reply match")
	}
	c.sequence = 0x7fffff
	if c.IncSequence() != 1 {
		t.Fatal("reused outstanding sequence")
	}
	if !c.matchReply(&net.UDPAddr{IP: net.IPv4(192, 0, 2, 2), Port: 2123}, 0, message.MsgTypeEchoResponse) {
		t.Fatal("VNSI affected another endpoint")
	}
	c.sequence = 0x7fffff
	if c.IncSequence() != 0 {
		t.Fatal("sequence ownership not released")
	}
}

func TestCreateSessionSenderOnWire(t *testing.T) {
	c := udpServer(t, nil)
	peer := udpPeer(t)
	first := c.NewSenderFTEID("127.0.0.1", "")
	second := c.NewSenderFTEID("127.0.0.1", "")
	other := ie.NewFullyQualifiedTEID(c.localIfType, 0, "127.0.0.2", "").WithInstance(1)
	s, seq, err := c.CreateSession(peer.LocalAddr(), first, second, other)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := readUDP(t, peer)
	req, err := message.ParseCreateSessionRequest(raw)
	if err != nil {
		t.Fatal(err)
	}
	if req.Sequence() != seq || req.SenderFTEIDC == nil || req.SenderFTEIDC.MustTEID() != first.MustTEID() {
		t.Fatalf("unexpected sender or sequence in %x", raw)
	}
	wire := req.SenderFTEIDC.MustTEID()
	c.ReleaseReservedTEID(wire)
	got, err := s.GetTEID(c.localIfType)
	if err != nil || got != wire {
		t.Fatalf("session TEID %d, advertised %d: %v", got, wire, err)
	}
	if registered, err := c.GetSessionByTEID(wire); err != nil || registered != s {
		t.Fatalf("advertised TEID %d missing from index: %v", wire, err)
	}
	c.sessionMu.RLock()
	defer c.sessionMu.RUnlock()
	if len(c.reservedByIE) != 0 || len(c.reservedTEIDs) != 0 || len(c.sessionsByTEID) != 1 {
		t.Fatal("expected only the advertised session and no reservations")
	}
}
