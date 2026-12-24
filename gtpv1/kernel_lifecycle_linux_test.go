package gtpv1

import (
	"errors"
	"fmt"
	"net"
	"os"
	"testing"

	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"
)

func TestKernelTunnelLifecycle(t *testing.T) {
	name := fmt.Sprintf("gtptest%d", os.Getpid())
	u := NewUPlaneConn(&net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	defer func() { _ = u.Close() }()
	if err := u.EnableKernelGTP(name, RoleGGSN); err != nil {
		if errors.Is(err, unix.EPERM) || errors.Is(err, unix.EOPNOTSUPP) {
			t.Skipf("kernel GTP or NET_ADMIN unavailable: %v", err)
		}
		t.Fatal(err)
	}
	peer, ms := net.IPv4(127, 0, 0, 2), net.IPv4(192, 0, 2, 1)
	id := u.NewFTEID(0, "127.0.0.1", "").MustTEID()
	if err := u.AddTunnel(peer, ms, 2, id); err != nil {
		t.Fatal(err)
	}
	if err := u.AddTunnelOverride(peer, ms, 2, 0); err == nil {
		t.Fatal("overrode tunnel with zero local TEID")
	}
	check := func(want uint32) {
		t.Helper()
		pdp, err := netlink.GTPPDPByMSAddress(u.Link, ms)
		if err != nil || pdp == nil || pdp.ITEI != want {
			t.Fatalf("expected %d, got %+v: %v", want, pdp, err)
		}
	}
	check(id)
	next := u.NewFTEID(0, "127.0.0.1", "").MustTEID()
	if err := u.AddTunnelOverride(peer, ms, 4, next); err != nil {
		t.Fatal(err)
	}
	check(next)
	if _, ok := u.iteiMap.syncMap.Load(id); ok {
		t.Fatal("replaced TEID retained")
	}
	if err := u.DelTunnelByMSAddress(ms); err != nil {
		t.Fatal(err)
	}
	if err := u.AddTunnel(peer, ms, 2, 1); err != nil {
		t.Fatal(err)
	}
	if _, ok := u.iteiMap.syncMap.Load(uint32(1)); !ok {
		t.Error("explicit TEID missing from allocator")
	}
	if err := u.DelTunnelByITEI(1); err != nil {
		t.Fatal(err)
	}
	if _, ok := u.iteiMap.syncMap.Load(uint32(1)); ok {
		t.Error("deleted TEID retained by allocator")
	}
	if err := u.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := net.InterfaceByName(name); err == nil {
		t.Fatal("GTP link retained after Close")
	}
	for _, err := range []error{u.AddTunnel(peer, ms, 2, 1), u.AddTunnelOverride(peer, ms, 2, 1), u.DelTunnelByITEI(1), u.DelTunnelByMSAddress(ms)} {
		if !errors.Is(err, net.ErrClosed) {
			t.Errorf("after Close: %v", err)
		}
	}
}
