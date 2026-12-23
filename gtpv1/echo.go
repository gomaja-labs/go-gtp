package gtpv1

import (
	"errors"
	"net"
	"time"

	"github.com/gomaja-labs/go-gtp/gtpv1/ie"
	"github.com/gomaja-labs/go-gtp/gtpv1/message"
)

// Use the same response window as DialUPlane for these single-shot probes.
const echoResponseWindow = 5 * time.Second

// Keep the sequence cursor through two minimum probe intervals (TS 29.281
// §7.2.1) so a late duplicate cannot immediately match a new probe.
const echoIdleTimeout = 2 * time.Minute

type echoPath struct {
	idle    *time.Timer
	last    uint16
	pending map[uint16]*echoProbe
}

type echoProbe struct{ timer *time.Timer }

// EchoRequest sends one probe. Callers schedule new probes at least 60 seconds
// apart on each path (TS 29.281 §7.2.1). Use SendEchoRequest to get its sequence.
func (u *UPlaneConn) EchoRequest(raddr net.Addr) error {
	_, err := u.SendEchoRequest(raddr)
	return err
}

// SendEchoRequest sends one Echo Request and returns its sequence. While serving,
// only matching replies received within five seconds reach the Echo Response
// handler. This helper does not retransmit or schedule periodic probes.
func (u *UPlaneConn) SendEchoRequest(raddr net.Addr) (uint16, error) {
	if u == nil || raddr == nil {
		return 0, ErrInvalidConnection
	}
	peer := raddr.String()
	u.mu.Lock()
	if u.echoPaths == nil {
		u.mu.Unlock()
		return 0, ErrInvalidConnection
	}
	select {
	case <-u.closeCh:
		u.mu.Unlock()
		return 0, net.ErrClosed
	default:
	}
	path := u.echoPaths[peer]
	if path == nil {
		path = &echoPath{pending: make(map[uint16]*echoProbe)}
		u.echoPaths[peer] = path
	} else if path.idle != nil {
		path.idle.Stop()
		path.idle = nil
	}
	// TS 29.281 §§4.3.1, 11: wrap at 16 bits and skip outstanding probes.
	if len(path.pending) == 1<<16 {
		u.mu.Unlock()
		return 0, errors.New("all GTP-U Echo sequences are outstanding")
	}
	path.last++
	for path.pending[path.last] != nil {
		path.last++
	}
	seq := path.last
	probe := &echoProbe{}
	path.pending[seq] = probe
	u.mu.Unlock()

	b, err := message.NewEchoRequest(seq).Marshal()
	if err == nil {
		_, err = u.WriteTo(b, raddr)
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if path.pending[seq] == probe {
		if err != nil {
			u.removeEchoLocked(peer, path, seq)
		} else {
			probe.timer = time.AfterFunc(echoResponseWindow, func() {
				u.mu.Lock()
				defer u.mu.Unlock()
				if path.pending[seq] == probe {
					u.removeEchoLocked(peer, path, seq)
				}
			})
		}
	}
	return seq, err
}

// TS 29.281 §11: a response completes exactly one request on its path.
func (u *UPlaneConn) completeEcho(peer net.Addr, seq uint16) bool {
	if peer == nil {
		return false
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	key := peer.String()
	path := u.echoPaths[key]
	if path == nil {
		return false
	}
	probe := path.pending[seq]
	if probe == nil {
		return false
	}
	if probe.timer != nil {
		probe.timer.Stop()
	}
	u.removeEchoLocked(key, path, seq)
	return true
}

// removeEchoLocked starts a cooldown only after the last outstanding probe.
func (u *UPlaneConn) removeEchoLocked(peer string, path *echoPath, seq uint16) {
	delete(path.pending, seq)
	if len(path.pending) != 0 {
		return
	}
	var idle *time.Timer
	idle = time.AfterFunc(echoIdleTimeout, func() {
		u.mu.Lock()
		defer u.mu.Unlock()
		// Stop may race with an already scheduled callback.
		if u.echoPaths[peer] == path && path.idle == idle {
			delete(u.echoPaths, peer)
		}
	})
	path.idle = idle
}

// EchoResponse sends a legacy sequence-zero response. Use EchoResponseTo
// when replying to a request with an arbitrary sequence.
func (u *UPlaneConn) EchoResponse(raddr net.Addr) error {
	return u.sendEchoResponse(raddr, 0, nil)
}

// EchoResponseTo replies with the request sequence and uses the received
// destination IP as the source when available (TS 29.281 §§4.3.1, 4.4.3.2).
func (u *UPlaneConn) EchoResponseTo(raddr net.Addr, req *message.EchoRequest) error {
	if req == nil || req.Header == nil {
		return message.ErrInvalidLength
	}
	return u.sendEchoResponse(raddr, req.Sequence(), req.LocalIP)
}

func (u *UPlaneConn) sendEchoResponse(raddr net.Addr, seq uint16, src net.IP) error {
	b, err := message.NewEchoResponse(seq, ie.NewRecovery(0)).Marshal()
	if err != nil {
		return err
	}
	_, err = u.writePacket(b, raddr, src)
	return err
}
