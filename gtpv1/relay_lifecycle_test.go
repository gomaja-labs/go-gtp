package gtpv1

import (
	"net"
	"testing"
)

func TestRelayOwnershipAndClose(t *testing.T) {
	u := NewUPlaneConn(nil)
	defer func() { _ = u.Close() }()
	addr := &net.UDPAddr{IP: net.IP{192, 0, 2, 1}, Port: 2152}
	// TS 29.281 §5.1 permits peer TEID zero, but forbids assigning it locally.
	if err := u.RelayTo(u, 0, 1, addr); err == nil {
		t.Error("assigned zero local TEID")
	}
	i := u.NewFTEID(0, "192.0.2.1", "")
	id := i.MustTEID()
	if err := u.RelayTo(u, id, 0, addr); err != nil {
		t.Fatal(err)
	}
	addr.IP[3] = 3
	addr.Port++
	if got := u.relayMap[id].addr.String(); got != "192.0.2.1:2152" {
		t.Errorf("borrowed mutable endpoint %s", got)
	}
	if err := u.Close(); err != nil {
		t.Fatal(err)
	}
	if len(u.relayMap) > 0 {
		t.Error("relay retained")
	}
	if _, ok := u.iteiMap.syncMap.Load(id); ok {
		t.Error("reservation retained")
	}
	if u.NewFTEID(0, "192.0.2.1", "") != nil {
		t.Error("reserved after close")
	}
}
