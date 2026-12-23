package message

import (
	"bytes"
	"testing"

	"github.com/gomaja-labs/go-gtp/gtpv1/ie"
)

func TestEchoResponseShiftedOverlap(t *testing.T) {
	wire := []byte{0x32, 2, 0, 6, 0, 0, 0, 0, 0, 1, 0, 0, ie.Recovery, 7}
	n := len(wire)
	for shift := 1 - n; shift < n; shift++ {
		buf := make([]byte, 3*n)
		src := buf[n : 2*n]
		copy(src, wire)
		msg, err := ParseEchoResponse(src)
		if err != nil {
			t.Fatal(err)
		}
		dst := buf[n+shift : 2*n+shift]
		if err := msg.MarshalTo(dst); err != nil || !bytes.Equal(dst, wire) {
			t.Errorf("shift %d: %x, %v", shift, dst, err)
		}
	}
	// A constructed message can borrow bytes outside Header.Payload.
	dst := make([]byte, n)
	msg := NewEchoResponse(1, ie.NewRecovery(7))
	dst[0] = 7
	msg.Recovery.Payload = dst[:1]
	if err := msg.MarshalTo(dst); err != nil || !bytes.Equal(dst, wire) {
		t.Fatalf("borrowed recovery: %x, %v", dst, err)
	}
	msg, err := ParseEchoResponse(wire)
	if err != nil {
		t.Fatal(err)
	}
	if got := testing.AllocsPerRun(100, func() {
		if err := msg.MarshalTo(dst); err != nil {
			t.Fatal(err)
		}
	}); got != 0 {
		t.Fatalf("disjoint MarshalTo: %v allocations", got)
	}
}

func TestShiftedHeaderAndIEOverlap(t *testing.T) {
	ext := NewExtensionHeader(ExtHeaderTypeUDPPort, []byte{0x12, 0x34}, 0)
	h := NewHeaderWithExtensionHeaders(0x32, MsgTypeEchoResponse, 0, 1, []byte{ie.Recovery, 7}, ext)
	wire, err := h.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	for _, shift := range []int{1, 4, len(wire) - 1} {
		buf := make([]byte, len(wire)+shift)
		copy(buf, wire)
		parsed, err := ParseHeader(buf[:len(wire)])
		if err != nil {
			t.Fatal(err)
		}
		if err := parsed.MarshalTo(buf[shift:]); err != nil || !bytes.Equal(buf[shift:], wire) {
			t.Fatalf("shift %d: %x, %v", shift, buf[shift:], err)
		}
	}
	// An extension may be the only source borrowed from the destination.
	dst := make([]byte, len(wire))
	copy(dst, ext.Content)
	ext.Content = dst[:2]
	if err := h.MarshalTo(dst); err != nil || !bytes.Equal(dst, wire) {
		t.Fatalf("borrowed extension: %x, %v", dst, err)
	}

	buf := []byte{ie.Recovery, 7, 0}
	recovery, err := ie.Parse(buf[:2])
	if err != nil {
		t.Fatal(err)
	}
	if err := recovery.MarshalTo(buf[1:]); err != nil || !bytes.Equal(buf[1:], []byte{ie.Recovery, 7}) {
		t.Fatalf("shifted IE: %x, %v", buf[1:], err)
	}
}

func TestExtensionHeaderShiftedOverlap(t *testing.T) {
	wire := []byte{2, 1, 2, 3, 4, 5, 6, ExtHeaderTypeUDPPort}
	for _, shift := range []int{-1, 0, 1} {
		buf := make([]byte, len(wire)+2)
		copy(buf[1:], wire)
		ext := &ExtensionHeader{Type: ExtHeaderTypeRANContainer}
		if err := ext.UnmarshalBinary(buf[1 : 1+len(wire)]); err != nil {
			t.Fatal(err)
		}
		dst := buf[1+shift : 1+shift+len(wire)]
		if err := ext.MarshalTo(dst); err != nil || !bytes.Equal(dst, wire) {
			t.Errorf("shift %d: %x, %v", shift, dst, err)
		}
	}
	// The borrowed bytes can also occupy the future padding.
	dst := bytes.Repeat([]byte{0xff}, 8)
	copy(dst[4:], []byte{1, 2, 3})
	ext := NewExtensionHeader(ExtHeaderTypeRANContainer, dst[4:7], 0)
	if err := ext.MarshalTo(dst); err != nil || !bytes.Equal(dst, []byte{2, 1, 2, 3, 0, 0, 0, 0}) {
		t.Fatalf("borrowed padding: %x, %v", dst, err)
	}
}

func BenchmarkExtensionHeaderMarshalTo(b *testing.B) {
	ext := NewExtensionHeader(ExtHeaderTypeUDPPort, []byte{0x12, 0x34}, 0)
	dst := make([]byte, ext.MarshalLen())
	for b.Loop() {
		if err := ext.MarshalTo(dst); err != nil {
			b.Fatal(err)
		}
	}
}
