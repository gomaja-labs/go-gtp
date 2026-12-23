package ie

import (
	"bytes"
	"net"
	"testing"
)

type fieldCodec interface {
	UnmarshalBinary([]byte) error
	MarshalTo([]byte) error
}

func TestFieldMarshalToShiftedOverlap(t *testing.T) {
	v6 := net.ParseIP("2001:db8::1")
	for _, tc := range []struct {
		name   string
		fields fieldCodec
		wire   []byte
	}{
		{"FTEIDv4", &FullyQualifiedTEIDFields{}, []byte{0x81, 0, 0, 0, 7, 192, 0, 2, 1}},
		{"FTEIDv6", &FullyQualifiedTEIDFields{}, append([]byte{0x41, 0, 0, 0, 7}, v6...)},
		{"FTEIDdual", &FullyQualifiedTEIDFields{}, append([]byte{0xc1, 0, 0, 0, 7, 192, 0, 2, 1}, v6...)},
		{"PAAdual", &PDNAddressAllocationFields{}, append(append([]byte{3, 64}, v6...), 192, 0, 2, 1)},
		{"CSID", &FullyQualifiedCSIDFields{}, []byte{1, 192, 0, 2, 1, 0, 7}},
		{"S1U", &S1UDataForwardingFields{}, []byte{5, 4, 192, 0, 2, 1, 0, 0, 0, 7}},
		{"S103", &S103PDNDataForwardingInfoFields{}, []byte{4, 192, 0, 2, 1, 0, 0, 0, 7, 2, 5, 6}},
		{"Cause", &RANNASCauseFields{}, []byte{0x40, 0x12, 0x34}},
		{"PPP", &PCOPPP{}, []byte{1, 2, 0, 6, 3, 4}},
		{"CHAP", &CHAPFields{}, []byte{2, 42, 43, 'a'}},
		{"IPCP", &IPCPOption{}, []byte{3, 6, 192, 0, 2, 1}},
		{"Component", &TFTPFComponent{}, []byte{0x30, 17}},
		{"Parameter", &TFTParameter{}, []byte{1, 2, 42, 43}},
		{"Filter", &TFTPacketFilter{}, []byte{0x31, 1, 5, 0x30, 17, 0x40, 1, 2}},
		{"TFT", &TrafficFlowTemplate{}, []byte{0x31, 0x31, 1, 5, 0x30, 17, 0x40, 1, 2, 1, 2, 42, 43}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := len(tc.wire)
			if err := tc.fields.UnmarshalBinary(tc.wire); err != nil {
				t.Fatal(err)
			}
			disjoint := make([]byte, n)
			if allocs := testing.AllocsPerRun(100, func() {
				if err := tc.fields.MarshalTo(disjoint); err != nil {
					t.Fatal(err)
				}
			}); allocs != 0 {
				t.Fatalf("disjoint MarshalTo: %v allocations", allocs)
			}
			for shift := 1 - n; shift < n; shift++ {
				buf := make([]byte, 3*n)
				src := buf[n : 2*n]
				copy(src, tc.wire)
				if err := tc.fields.UnmarshalBinary(src); err != nil {
					t.Fatal(err)
				}
				dst := buf[n+shift : 2*n+shift]
				if err := tc.fields.MarshalTo(dst); err != nil || !bytes.Equal(dst, tc.wire) {
					t.Fatalf("shift %d: got %x, want %x, error %v", shift, dst, tc.wire, err)
				}
			}
		})
	}
}

func TestFieldMarshalToBorrowedContents(t *testing.T) {
	// Some parsers copy their input, but callers can construct fields that
	// borrow the destination, including bytes occupied by an earlier sibling.
	for _, tc := range []struct {
		name  string
		wire  []byte
		build func([]byte) fieldCodec
	}{
		{"TFTIdentifiers", []byte{0xa2, 5, 6}, func(p []byte) fieldCodec {
			return NewTrafficFlowTemplate(TFTOpDeletePacketFiltersFromExistingTFT, nil, p, nil)
		}},
		{"S103BearerIDs", []byte{4, 192, 0, 2, 1, 0, 0, 0, 7, 2, 5, 6}, func(p []byte) fieldCodec {
			return NewS103PDNDataForwardingInfoFields(net.IPv4(192, 0, 2, 1), 7, p...)
		}},
		{"PCOContainer", []byte{0, 1, 2, 42, 43}, func(p []byte) fieldCodec {
			return &PCOContainer{ID: 1, Length: 2, Contents: p}
		}},
		{"PCO", []byte{0x80, 0, 1, 0, 0, 2, 2, 42, 43}, func(p []byte) fieldCodec {
			return &ProtocolConfigurationOptionsFields{ProtocolOrContainers: []*PCOContainer{{ID: 1}, {ID: 2, Length: 2, Contents: p}}}
		}},
		{"ExtendedPCO", []byte{0x80, 0, 1, 0, 0, 0x41, 0, 2, 42, 43}, func(p []byte) fieldCodec {
			return &ExtendedProtocolConfigurationOptionsFields{ProtocolOrContainers: []*ExtendedPCOContainer{{ID: 1}, {ID: 0x41, Contents: p}}}
		}},
		{"SecondaryRAT", append(append([]byte{5, 1, 5}, make([]byte, 24)...), 2, 42, 43), func(p []byte) fieldCodec {
			return &SecondaryRATUsageDataReportFields{Flags: 5, SecondaryRATType: 1, EPSBearerID: 5, SecondaryRATDataUsageReportTransfer: p}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dst := make([]byte, len(tc.wire))
			copy(dst, tc.wire[len(tc.wire)-2:])
			if err := tc.build(dst[:2]).MarshalTo(dst); err != nil || !bytes.Equal(dst, tc.wire) {
				t.Fatalf("got %x, want %x, error %v", dst, tc.wire, err)
			}
		})
	}
}

func BenchmarkFullyQualifiedTEIDFieldsMarshalTo(b *testing.B) {
	f := NewFullyQualifiedTEIDFields(1, 7, net.IPv4(192, 0, 2, 1), net.ParseIP("2001:db8::1"))
	dst := make([]byte, f.MarshalLen())
	for b.Loop() {
		if err := f.MarshalTo(dst); err != nil {
			b.Fatal(err)
		}
	}
}
