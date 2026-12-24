package gtpv1

import (
	"testing"

	"github.com/gomaja-labs/go-gtp/gtpv1/message"
)

func BenchmarkUserPlane(b *testing.B) {
	payload := make([]byte, 1400)
	b.Run("Encapsulate", func(b *testing.B) {
		for b.Loop() {
			Encapsulate(1, payload)
		}
	})
	for _, tc := range []struct {
		name string
		pdu  *message.TPDU
	}{
		{"Plain", Encapsulate(1, payload)},
		{"N3", EncapsulateWithExtensionHeader(1, payload, message.NewExtensionHeader(message.ExtHeaderTypePDUSessionContainer, []byte{0, 9}, 0))},
	} {
		wire, err := tc.pdu.Marshal()
		if err != nil {
			b.Fatal(err)
		}
		b.Run(tc.name+"/Parse", func(b *testing.B) {
			for b.Loop() {
				if _, err := message.Parse(wire); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run(tc.name+"/MarshalTo", func(b *testing.B) {
			for b.Loop() {
				if err := tc.pdu.MarshalTo(wire); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run(tc.name+"/Decapsulate", func(b *testing.B) {
			for b.Loop() {
				if _, _, err := Decapsulate(wire); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
