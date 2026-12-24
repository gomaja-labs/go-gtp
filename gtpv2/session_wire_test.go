package gtpv2

import (
	"errors"
	"net"
	"sync"
	"testing"

	"github.com/gomaja-labs/go-gtp/gtpv2/ie"
	"github.com/gomaja-labs/go-gtp/gtpv2/message"
)

func TestSessionSingletonInstances(t *testing.T) {
	// TS 29.274 Tables 7.2.1-1/2 and §§7.7.9–7.7.10.
	c, _ := testConnection(t)
	imsi := "001010000000001"
	qos := ie.NewBearerQoS(1, 3, 1, 1, 100, 200, 30, 40)
	ctx := ie.NewBearerContext(
		ie.NewEPSBearerID(6).WithInstance(1), ie.NewEPSBearerID(5), ie.NewEPSBearerID(7),
		qos, ie.NewBearerQoS(0, 4, 0, 9, 0, 0, 0, 0).WithInstance(1),
		ie.NewFullyQualifiedTEID(1, 55, "192.0.2.1", ""), ie.NewFullyQualifiedTEID(1, 66, "192.0.2.2", ""),
		ie.NewFullyQualifiedTEID(1, 77, "192.0.2.3", "").WithInstance(8))
	s, err := c.ParseCreateSession(testPeer(), ie.NewIMSI(imsi), ie.NewIMSI("001010000000002"),
		ie.NewRATType(6), ie.NewRATType(1).WithInstance(1), ctx, ie.NewBearerContext(ie.NewEPSBearerID(8)),
		ie.NewAccessPointName("ignored").WithInstance(1), ie.NewAccessPointName("internet"),
		ie.NewFullyQualifiedTEID(c.localIfType, 99, "192.0.2.1", "").WithInstance(2))
	if err != nil {
		t.Fatal(err)
	}
	if s.IMSI != imsi || s.RATType != 6 || len(c.Sessions()) != 0 {
		t.Errorf("IMSI %s, RAT %d, registrations %d", s.IMSI, s.RATType, len(c.Sessions()))
	}
	br := s.GetDefaultBearer()
	if br.EBI != 5 || br.QCI != 1 || br.MBRDL != 200 || br.APN != "internet" {
		t.Errorf("unexpected default bearer %+v", br)
	}
	if id, err := br.GetTEID(1); err != nil || id != 55 {
		t.Errorf("TEID %d: %v", id, err)
	}
	if other, err := s.LookupBearerByEBI(8); err != nil || other.APN != "internet" {
		t.Errorf("second bearer: %+v %v", other, err)
	}
}

func TestSessionBearerARP(t *testing.T) {
	// TS 29.274 §8.15, octet 5.
	c, _ := testConnection(t)
	s, err := c.ParseCreateSession(testPeer(), ie.NewBearerContext(ie.NewBearerQoS(1, 3, 1, 1, 100, 200, 30, 40)))
	if err != nil {
		t.Fatal(err)
	}
	if b := s.GetDefaultBearer(); !b.PCI || !b.PVI || b.PL != 3 {
		t.Fatalf("ARP lost: %+v", b.QoSProfile)
	}
}

func TestEchoRecoveryException(t *testing.T) {
	// TS 29.274 §7.1.2 NOTE: even a missing mandatory IE requires an Echo Response.
	for _, input := range [][]byte{{0x40, 1, 0, 4, 0x12, 0x34, 0x56, 0}, {0x40, 1, 0, 9, 0x12, 0x34, 0x56, 0, 3, 0, 1, 1, 7}} {
		c, p := testConnection(t)
		c.processDatagram(testPeer(), input)
		c.processDatagram(testPeer(), input)
		if len(p.writes) != 2 {
			t.Fatalf("received %d responses for %x", len(p.writes), input)
		}
		for _, b := range p.writes {
			resp, err := message.ParseEchoResponse(b)
			if err != nil || resp.Sequence() != 0x123456 || resp.Recovery == nil || resp.Recovery.MustRecovery() != c.RestartCounter {
				t.Fatalf("response %x: %v", b, err)
			}
		}
	}
}

func TestCloseDuringPiggybackDispatch(t *testing.T) {
	c, _ := testConnection(t)
	c.DisableValidation()
	seq, err := c.SendMessageTo(message.NewCreateSessionRequest(0, 0), testPeer())
	if err != nil {
		t.Fatal(err)
	}
	c.AddHandler(message.MsgTypeCreateSessionResponse, func(c *Conn, _ net.Addr, _ message.Message) error { return c.Close() })
	c.AddHandler(message.MsgTypeCreateBearerRequest, func(*Conn, net.Addr, message.Message) error { t.Error("handled request after close"); return nil })
	resp := message.NewCreateSessionResponse(1, seq, ie.NewCause(16, 0, 0, 0, nil))
	resp.Piggybacked = message.NewCreateBearerRequest(1, 7)
	c.processDatagram(testPeer(), mustMarshal(t, resp))
	if len(c.received)+len(c.replayPeers) != 0 {
		t.Fatal("replay state recreated after Close")
	}
}

func TestUnmatchedResponsePreservesReplay(t *testing.T) {
	c, _ := testConnection(t)
	peer := testPeer()
	for seq := range uint32(maxReplayRequestsPerPeer) {
		req := message.NewEchoRequest(seq)
		if c.isDuplicateOrUnmatched(peer, req) {
			t.Fatal("unexpected duplicate")
		}
		c.cacheResponse(peer, req, []byte{1})
	}
	if !c.isDuplicateOrUnmatched(peer, message.NewContextResponse(0, 78)) {
		t.Fatal("accepted unmatched reply")
	}
	if !c.isDuplicateOrUnmatched(peer, message.NewEchoRequest(0)) {
		t.Fatal("unmatched response evicted answered request")
	}
}

func TestInitialSequenceOwnership(t *testing.T) {
	// TS 29.274 §7.6: initial sequences are unique per local UDP endpoint.
	c, p := testConnection(t)
	a, b := testPeer(), &net.UDPAddr{IP: net.IPv4(192, 0, 2, 3), Port: 2123}
	if err := c.SendRawTo(mustMarshal(t, message.NewEchoRequest(7, ie.NewRecovery(0))), a); err != nil {
		t.Fatal(err)
	}
	for _, peer := range []net.Addr{a, b} {
		if err := c.SendRawTo(mustMarshal(t, message.NewDeleteSessionRequest(1, 7)), peer); err == nil {
			t.Errorf("reused initial sequence to %s", peer)
		}
	}
	if err := c.SendRawTo(mustMarshal(t, message.NewEchoRequest(0x800007, ie.NewRecovery(0))), b); err == nil {
		t.Error("accepted command bit on Echo")
	}
	if len(p.writes) != 1 {
		t.Errorf("wrote %d datagrams", len(p.writes))
	}
	// A triggered Context Response uses the peer's sequence independently.
	if err := c.SendRawTo(mustMarshal(t, message.NewContextResponse(1, 7, ie.NewCause(16, 0, 0, 0, nil))), a); err != nil {
		t.Fatal(err)
	}
	if !c.matchReply(a, 7, message.MsgTypeContextAcknowledge) || !c.matchReply(a, 7, message.MsgTypeEchoResponse) {
		t.Fatal("lost reply key")
	}
}

func TestTransactionLimits(t *testing.T) {
	c, p := testConnection(t)
	a := testPeer()
	raw := mustMarshal(t, message.NewEchoRequest(1, ie.NewRecovery(0)))
	if err := c.SetTransactionLimits(1, 2*len(raw)); err != nil {
		t.Fatal(err)
	}
	if err := c.SendRawTo(raw, a); err != nil {
		t.Fatal(err)
	}
	second := mustMarshal(t, message.NewEchoRequest(2, ie.NewRecovery(0)))
	if err := c.SendRawTo(second, a); !errors.Is(err, ErrTransactionLimit) {
		t.Fatal(err)
	}
	if err := c.SetTransactionLimits(2, len(raw)); err != nil {
		t.Fatal(err)
	}
	if err := c.SendRawTo(second, a); !errors.Is(err, ErrTransactionLimit) {
		t.Fatal(err)
	}
	if len(p.writes) != 1 || !c.matchReply(a, 1, message.MsgTypeEchoResponse) {
		t.Fatal("admission disturbed active request")
	}
	if err := c.SendRawTo(second, a); err != nil {
		t.Fatal(err)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if c.pendingCount != 0 || c.pendingBytes != 0 {
		t.Fatal("retained outstanding transaction budget")
	}
}

func TestDialReservesReader(t *testing.T) {
	peer := udpServer(t, nil)
	c, err := Dial(t.Context(), &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)}, peer.LocalAddr(), IFTypeS11MMEGTPC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	c.mu.Lock()
	serving := c.serving
	c.mu.Unlock()
	if !serving {
		t.Fatal("Dial returned before reserving the socket reader")
	}
}

func TestPDNUnknownGroupInstance(t *testing.T) {
	// TS 29.274 Table 7.3.6-2 and §7.7.9.
	extra := ie.NewBearerContext().WithInstance(1)
	if err := validateGrouped(message.MsgTypeContextResponse, []*ie.IE{extra}, true); err != nil {
		t.Errorf("unexpected group treated as mandatory: %v", err)
	}
	if err := validateGrouped(message.MsgTypeContextResponse, []*ie.IE{ie.NewBearerContext()}, true); err == nil {
		t.Error("accepted empty bearer instance zero")
	}
}

func TestNewSessionSharedSubscriber(t *testing.T) {
	sub := &Subscriber{IMSI: "001010000000001"}
	var wg sync.WaitGroup
	sessions := make([]*Session, 8)
	for i := range sessions {
		wg.Go(func() {
			sessions[i] = NewSession(nil, sub)
		})
	}
	wg.Wait()
	if sub.Location != nil {
		t.Error("constructor changed caller's subscriber")
	}
	for i, s := range sessions {
		if s.Location == nil || s.IMSI != sub.IMSI || i > 0 && s.Location == sessions[i-1].Location {
			t.Fatal("missing or shared session location")
		}
	}
}

func TestRequestAndCommandSequenceSpaces(t *testing.T) {
	// TS 29.274 §7.6: the MSB differentiates independent initial sequences.
	c, _ := testConnection(t)
	a := testPeer()
	for _, m := range []message.Message{message.NewEchoRequest(1, ie.NewRecovery(0)), message.NewModifyBearerCommand(1, 0x800001)} {
		if err := c.SendRawTo(mustMarshal(t, m), a); err != nil {
			t.Fatal(err)
		}
	}
	if !c.matchReply(a, 1, message.MsgTypeEchoResponse) || c.IncSequence() != 2 {
		t.Fatal("Echo completion freed outstanding command")
	}
	if !c.matchReply(a, 0x800001, message.MsgTypeModifyBearerFailureIndication) || len(c.sequenceOwners) != 0 || c.pendingCount != 0 {
		t.Fatal("command completion left an outstanding sequence")
	}
}
