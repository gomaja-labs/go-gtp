// Copyright 2019-2024 go-gtp authors. All rights reserved.
// Use of this source code is governed by a MIT-style license that can be
// found in the LICENSE file.

package gtpv1

import (
	"errors"
	"fmt"
	"net"
	"syscall"
	"time"

	"github.com/vishvananda/netlink"
)

// Role is a role for Kernel GTP-U.
type Role int

// Role definitions.
const (
	RoleGGSN Role = iota
	RoleSGSN
)

// EnableKernelGTP enables Linux Kernel GTP-U.
// Note that this removes all the existing userland tunnels, and cannot be disabled while
// the program is working (at least at this moment).
//
// Using Kernel GTP-U is much more performant than userland, but requires root privilege.
// After enabled, users should add tunnels by AddTunnel func, and also add appropriate
// routing entries. For handling downlink traffic on P-GW, for example;
//
// ip route add <UE's IP> dev <devname> table <table ID>
// ip rule add from <SGi side of I/F> lookup <table ID>
//
// This let the traffic from SGi side of network I/F to be forwarded to GTP device,
// and if the UE's IP is known to Kernel GTP-U(by AddTunnel), it is encapsulated and
// forwarded to the peer(S-GW, in this case).
//
// Please see the examples/gw-tester for how each node handles routing from the program.
func (u *UPlaneConn) EnableKernelGTP(devname string, role Role) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	select {
	case <-u.closeCh:
		return net.ErrClosed
	default:
	}
	if u.KernelGTP.enabled {
		return errors.New("kernel GTP already enabled")
	}
	acquired := u.pktConn == nil
	success := false
	defer func() {
		if acquired && !success && u.pktConn != nil {
			_ = u.pktConn.Close()
			u.pktConn = nil
		}
	}()
	if u.pktConn == nil {
		var err error
		u.pktConn, err = newPktConn(u.laddr)
		if err != nil {
			return err
		}
	}

	err := withKernelSocket(u.pktConn, func(fd uintptr) error {
		// Linux drivers/net/gtp.c, gtp_encap_enable: a negative FD0
		// disables GTPv0. Zero would attach standard input as a socket.
		link := &netlink.GTP{LinkAttrs: netlink.LinkAttrs{Name: devname}, FD0: -1, FD1: int(fd), Role: int(role)}
		if err := configureKernelLink(link, kernelLinkOps{netlink.LinkAdd, netlink.LinkSetUp, netlink.LinkSetMTU, netlink.LinkDel}); err != nil {
			return err
		}
		u.KernelGTP.Link = link
		return nil
	})
	if err != nil {
		return err
	}
	success = true

	u.KernelGTP.enabled = true

	// remove relayed userland tunnels if exists
	u.relayMap = nil

	return nil
}

// AddTunnel adds a GTP-U tunnel with Linux Kernel GTP-U via netlink.
func (u *UPlaneConn) AddTunnel(peerIP, msIP net.IP, otei, itei uint32) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	if err := u.checkTunnel(itei); err != nil {
		return err
	}
	return u.addTunnel(peerIP, msIP, otei, itei)
}

// Caller holds u.mu. Check before any netlink lookup or replacement.
func (u *UPlaneConn) checkTunnel(itei uint32) error {
	select {
	case <-u.closeCh:
		return net.ErrClosed
	default:
	}
	if !u.KernelGTP.enabled {
		return errors.New("kernel GTP-U is not enabled")
	}
	if itei == 0 {
		// TS 29.281 §5.1: only a peer's TEID may be zero.
		return errors.New("zero local GTP-U TEID")
	}
	return nil
}

func (u *UPlaneConn) addTunnel(peerIP, msIP net.IP, otei, itei uint32) error {
	pdp := &netlink.PDP{
		Version:     1,
		PeerAddress: peerIP,
		MSAddress:   msIP,
		OTEI:        otei,
		ITEI:        itei,
	}
	if err := netlink.GTPPDPAdd(u.KernelGTP.Link, pdp); err != nil {
		return fmt.Errorf("failed to add tunnel for %s with %s: %w", msIP, peerIP, err)
	}
	// A caller can supply a local TEID without first using NewFTEID.
	// Keep live tunnels out of the allocator (TS 29.281 §5.1).
	u.iteiMap.tryStore(itei, time.Now())
	return nil
}

// AddTunnelOverride adds a GTP-U tunnel with Linux Kernel GTP-U via netlink.
// If there is already an existing tunnel that has the same msIP and/or incoming TEID,
// this deletes it before adding the tunnel.
func (u *UPlaneConn) AddTunnelOverride(peerIP, msIP net.IP, otei, itei uint32) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	if err := u.checkTunnel(itei); err != nil {
		return err
	}

	if pdp, _ := netlink.GTPPDPByMSAddress(u.KernelGTP.Link, msIP); pdp != nil {
		if err := netlink.GTPPDPDel(u.KernelGTP.Link, pdp); err != nil {
			return fmt.Errorf("failed to replace tunnel %d: %w", pdp.ITEI, err)
		}
		if pdp.ITEI != itei {
			u.iteiMap.delete(pdp.ITEI)
		}
	}
	if pdp, _ := netlink.GTPPDPByITEI(u.KernelGTP.Link, int(itei)); pdp != nil {
		if err := netlink.GTPPDPDel(u.KernelGTP.Link, pdp); err != nil {
			return fmt.Errorf("failed to replace tunnel %d: %w", itei, err)
		}
	}

	return u.addTunnel(peerIP, msIP, otei, itei)
}

// DelTunnelByITEI deletes a Linux Kernel GTP-U tunnel specified with the incoming TEID.
func (u *UPlaneConn) DelTunnelByITEI(itei uint32) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	if err := u.checkTunnel(itei); err != nil {
		return err
	}

	pdp, err := netlink.GTPPDPByITEI(u.KernelGTP.Link, int(itei))
	if err != nil {
		return fmt.Errorf("failed to delete tunnel with %d: %w", itei, err)
	}

	if err := netlink.GTPPDPDel(u.KernelGTP.Link, pdp); err != nil {
		return fmt.Errorf("failed to delete tunnel for %s: %w", pdp, err)
	}

	u.iteiMap.delete(itei)
	return nil
}

// DelTunnelByMSAddress deletes a Linux Kernel GTP-U tunnel specified with the subscriber's IP.
func (u *UPlaneConn) DelTunnelByMSAddress(msIP net.IP) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	select {
	case <-u.closeCh:
		return net.ErrClosed
	default:
	}
	if !u.KernelGTP.enabled {
		return errors.New("cannot call DelTunnel when not using Kernel GTP-U")
	}

	pdp, err := netlink.GTPPDPByMSAddress(u.KernelGTP.Link, msIP)
	if err != nil {
		return fmt.Errorf("failed to delete tunnel with %s: %w", msIP, err)
	}
	itei := pdp.ITEI

	if err := netlink.GTPPDPDel(u.KernelGTP.Link, pdp); err != nil {
		return fmt.Errorf("failed to delete tunnel for %s: %w", pdp, err)
	}

	u.iteiMap.delete(itei)
	return nil
}

type kernelLinkOps struct {
	add func(netlink.Link) error
	up  func(netlink.Link) error
	mtu func(netlink.Link, int) error
	del func(netlink.Link) error
}

func configureKernelLink(link *netlink.GTP, ops kernelLinkOps) error {
	if err := ops.add(link); err != nil {
		return fmt.Errorf("add device %s: %w", link.Name, err)
	}
	if err := ops.up(link); err != nil {
		return errors.Join(fmt.Errorf("set up device %s: %w", link.Name, err), ops.del(link))
	}
	if err := ops.mtu(link, 1500); err != nil {
		return errors.Join(fmt.Errorf("set MTU for device %s: %w", link.Name, err), ops.del(link))
	}
	return nil
}

// withKernelSocket keeps the descriptor valid without File/Fd, which changes
// O_NONBLOCK on the shared socket and defeats netpoll deadlines and Close.
func withKernelSocket(pc pktConn, configure func(uintptr) error) error {
	conn, ok := pc.(syscall.Conn)
	if !ok {
		return errors.New("packet connection does not expose a raw socket")
	}
	raw, err := conn.SyscallConn()
	if err != nil {
		return err
	}
	var configureErr error
	if err := raw.Control(func(fd uintptr) { configureErr = configure(fd) }); err != nil {
		return err
	}
	return configureErr
}
