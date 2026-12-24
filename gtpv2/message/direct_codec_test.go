package message

import (
	"bytes"
	"testing"

	"github.com/gomaja-labs/go-gtp/gtpv2/ie"
)

func TestDirectMarshalOwnership(t *testing.T) {
	for _, msg := range []Message{
		NewEchoRequest(1, ie.NewRecovery(1), ie.NewNodeFeatures(2)),
		NewEchoResponse(2, ie.NewRecovery(3)),
		NewCreateSessionResponse(1, 3, ie.NewCause(16, 0, 0, 0, nil), ie.NewBearerContext(ie.NewEPSBearerID(5))),
		NewCreateSessionRequest(1, 3, ie.NewBearerContext(nil, ie.NewEPSBearerID(5))),
	} {
		t.Run(msg.MessageTypeName(), func(t *testing.T) {
			want, err := Marshal(msg)
			if err != nil {
				t.Fatal(err)
			}
			buf := bytes.Repeat([]byte{0xff}, len(want)+8)
			if err := msg.MarshalTo(buf); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(buf[:len(want)], want) || !bytes.Equal(buf[len(want):], bytes.Repeat([]byte{0xff}, 8)) {
				t.Fatalf("incorrect destination: %x", buf)
			}
			clear(buf)
			if len(msg.GetHeader().Payload) != 0 {
				t.Fatal("encoder retained caller storage")
			}
			got, err := Marshal(msg)
			if err != nil || !bytes.Equal(got, want) {
				t.Fatalf("reused destination changed message: %x, %v", got, err)
			}
		})
	}
}

func TestDirectMarshalIntoReceivedBuffer(t *testing.T) {
	// The typed encoder puts Recovery first, ahead of the borrowed Node Features.
	wire := []byte{0x40, 1, 0, 14, 0, 0, 1, 0, ie.NodeFeatures, 0, 1, 0, 2, ie.Recovery, 0, 1, 0, 3}
	for _, shift := range []int{-1, 0, 1} {
		buf := make([]byte, len(wire)+2)
		copy(buf[1:], wire)
		msg, err := ParseEchoRequest(buf[1 : 1+len(wire)])
		if err != nil {
			t.Fatal(err)
		}
		dst := buf[1+shift : 1+shift+len(wire)]
		if err := msg.MarshalTo(dst); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(dst[8:], []byte{ie.Recovery, 0, 1, 0, 3, ie.NodeFeatures, 0, 1, 0, 2}) {
			t.Fatalf("shift %d corrupted borrowed IE: %x", shift, dst)
		}
	}
}

func TestDirectMarshalShiftedOverlap(t *testing.T) {
	for _, msg := range []Message{
		NewEchoRequest(1, ie.NewRecovery(3), ie.NewNodeFeatures(2)),
		NewEchoResponse(2, ie.NewRecovery(4), ie.NewNodeFeatures(2)),
		NewCreateSessionResponse(1, 3, ie.NewCause(16, 0, 0, 0, nil), ie.NewBearerContext(ie.NewEPSBearerID(5))),
		NewCreateSessionRequest(0, 3, ie.NewBearerContext(ie.NewEPSBearerID(5), ie.NewRecovery(3))),
	} {
		t.Run(msg.MessageTypeName(), func(t *testing.T) {
			wire, err := Marshal(msg)
			if err != nil {
				t.Fatal(err)
			}
			n := len(wire)
			for shift := 1 - n; shift < n; shift++ {
				buf := make([]byte, 3*n)
				src := buf[n : 2*n]
				copy(src, wire)
				m, err := Parse(src)
				if err != nil {
					t.Fatal(err)
				}
				dst := buf[n+shift : 2*n+shift]
				if err := m.MarshalTo(dst); err != nil || !bytes.Equal(dst, wire) {
					t.Errorf("shift %d: %x, %v", shift, dst, err)
				}
			}
			m, err := Parse(wire)
			if err != nil {
				t.Fatal(err)
			}
			dst := make([]byte, n)
			if got := testing.AllocsPerRun(100, func() {
				if err := m.MarshalTo(dst); err != nil {
					t.Fatal(err)
				}
			}); got != 0 {
				t.Fatalf("disjoint MarshalTo: %v allocations", got)
			}
		})
	}
}

func TestDirectMarshalDetachedPayload(t *testing.T) {
	for _, child := range []*ie.IE{ie.NewNodeFeatures(2), ie.NewEPSBearerID(5)} {
		var m Message
		if child.Type == ie.NodeFeatures {
			m = NewEchoRequest(1, ie.NewRecovery(3), child)
		} else {
			m = NewCreateSessionRequest(0, 1, ie.NewRATType(6), ie.NewBearerContext(child))
		}
		wire, err := Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		dst := make([]byte, len(wire))
		dst[12] = child.Payload[0]
		child.Payload = dst[12:13]
		if err := m.MarshalTo(dst); err != nil || !bytes.Equal(dst, wire) {
			t.Errorf("%s detached payload: %x, want %x, %v", m.MessageTypeName(), dst, wire, err)
		}
	}
}

func TestDirectGroupedIEOverlap(t *testing.T) {
	for _, i := range []*ie.IE{ie.NewRecovery(3), ie.NewBearerContext(ie.NewEPSBearerID(5), ie.NewRecovery(3))} {
		wire, err := i.Marshal()
		if err != nil {
			t.Fatal(err)
		}
		for _, replay := range []bool{false, true} {
			// Shift far enough for one child's prefix to clobber the next child.
			shift := min(6, len(wire)-1)
			buf := make([]byte, len(wire)+shift)
			copy(buf, wire)
			parsed, err := ie.Parse(buf[:len(wire)])
			if err != nil {
				t.Fatal(err)
			}
			dst := buf[shift:]
			if replay {
				err = parsed.MarshalToLossless(dst)
			} else {
				err = parsed.MarshalTo(dst)
			}
			if err != nil || !bytes.Equal(dst, wire) {
				t.Errorf("IE %d replay %v: %x, want %x, %v", i.Type, replay, dst, wire, err)
			}
		}
	}
}

func TestPiggybackBorrowedFromPrimary(t *testing.T) {
	ebi := ie.NewEPSBearerID(5)
	msg := NewCreateSessionResponse(1, 1)
	msg.Piggybacked = NewCreateBearerRequest(1, 2, ebi)
	wire, err := Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	dst := make([]byte, len(wire))
	dst[0] = 5
	ebi.Payload = dst[:1]
	if err := msg.MarshalTo(dst); err != nil || !bytes.Equal(dst, wire) {
		t.Fatalf("borrowed piggyback IE: %x, want %x, %v", dst, wire, err)
	}
}
