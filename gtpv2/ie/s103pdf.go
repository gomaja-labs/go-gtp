// Copyright 2019-2024 go-gtp authors. All rights reserved.
// Use of this source code is governed by a MIT-style license that can be
// found in the LICENSE file.

package ie

import (
	"encoding/binary"
	"io"
	"net"
)

// NewS103PDNDataForwardingInfo creates a new S103PDNDataForwardingInfo IE.
func NewS103PDNDataForwardingInfo(hsgwAddr string, greKey uint32, ebis ...uint8) *IE {
	v := NewS103PDNDataForwardingInfoFields(net.ParseIP(hsgwAddr), greKey, ebis...)
	b, err := v.Marshal()
	if err != nil {
		return newErrorIE(S103PDNDataForwardingInfo, err)
	}

	return New(S103PDNDataForwardingInfo, 0x00, b)
}

// NewS103PDNDataForwardingInfoNetIP creates a new S103PDNDataForwardingInfo IE.
func NewS103PDNDataForwardingInfoNetIP(hsgwIP net.IP, greKey uint32, ebis ...uint8) *IE {
	v := NewS103PDNDataForwardingInfoFields(hsgwIP, greKey, ebis...)
	b, err := v.Marshal()
	if err != nil {
		return newErrorIE(S103PDNDataForwardingInfo, err)
	}

	return New(S103PDNDataForwardingInfo, 0x00, b)
}

// S103PDNDataForwardingInfo returns S103PDNDataForwardingInfo in S103PDNDataForwardingInfoFields type if the type of IE matches.
func (i *IE) S103PDNDataForwardingInfo() (*S103PDNDataForwardingInfoFields, error) {
	if err := i.Err(); err != nil {
		return nil, err
	}
	switch i.Type {
	case S103PDNDataForwardingInfo:
		return ParseS103PDNDataForwardingInfoFields(i.Payload)
	default:
		return nil, &InvalidTypeError{Type: i.Type}
	}
}

// S103PDNDataForwardingInfoFields is a set of fields in S103PDNDataForwardingInfo IE.
type S103PDNDataForwardingInfoFields struct {
	HSGWAddressForForwardingLength uint8
	HSGWAddressForForwarding       net.IP
	GREKey                         uint32
	EPSBearerIDNumber              uint8
	EPSBearerIDs                   []uint8
}

// NewS103PDNDataForwardingInfoFields creates a new S103PDNDataForwardingInfoFields.
func NewS103PDNDataForwardingInfoFields(hsgwIP net.IP, greKey uint32, ebis ...uint8) *S103PDNDataForwardingInfoFields {
	f := &S103PDNDataForwardingInfoFields{
		GREKey:            greKey,
		EPSBearerIDNumber: uint8(len(ebis)),
		EPSBearerIDs:      ebis,
	}

	if v := hsgwIP.To4(); v != nil {
		f.HSGWAddressForForwardingLength = 4
		f.HSGWAddressForForwarding = v
		return f
	}

	if v := hsgwIP.To16(); v != nil {
		f.HSGWAddressForForwardingLength = 16
		f.HSGWAddressForForwarding = v
		return f
	}

	// return IE w/ "something" anyway
	f.HSGWAddressForForwardingLength = uint8(len(hsgwIP))
	f.HSGWAddressForForwarding = hsgwIP
	return f
}

// Marshal serializes S103PDNDataForwardingInfoFields.
func (f *S103PDNDataForwardingInfoFields) Marshal() ([]byte, error) {
	if f == nil {
		return nil, ErrIENotFound
	}
	b := make([]byte, f.MarshalLen())
	if err := f.MarshalTo(b); err != nil {
		return nil, err
	}

	return b, nil
}

// MarshalTo serializes S103PDNDataForwardingInfoFields.
func (f *S103PDNDataForwardingInfoFields) MarshalTo(b []byte) error {
	if f == nil {
		return ErrIENotFound
	}
	// TS 29.274 §8.25: address is IPv4 or IPv6, count fits one octet.
	if len(f.HSGWAddressForForwarding) != 4 && len(f.HSGWAddressForForwarding) != 16 || int(f.HSGWAddressForForwardingLength) != len(f.HSGWAddressForForwarding) || len(f.EPSBearerIDs) > 255 || int(f.EPSBearerIDNumber) != len(f.EPSBearerIDs) {
		return ErrInvalidLength
	}
	for _, ebi := range f.EPSBearerIDs {
		if ebi > 15 {
			return ErrMalformed
		}
	}
	if len(b) < f.MarshalLen() {
		return ErrTooShortToMarshal
	}
	// Either the address or the bearer IDs can alias the other field's output.
	var address [net.IPv6len]byte
	n := copy(address[:], f.HSGWAddressForForwarding)
	keyOffset := 1 + n
	copy(b[keyOffset+5:], f.EPSBearerIDs)
	b[0] = f.HSGWAddressForForwardingLength
	copy(b[1:], address[:n])
	binary.BigEndian.PutUint32(b[keyOffset:], f.GREKey)
	b[keyOffset+4] = f.EPSBearerIDNumber
	return nil
}

// ParseS103PDNDataForwardingInfoFields decodes S103PDNDataForwardingInfoFields.
func ParseS103PDNDataForwardingInfoFields(b []byte) (*S103PDNDataForwardingInfoFields, error) {
	f := &S103PDNDataForwardingInfoFields{}
	if err := f.UnmarshalBinary(b); err != nil {
		return nil, err
	}

	return f, nil
}

// UnmarshalBinary decodes given bytes into S103PDNDataForwardingInfoFields.
func (f *S103PDNDataForwardingInfoFields) UnmarshalBinary(b []byte) error {
	if f == nil {
		return ErrIENotFound
	}
	*f = S103PDNDataForwardingInfoFields{}
	l := len(b)
	if l < 2 {
		return io.ErrUnexpectedEOF
	}

	f.HSGWAddressForForwardingLength = b[0]
	if b[0] != 4 && b[0] != 16 {
		return ErrInvalidLength
	}
	offset := 1

	if l < offset+int(f.HSGWAddressForForwardingLength) {
		return io.ErrUnexpectedEOF
	}
	f.HSGWAddressForForwarding = net.IP(b[offset : offset+int(f.HSGWAddressForForwardingLength)])
	offset += int(f.HSGWAddressForForwardingLength)

	if l < offset+4 {
		return io.ErrUnexpectedEOF
	}
	f.GREKey = binary.BigEndian.Uint32(b[offset : offset+4])
	offset += 4

	if l <= offset {
		return io.ErrUnexpectedEOF
	}

	f.EPSBearerIDNumber = b[offset]
	offset++

	if l < offset+int(f.EPSBearerIDNumber) {
		return io.ErrUnexpectedEOF
	}

	f.EPSBearerIDs = make([]uint8, f.EPSBearerIDNumber)
	for n := 0; n < int(f.EPSBearerIDNumber); n++ {
		f.EPSBearerIDs[n] = b[offset] & 15
		offset++
	}

	return nil
}

// MarshalLen returns the serial length of S103PDNDataForwardingInfoFields in int.
func (f *S103PDNDataForwardingInfoFields) MarshalLen() int {
	if f == nil {
		return 0
	}
	return 1 + int(f.HSGWAddressForForwardingLength) + 4 + 1 + int(f.EPSBearerIDNumber)
}

// HSGWAddress returns IP address of HSGW in string if the type of IE matches.
func (i *IE) HSGWAddress() (string, error) {
	if err := i.Err(); err != nil {
		return "", err
	}
	if i.Type != S103PDNDataForwardingInfo {
		return "", &InvalidTypeError{Type: i.Type}
	}

	return i.IPAddress()
}

// MustHSGWAddress returns HSGWAddress in string, ignoring errors.
// This should only be used if it is assured to have the value.
func (i *IE) MustHSGWAddress() string {
	if i == nil {
		return ""
	}
	v, _ := i.HSGWAddress()
	return v
}

// EBIs returns the EBIs in []uint8 if the type of IE matches.
func (i *IE) EBIs() ([]uint8, error) {
	if err := i.Err(); err != nil {
		return nil, err
	}
	if i.Type != S103PDNDataForwardingInfo {
		return nil, &InvalidTypeError{Type: i.Type}
	}
	if len(i.Payload) < 1 {
		return nil, io.ErrUnexpectedEOF
	}

	f, err := i.S103PDNDataForwardingInfo()
	if err != nil {
		return nil, err
	}
	return f.EPSBearerIDs, nil
}

// MustEBIs returns EBIs in []uint8, ignoring errors.
// This should only be used if it is assured to have the value.
func (i *IE) MustEBIs() []uint8 {
	v, _ := i.EBIs()
	return v
}
