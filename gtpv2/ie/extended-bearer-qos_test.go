package ie_test

import (
	"bytes"
	"errors"
	"testing"

	"github.com/gomaja-labs/go-gtp/gtpv2/ie"
)

func TestExtendedBearerQoS(t *testing.T) {
	// TS 29.274 Figure 8.155-1 and Table 7.2.1-2.
	base, ext := ie.NewGBRBearerQoS(1, 2, 1, 1, 0xffffffffff, 2000, 1, 1001)
	wire, err := ext.Marshal()
	want := []byte{224, 0, 20, 0, 0xff, 0xff, 0xff, 0xff, 0xff, 0, 0, 0, 7, 0xd0, 0, 0, 0, 0, 1, 0, 0, 0, 3, 0xe9}
	if err != nil || !bytes.Equal(wire, want) || ext.Name() != "ExtendedBearerQoS" {
		t.Fatalf("IE 224: %x %v", wire, err)
	}
	if base.MustMBRForUplink() != 1099511628 || base.MustMBRForDownlink() != 2 || base.MustGBRForUplink() != 1 || base.MustGBRForDownlink() != 2 {
		t.Fatalf("rounded rates: %x", base.Payload)
	}
	context := ie.NewBearerContext(base, ie.NewExtendedBearerQoS(2, 2, 2, 2).WithInstance(1), ext)
	b, err := context.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := ie.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	f, err := decoded.ExtendedBearerQoS()
	if err != nil || f.MaximumBitRateForUplink != 0xffffffffff || f.MaximumBitRateForDownlink != 2000 || f.GuaranteedBitRateForUplink != 1 || f.GuaranteedBitRateForDownlink != 1001 {
		t.Fatalf("rate fields %+v: %v", f, err)
	}
	_, exact := ie.NewGBRBearerQoS(0, 1, 0, 1, 2000, 3000, 1000, 1000)
	if exact != nil {
		t.Fatal("unnecessary extension")
	}
	if _, err := ie.NewExtendedBearerQoS(0, 0, 0, 1<<40).Marshal(); err == nil {
		t.Fatal("40-bit overflow")
	}
	for size := range 20 {
		if _, err := ie.New(224, 0, make([]byte, size)).ExtendedBearerQoS(); !errors.Is(err, ie.ErrInvalidLength) {
			t.Fatalf("size %d: %v", size, err)
		}
	}
}
