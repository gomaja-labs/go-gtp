package message

import (
	"testing"

	"github.com/gomaja-labs/go-gtp/gtpv2/ie"
)

func BenchmarkControlCodec(b *testing.B) {
	for _, m := range []Message{
		NewEchoRequest(1, ie.NewRecovery(0)),
		NewCreateSessionRequest(0, 1, ie.NewIMSI("001010000000001"), ie.NewRATType(6), ie.NewBearerContext(ie.NewEPSBearerID(5))),
	} {
		b.Run(m.MessageTypeName(), func(b *testing.B) {
			buf := make([]byte, m.MarshalLen())
			for b.Loop() {
				if err := m.MarshalTo(buf); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
	b.Run("GroupedIE", func(b *testing.B) {
		ebi, qos := ie.NewEPSBearerID(5), ie.NewBearerQoS(1, 2, 1, 9, 100, 200, 300, 400)
		for b.Loop() {
			if err := ie.NewBearerContext(ebi, qos).Err(); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("Header", func(b *testing.B) {
		buf, err := NewEchoRequest(1, ie.NewRecovery(0)).Marshal()
		if err != nil {
			b.Fatal(err)
		}
		var h Header
		for b.Loop() {
			if err := h.UnmarshalBinary(buf); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkSessionCodec(b *testing.B) {
	cause := ie.NewCause(16, 0, 0, 0, nil)
	ebi := ie.NewEPSBearerID(5)
	fteid := ie.NewFullyQualifiedTEID(10, 123, "192.0.2.1", "2001:db8::1")
	for _, m := range []Message{
		NewCreateSessionRequest(0, 1, ie.NewIMSI("001010000000001"), ie.NewRATType(6), fteid, ie.NewAccessPointName("internet"), ie.NewBearerContext(ebi, ie.NewBearerQoS(1, 2, 1, 9, 0, 0, 0, 0))),
		NewCreateSessionResponse(1, 1, cause, ie.NewFullyQualifiedTEID(11, 456, "192.0.2.2", ""), ie.NewBearerContext(ebi, cause)),
	} {
		wire := make([]byte, m.MarshalLen())
		if err := m.MarshalTo(wire); err != nil {
			b.Fatal(err)
		}
		b.Run(m.MessageTypeName()+"/Parse", func(b *testing.B) {
			for b.Loop() {
				if _, err := Parse(wire); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run(m.MessageTypeName()+"/MarshalTo", func(b *testing.B) {
			for b.Loop() {
				if err := m.MarshalTo(wire); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
