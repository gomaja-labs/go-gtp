package message

import "testing"

func BenchmarkPDPContext(b *testing.B) {
	m := NewCreatePDPContextRequest(1, 1, mandatoryCreateIEs()...)
	buf, err := m.Marshal()
	if err != nil {
		b.Fatal(err)
	}
	b.Run("MarshalTo", func(b *testing.B) {
		for b.Loop() {
			if err := m.MarshalTo(buf); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("Parse", func(b *testing.B) {
		for b.Loop() {
			if _, err := ParseCreatePDPContextRequest(buf); err != nil {
				b.Fatal(err)
			}
		}
	})
}
