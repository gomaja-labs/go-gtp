package message_test

import (
	"bytes"
	"encoding/hex"
	"testing"

	"github.com/gomaja-labs/go-gtp/gtpv1/message"
)

// FuzzRoundTrip: whatever Parse accepts must Marshal without panicking, and the
// re-marshalled bytes must parse back to an identical encoding (stability).
func FuzzRoundTrip(f *testing.F) {
	f.Add([]byte{0x48, 0x20, 0x00, 0x08, 0, 0, 0, 0, 0, 0, 1, 0})
	f.Fuzz(func(t *testing.T, b []byte) {
		m, err := message.Parse(b)
		if err != nil {
			return
		}
		out := make([]byte, m.MarshalLen())
		if err := m.MarshalTo(out); err != nil {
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

// FuzzGenericRoundTrip requires exact replay of every structurally accepted frame.
func FuzzGenericRoundTrip(f *testing.F) {
	for _, tc := range genericStructuralCases {
		b, err := hex.DecodeString(tc.wire)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		g, err := message.ParseGeneric(b)
		if err != nil {
			return
		}
		out, err := g.Marshal()
		if err != nil {
			t.Fatalf("Marshal accepted input: %v; in %x", err, b)
		}
		if !bytes.Equal(out, b) {
			t.Fatalf("changed frame: in %x; out %x", b, out)
		}
		if g.MarshalLen() != len(out) {
			t.Fatalf("MarshalLen %d; wrote %d", g.MarshalLen(), len(out))
		}
	})
}

// Exercise the E/S/PN block and complete chains on both planes (TS 29.281
// §§5.1–5.2 and TS 29.060 §6). Keep the chain linked as the corpus mutates.
func FuzzExtensionChain(f *testing.F) {
	f.Add(false, byte(3), []byte{0x85, 0x40, 0xc0, 0x81, 0x84, 0x82, 3}, []byte{0x45})
	f.Add(true, byte(2), []byte{1, 2}, []byte{})
	f.Fuzz(func(t *testing.T, control bool, flags byte, types, payload []byte) {
		if len(types) > 64 || len(payload) > 4096 {
			return
		}
		h := message.NewHeader(0x34|flags&3, message.MsgTypeTPDU, 1, 123, payload)
		if control {
			h = message.NewEchoRequest(123).Header
		}
		var chain []*message.ExtensionHeader
		for _, typ := range types {
			if typ == 0 {
				continue
			}
			content := []byte{0, 9}
			if typ == 0x82 || typ == 3 {
				content = []byte{1, 2, 3}
			}
			if len(chain) > 0 {
				chain[len(chain)-1].NextType = typ
			}
			chain = append(chain, message.NewExtensionHeader(typ, content, 0))
		}
		if err := h.AddExtensionHeaders(chain...); err != nil {
			t.Fatal(err)
		}
		wire, err := h.Marshal()
		if err != nil {
			t.Fatal(err)
		}
		m, err := message.Parse(wire)
		if err != nil {
			t.Fatal(err)
		}
		out := make([]byte, m.MarshalLen())
		if err := m.MarshalTo(out); err != nil || !bytes.Equal(wire, out) {
			t.Fatalf("chain %x: %x -> %x (%v)", types, wire, out, err)
		}
	})
}
