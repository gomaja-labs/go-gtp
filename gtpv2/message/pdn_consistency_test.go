package message

import (
	"errors"
	"testing"

	"github.com/gomaja-labs/go-gtp/gtpv2/ie"
)

func TestCreateSessionPDNConsistency(t *testing.T) {
	// TS 29.274 Table 7.2.1-1, PAA row. Both fields are present.
	paa := ie.NewPDNAddressAllocationDual("192.0.2.1", "2001:db8::1", 64)
	req := NewCreateSessionRequest(0, 1, ie.NewPDNType(1), paa)
	if _, err := req.Marshal(); err == nil {
		t.Error("encoded contradictory PDN types")
	}
	wire, err := NewGeneric(MsgTypeCreateSessionRequest, 0, 1, ie.NewPDNType(1), paa).Marshal()
	if err != nil {
		t.Fatal(err)
	}
	var bad *IEError
	if _, err := ParseCreateSessionRequest(wire); !errors.As(err, &bad) || bad.Type != ie.PDNAddressAllocation || bad.Cause != 69 {
		t.Errorf("inconsistent PAA: %v", err)
	}
	req.PDNType = ie.NewPDNType(3)
	wire, err = req.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseCreateSessionRequest(wire); err != nil {
		t.Fatal(err)
	}
}
