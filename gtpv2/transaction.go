// Copyright 2026 go-gtp authors. All rights reserved.
// Use of this source code is governed by a MIT-style license that can be
// found in the LICENSE file.

package gtpv2

import (
	"container/list"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"time"

	"github.com/gomaja-labs/go-gtp/gtpv2/message"
)

// UDP keys include the port and IPv6 zone. Normalize mapped IPv4 addresses
// so a packet read back from the socket matches the caller's address.
type endpoint struct {
	udp   netip.AddrPort
	other string
}

func endpointOf(peer net.Addr) endpoint {
	if addr, ok := peer.(*net.UDPAddr); ok {
		ap := addr.AddrPort()
		return endpoint{udp: netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port())}
	}
	return endpoint{other: peer.String()}
}

type replyKey struct {
	seq uint32
	typ uint8
}

type transaction struct {
	endpoint endpoint
	seq      uint32
	typ      uint8
	payload  []byte
	peer     net.Addr
	expected []uint8
	attempts int
	interval time.Duration
	retries  int
	timer    *time.Timer
}
type requestKey struct {
	peer string
	seq  uint32
	typ  uint8
}
type receivedRequest struct {
	acceptedPrimary bool
	key             requestKey
	payload         []byte
	expires         time.Time
	order, answered *list.Element
}

type replayPeer struct {
	ip       string
	requests list.List
	answered list.List
	order    *list.Element
}

const (
	maxReplayPeers           = 64
	maxReplayRequestsPerPeer = 64
)

// SetReplayWindow sets retention for future incoming requests, independently of
// local retry settings. Configure it to cover the longest peer retry window
// (TS 29.274 §7.6 permits per-procedure timers). The default is three minutes.
// The cache holds at most 64 peer IPs and 64 requests per IP, including ports.
// At capacity the oldest answered request of that peer is evicted; unanswered
// requests are protected. New peer IPs replace the least recently used peer.
// Replay protection therefore lasts until expiry or capacity eviction.
func (c *Conn) SetReplayWindow(window time.Duration) error {
	if c == nil {
		return net.ErrClosed
	}
	if window <= 0 {
		return errors.New("invalid replay window")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.replayWindow = window
	return nil
}

// SendRawTo validates and sends an encoded request, preserving its sequence and
// bytes while registering the same reply correlation/retries as SendMessageTo.
// The caller must assign a unique sequence (and set the MSB for commands,
// TS 29.274 §7.6). Unregistered WriteTo requests cannot receive replies.
func (c *Conn) SendRawTo(payload []byte, addr net.Addr) error {
	if c == nil {
		return net.ErrClosed
	}
	msg, err := message.Parse(payload)
	if err != nil {
		return err
	}
	if err := msg.GetHeader().PiggybackError; err != nil {
		return err
	}
	if isCommand(msg.MessageType()) && msg.Sequence()&0x800000 == 0 {
		return message.ErrInvalidSequence
	}
	return c.sendReliable(msg, payload, addr)
}

// TransactionError reports a failed or invalid exchange to the application.
type TransactionError struct {
	Peer        net.Addr
	Sequence    uint32
	MessageType uint8
	Err         error
}

func (e *TransactionError) Error() string {
	return fmt.Sprintf("GTP transaction peer %v sequence %d type %d: %v", e.Peer, e.Sequence, e.MessageType, e.Err)
}
func (e *TransactionError) Unwrap() error { return e.Err }

// SetErrorHandler installs the callback for failed transfers and invalid replies.
// It may run on a timer goroutine and must return promptly. A nil callback logs errors.
func (c *Conn) SetErrorHandler(handler func(error)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.errorHandler = handler
}
func (c *Conn) reportError(err error) {
	c.mu.Lock()
	handler := c.errorHandler
	c.mu.Unlock()
	if handler != nil {
		handler(err)
	} else {
		logf("%v", err)
	}
}

// SetRetransmission configures T3-RESPONSE and N3-REQUESTS for future exchanges.
// retries is the number of retransmissions after the original send.
// TS 29.274 §7.6 leaves these values implementation dependent; defaults are 3s and 3.
func (c *Conn) SetRetransmission(interval time.Duration, retries int) error {
	if interval <= 0 || retries < 0 {
		return errors.New("invalid retransmission interval or retry count")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.retransmitInterval, c.retransmitRetries = interval, retries
	return nil
}

func peerIP(addr net.Addr) string {
	if addr == nil {
		return ""
	}
	if udp, ok := addr.(*net.UDPAddr); ok {
		return udp.IP.String() + "%" + udp.Zone
	}
	host, _, err := net.SplitHostPort(addr.String())
	if err == nil {
		return host
	}
	return addr.String()
}
func sameEndpoint(a, b net.Addr) bool {
	return a != nil && b != nil && endpointOf(a) == endpointOf(b)
}

func copyAddr(addr net.Addr) net.Addr {
	if udp, ok := addr.(*net.UDPAddr); ok {
		cp := *udp
		cp.IP = append(net.IP(nil), udp.IP...)
		return &cp
	}
	return addr
}
func isCommand(typ uint8) bool {
	return typ == message.MsgTypeModifyBearerCommand || typ == message.MsgTypeDeleteBearerCommand || typ == message.MsgTypeBearerResourceCommand
}

// TS 29.274 Table 6.1-1 and §4.2.5: Initial/Triggered/Triggered Reply pairs.
var replies = map[uint8][]uint8{
	message.MsgTypeEchoRequest:                   {message.MsgTypeEchoResponse},
	message.MsgTypeCreateSessionRequest:          {message.MsgTypeCreateSessionResponse},
	message.MsgTypeModifyBearerRequest:           {message.MsgTypeModifyBearerResponse},
	message.MsgTypeDeleteSessionRequest:          {message.MsgTypeDeleteSessionResponse},
	message.MsgTypeCreateBearerRequest:           {message.MsgTypeCreateBearerResponse},
	message.MsgTypeUpdateBearerRequest:           {message.MsgTypeUpdateBearerResponse},
	message.MsgTypeDeleteBearerRequest:           {message.MsgTypeDeleteBearerResponse},
	message.MsgTypeModifyBearerCommand:           {message.MsgTypeUpdateBearerRequest, message.MsgTypeModifyBearerFailureIndication},
	message.MsgTypeDeleteBearerCommand:           {message.MsgTypeDeleteBearerRequest, message.MsgTypeDeleteBearerFailureIndication},
	message.MsgTypeBearerResourceCommand:         {message.MsgTypeCreateBearerRequest, message.MsgTypeUpdateBearerRequest, message.MsgTypeDeleteBearerRequest, message.MsgTypeBearerResourceFailureIndication},
	message.MsgTypeContextRequest:                {message.MsgTypeContextResponse},
	message.MsgTypeContextResponse:               {message.MsgTypeContextAcknowledge},
	message.MsgTypeReleaseAccessBearersRequest:   {message.MsgTypeReleaseAccessBearersResponse},
	message.MsgTypeModifyAccessBearersRequest:    {message.MsgTypeModifyAccessBearersResponse},
	message.MsgTypeDeletePDNConnectionSetRequest: {message.MsgTypeDeletePDNConnectionSetResponse},
	message.MsgTypeUpdatePDNConnectionSetRequest: {message.MsgTypeUpdatePDNConnectionSetResponse},
	message.MsgTypePGWRestartNotification:        {message.MsgTypePGWRestartNotificationAcknowledge},
	message.MsgTypeDetachNotification:            {message.MsgTypeDetachAcknowledge},
	message.MsgTypeResumeNotification:            {message.MsgTypeResumeAcknowledge},
	message.MsgTypeSuspendNotification:           {message.MsgTypeSuspendAcknowledge},
	message.MsgTypeChangeNotificationRequest:     {message.MsgTypeChangeNotificationResponse},
	message.MsgTypeDownlinkDataNotification:      {message.MsgTypeDownlinkDataNotificationAcknowledge},
}

// A command can trigger a request, which is also valid as an initial
// message. Only its failure indications are unconditional replies.
var replyTypes = func() [256]bool {
	types := [256]bool{
		message.MsgTypeVersionNotSupportedIndication:   true,
		message.MsgTypeModifyBearerFailureIndication:   true,
		message.MsgTypeDeleteBearerFailureIndication:   true,
		message.MsgTypeBearerResourceFailureIndication: true,
	}
	for initial, expected := range replies {
		if !isCommand(initial) {
			for _, typ := range expected {
				types[typ] = true
			}
		}
	}
	return types
}()

func isReply(typ uint8) bool { return replyTypes[typ] }

func (c *Conn) sendReliable(msg message.Message, payload []byte, addr net.Addr) error {
	if addr == nil {
		return errors.New("nil peer address")
	}
	// TS 29.274 §§5.5.1, 7.6: both permitted piggyback pairs start with
	// a response. Only the secondary request expects a reply, and its retry
	// must include the complete original datagram.
	if piggy := msg.GetHeader().Piggybacked; piggy != nil {
		msg = piggy
	}
	expected := replies[msg.MessageType()]
	// A rejected Context Response does not expect an acknowledgement (§7.3.7).
	if len(expected) == 0 || msg.MessageType() == message.MsgTypeContextResponse && rejectionCause(msg) {
		_, err := c.WriteTo(payload, addr)
		return err
	}
	tx := &transaction{
		endpoint: endpointOf(addr),
		seq:      msg.Sequence(),
		typ:      msg.MessageType(),
		peer:     copyAddr(addr),
		expected: expected,
		payload:  append([]byte(nil), payload...),
	}
	// A loopback reply can arrive before WriteTo returns.
	if err := c.registerTransaction(tx); err != nil {
		return err
	}
	_, err := c.WriteTo(payload, addr)
	c.finishWrite(tx, err)
	return err
}

func (c *Conn) registerTransaction(tx *transaction) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	select {
	case <-c.closeCh:
		return net.ErrClosed
	default:
	}
	// Index each possible reply. A command can have several outcomes, but
	// only one of them can complete the transaction (TS 29.274 §7.6).
	pending := c.transactions[tx.endpoint]
	for _, typ := range tx.expected {
		if pending[replyKey{tx.seq, typ}] != nil {
			return errors.New("transaction already outstanding")
		}
	}
	if pending == nil {
		pending = make(map[replyKey]*transaction)
		c.transactions[tx.endpoint] = pending
	}
	tx.interval, tx.retries = c.retransmitInterval, c.retransmitRetries
	for _, typ := range tx.expected {
		pending[replyKey{tx.seq, typ}] = tx
	}
	c.sequenceOwners[tx.seq&0x7fffff]++
	return nil
}

func (c *Conn) outstandingLocked(tx *transaction) bool {
	return c.transactions[tx.endpoint][replyKey{tx.seq, tx.expected[0]}] == tx
}

// removeTransactionLocked is the single exit for a live transaction. A nil
// timer means that the initial socket write has not returned yet.
func (c *Conn) removeTransactionLocked(tx *transaction) {
	if tx.timer != nil {
		tx.timer.Stop()
	}
	pending := c.transactions[tx.endpoint]
	for _, typ := range tx.expected {
		delete(pending, replyKey{tx.seq, typ})
	}
	if len(pending) == 0 {
		delete(c.transactions, tx.endpoint)
	}
	seq := tx.seq & 0x7fffff
	c.sequenceOwners[seq]--
	if c.sequenceOwners[seq] == 0 {
		delete(c.sequenceOwners, seq)
	}
}

// TS 29.274 §7.6: start T3-RESPONSE only after transmission. A reply,
// Close or sequence reuse during the write must not rearm the old timer.
func (c *Conn) finishWrite(tx *transaction, err error) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.outstandingLocked(tx) {
		return false
	}
	if err != nil {
		c.removeTransactionLocked(tx)
		return true
	}
	tx.timer = time.AfterFunc(tx.interval, func() { c.retry(tx) })
	return true
}

func (c *Conn) retry(tx *transaction) {
	c.mu.Lock()
	if !c.outstandingLocked(tx) {
		c.mu.Unlock()
		return
	}
	if tx.attempts == tx.retries {
		c.removeTransactionLocked(tx)
		c.mu.Unlock()
		c.reportError(&TransactionError{tx.peer, tx.seq, tx.typ, ErrTimeout})
		return
	}
	tx.attempts++
	c.mu.Unlock()
	_, err := c.WriteTo(tx.payload, tx.peer)
	if c.finishWrite(tx, err) && err != nil {
		c.reportError(&TransactionError{tx.peer, tx.seq, tx.typ, err})
	}
}

func (c *Conn) matchReply(peer net.Addr, seq uint32, typ uint8) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.matchReplyLocked(peer, seq, typ)
}

func (c *Conn) matchReplyLocked(peer net.Addr, seq uint32, typ uint8) bool {
	if peer == nil {
		return false
	}
	pending := c.transactions[endpointOf(peer)]
	// TS 29.274 §5.3: ignore VNSI's sequence and stop all exchanges
	// to this endpoint. Removing a transaction deletes all of its reply keys.
	if typ == message.MsgTypeVersionNotSupportedIndication {
		matched := len(pending) > 0
		for _, tx := range pending {
			c.removeTransactionLocked(tx)
		}
		return matched
	}
	// TS 29.274 §§4.2.1.2, 7.6: match the endpoint, sequence and reply type.
	tx := pending[replyKey{seq, typ}]
	if tx == nil {
		return false
	}
	c.removeTransactionLocked(tx)
	return true
}

// replayPeerLocked expires entries in arrival order, never scanning the cache.
func (c *Conn) replayPeerLocked(peer net.Addr, now time.Time) *replayPeer {
	ip := peerIP(peer)
	p := c.replayPeers[ip]
	if p == nil {
		if len(c.replayPeers) == maxReplayPeers {
			oldest := c.replayPeerOrder.Front().Value.(*replayPeer)
			for oldest.requests.Len() != 0 {
				c.removeReplayLocked(oldest, oldest.requests.Front().Value.(*receivedRequest))
			}
			c.replayPeerOrder.Remove(oldest.order)
			delete(c.replayPeers, oldest.ip)
		}
		p = &replayPeer{ip: ip}
		p.order = c.replayPeerOrder.PushBack(p)
		c.replayPeers[ip] = p
	} else {
		c.replayPeerOrder.MoveToBack(p.order)
	}
	for p.requests.Len() != 0 {
		r := p.requests.Front().Value.(*receivedRequest)
		if now.Before(r.expires) {
			break
		}
		c.removeReplayLocked(p, r)
	}
	return p
}

func (c *Conn) removeReplayLocked(p *replayPeer, r *receivedRequest) {
	delete(c.received, r.key)
	p.requests.Remove(r.order)
	if r.answered != nil {
		p.answered.Remove(r.answered)
	}
}

func (c *Conn) isDuplicateOrUnmatched(peer net.Addr, msg message.Message) bool {
	if peer == nil {
		return true
	}
	typ := msg.MessageType()
	var key requestKey
	c.mu.Lock()
	var p *replayPeer
	if len(replies[typ]) != 0 {
		key = requestKey{peer.String(), msg.Sequence(), typ}
		p = c.replayPeerLocked(peer, time.Now())
		if prev := c.received[key]; prev != nil {
			payload := append([]byte(nil), prev.payload...)
			c.mu.Unlock()
			if len(payload) != 0 {
				if _, err := c.WriteTo(payload, peer); err != nil {
					logf("replaying GTP response: %v", err)
				}
			}
			return true
		}
		if p.requests.Len() == maxReplayRequestsPerPeer {
			// Never complete a command if its triggered request cannot be admitted.
			if p.answered.Len() == 0 {
				c.mu.Unlock()
				return true
			}
			c.removeReplayLocked(p, p.answered.Front().Value.(*receivedRequest))
		}
	}
	matched := false
	if isReply(typ) || msg.Sequence()&0x800000 != 0 {
		matched = c.matchReplyLocked(peer, msg.Sequence(), typ)
	}
	if isReply(typ) && !matched {
		c.mu.Unlock()
		return true
	}
	if p != nil {
		r := &receivedRequest{key: key, expires: time.Now().Add(c.replayWindow)}
		c.insertReplayLocked(p, r)
	}
	c.mu.Unlock()
	return false
}

func (c *Conn) cacheResponse(peer net.Addr, received message.Message, payload []byte) {
	key := requestKey{peer.String(), received.Sequence(), received.MessageType()}
	c.mu.Lock()
	defer c.mu.Unlock()
	if prev := c.received[key]; prev != nil {
		// UDP payloads are bounded; one peer can retain at most 64 datagrams.
		if len(payload) > 65535 {
			return
		}
		prev.payload = append([]byte(nil), payload...)
		if prev.answered == nil {
			prev.answered = c.replayPeers[peerIP(peer)].answered.PushBack(prev)
		}
	}
}

// insertReplayLocked preserves expiration order even if SetReplayWindow changes.
func (c *Conn) insertReplayLocked(p *replayPeer, r *receivedRequest) {
	at := p.requests.Back()
	for at != nil && at.Value.(*receivedRequest).expires.After(r.expires) {
		at = at.Prev()
	}
	if at == nil {
		r.order = p.requests.PushFront(r)
	} else {
		r.order = p.requests.InsertAfter(r, at)
	}
	c.received[r.key] = r
}

// acceptedPrimary remembers successful establishment so retransmission of a
// piggybacked datagram can replay the dedicated reply without repeating the
// primary handler (TS 29.274 §§7.6, 7.7.0). It shares all replay cache bounds.
func (c *Conn) acceptedPrimary(peer net.Addr, msg message.Message, remember bool) bool {
	if peer == nil || msg.MessageType() != message.MsgTypeCreateSessionResponse && msg.MessageType() != message.MsgTypeCreateBearerResponse {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	p := c.replayPeerLocked(peer, time.Now())
	key := requestKey{peer.String(), msg.Sequence(), msg.MessageType()}
	r := c.received[key]
	if remember && r == nil {
		if p.requests.Len() == maxReplayRequestsPerPeer {
			if p.answered.Len() == 0 {
				return false
			}
			c.removeReplayLocked(p, p.answered.Front().Value.(*receivedRequest))
		}
		r = &receivedRequest{key: key, expires: time.Now().Add(c.replayWindow), acceptedPrimary: true}
		c.insertReplayLocked(p, r)
		r.answered = p.answered.PushBack(r)
	}
	return r != nil && r.acceptedPrimary
}
