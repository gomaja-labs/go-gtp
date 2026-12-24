package message_test

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/gomaja-labs/go-gtp/gtpv2/ie"
	"github.com/gomaja-labs/go-gtp/gtpv2/message"
)

// FuzzRoundTrip: decoding and encoding must never panic. When a tolerated
// received message also meets the stricter send rules, encoding must stabilize.
func FuzzRoundTrip(f *testing.F) {
	f.Add([]byte{0x48, 0x20, 0x00, 0x08, 0, 0, 0, 0, 0, 0, 1, 0})
	for typ := 0; typ < 256; typ++ {
		flags, size := byte(0x48), 12
		if typ >= 1 && typ <= 3 {
			flags, size = 0x40, 8
		}
		b := make([]byte, size)
		b[0], b[1] = flags, byte(typ)
		binary.BigEndian.PutUint16(b[2:4], uint16(size-4))
		f.Add(b)
		b = append(b, 250, 0, 1, 0, 0x42)
		binary.BigEndian.PutUint16(b[2:4], uint16(len(b)-4))
		f.Add(b)
	}
	f.Add([]byte{0x58, 33, 0, 8, 0, 0, 0, 0, 0, 0, 1, 0, 0x48, 95, 0, 8, 0, 0, 0, 0, 0, 0, 2, 0})
	f.Fuzz(func(t *testing.T, b []byte) {
		m, err := message.Parse(b)
		if err != nil {
			return
		}
		out := make([]byte, m.MarshalLen())
		if err := m.MarshalTo(out); err != nil {
			// TS 29.274 §§7.1.2, 7.7.1, 7.7.9 permit receiving erroneous
			// IEs which may not be transmitted. Unit tests check these policies.
			return
		}
		m2, err := message.Parse(out)
		if err != nil {
			t.Fatalf("re-parse of own output failed: %v\nin:  % x\nout: % x", err, b, out)
		}
		out2 := make([]byte, m2.MarshalLen())
		if err := m2.MarshalTo(out2); err != nil {
			t.Fatalf("re-marshal failed: %v", err)
		}
		if !bytes.Equal(out, out2) {
			t.Fatalf("unstable encoding\nin:   % x\nout1: % x\nout2: % x", b, out, out2)
		}
	})
}

// TS 29.274 §5.5.1 assigns separate lengths and sequences to the two messages.
func FuzzPiggyback(f *testing.F) {
	f.Add(false, uint32(0xffffff), uint32(1), uint32(0x12345678), byte(0))
	f.Add(true, uint32(0), uint32(0x7fffff), uint32(1), byte(15))
	f.Fuzz(func(t *testing.T, bearer bool, seq, second, teid uint32, priority byte) {
		firstType, nextType := message.MsgTypeCreateSessionResponse, message.MsgTypeCreateBearerRequest
		if bearer {
			firstType, nextType = message.MsgTypeCreateBearerResponse, message.MsgTypeModifyBearerRequest
		}
		first := message.NewHeader(0x48, firstType, teid, seq&0xffffff, []byte{2, 0, 2, 0, 16, 0})
		first.Piggybacked = message.NewGeneric(nextType, teid, second&0xffffff, ie.NewBearerContext(ie.NewEPSBearerID(5)))
		if err := first.SetMessagePriority(priority & 15); err != nil {
			t.Fatal(err)
		}
		wire, err := first.Marshal()
		if err != nil {
			t.Fatal(err)
		}
		m, err := message.Parse(wire)
		if err != nil {
			t.Fatal(err)
		}
		h := m.GetHeader()
		if h.PiggybackError != nil || h.Piggybacked == nil || h.Piggybacked.Sequence() != second&0xffffff || h.Length != 14 || h.MessagePriority() != priority&15 {
			t.Fatalf("pair: %v, %v", h, h.PiggybackError)
		}
		out := make([]byte, m.MarshalLen())
		if err := m.MarshalTo(out); err != nil || !bytes.Equal(wire, out) {
			t.Fatalf("pair: %x -> %x (%v)", wire, out, err)
		}
	})
}
