package ie

import "testing"

func BenchmarkBearerContext(b *testing.B) {
	i := NewBearerContext(NewEPSBearerID(5), NewFullyQualifiedTEID(0, 123, "192.0.2.1", "2001:db8::1"), NewBearerQoS(1, 2, 1, 9, 0, 0, 0, 0))
	wire, err := i.Marshal()
	if err != nil {
		b.Fatal(err)
	}
	b.Run("Parse", func(b *testing.B) {
		for b.Loop() {
			if _, err := Parse(wire); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("MarshalTo", func(b *testing.B) {
		for b.Loop() {
			if err := i.MarshalTo(wire); err != nil {
				b.Fatal(err)
			}
		}
	})
}
