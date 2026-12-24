package message

import "testing"

func TestDownlinkNewIEFlags(t *testing.T) {
	// TS 38.415 V19.2.0 §5.5.2.1. The flags octet follows the optional
	// PPI, timestamp, QFI sequence and MBS QFI sequence fields.
	for _, tc := range []struct {
		name    string
		content []byte
		valid   bool
	}{
		{"missing flags", []byte{1, 9}, false},
		{"missing continuation", []byte{1, 9, 0x80, 0x80, 0x80, 0x80}, false},
		{"missing TTNB", []byte{1, 9, 3, 1, 2, 3}, false},
		{"burst and TTNB", []byte{1, 9, 3, 1, 2, 3, 4, 5, 0, 0}, true},
		{"PPI spare bits", []byte{0, 0x89, 0xe3, 0, 0, 0}, true},
		{"after timestamp", []byte{9, 9, 0, 0, 0, 0, 0, 0, 0, 0}, false},
		{"after sequence", []byte{5, 9, 1, 2, 3, 1}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := NewExtensionHeader(ExtHeaderTypePDUSessionContainer, tc.content, 0)
			if _, err := h.Marshal(); (err == nil) != tc.valid {
				t.Errorf("encode: %v", err)
			}
			wire := []byte{0x34, 255, 0, byte(6 + len(tc.content)), 0, 0, 0, 1, 0, 0, 0, 0x85, byte((2 + len(tc.content)) / 4)}
			wire = append(wire, tc.content...)
			wire = append(wire, 0)
			if _, err := ParseTPDU(wire); (err == nil) != tc.valid {
				t.Errorf("decode: %v", err)
			}
		})
	}
}
