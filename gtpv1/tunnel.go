// Copyright 2019-2024 go-gtp authors. All rights reserved.
// Use of this source code is governed by a MIT-style license that can be
// found in the LICENSE file.

package gtpv1

import (
	"errors"
	"net"
)

type peer struct {
	teid    uint32
	addr    net.Addr
	srcConn *UPlaneConn
}

// RelayTo relays T-PDU type of packet to peer node(specified by raddr) from the UPlaneConn given.
//
// By using this, owner of UPlaneConn won't be able to Read and Write the packets that has teidIn.
func (u *UPlaneConn) RelayTo(c *UPlaneConn, teidIn, teidOut uint32, raddr net.Addr) error {
	if u == nil || c == nil || raddr == nil {
		return ErrInvalidConnection
	}
	if teidIn == 0 {
		// TS 29.281 §5.1: only a peer's TEID may be zero.
		return errors.New("zero local GTP-U TEID")
	}
	if udp, ok := raddr.(*net.UDPAddr); ok {
		if udp == nil {
			return ErrInvalidConnection
		}
		addr := *udp
		addr.IP = append(net.IP(nil), udp.IP...)
		raddr = &addr
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	select {
	case <-u.closeCh:
		return net.ErrClosed
	default:
	}
	if u.KernelGTP.enabled {
		return errors.New("cannot call RelayTo when using Kernel GTP-U")
	}

	if u.relayMap == nil {
		u.relayMap = map[uint32]*peer{}
	}
	u.relayMap[teidIn] = &peer{teid: teidOut, addr: raddr, srcConn: c}
	return nil
}

// CloseRelay stops relaying T-PDU from a conn to conn.
func (u *UPlaneConn) CloseRelay(teidIn uint32) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	select {
	case <-u.closeCh:
		return net.ErrClosed
	default:
	}
	if u.KernelGTP.enabled {
		return errors.New("cannot call CloseRelay when using Kernel GTP-U")
	}

	delete(u.relayMap, teidIn)

	u.iteiMap.delete(teidIn)
	return nil
}
