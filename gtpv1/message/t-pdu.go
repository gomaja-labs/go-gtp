// Copyright 2019-2024 go-gtp authors. All rights reserved.
// Use of this source code is governed by a MIT-style license that can be
// found in the LICENSE file.

package message

// TPDU is a TPDU.
type TPDU struct {
	*Header
}

// NewTPDU creates a new T-PDU message.
func NewTPDU(teid uint32, payload []byte) *TPDU {
	return &TPDU{Header: NewHeader(0x30, MsgTypeTPDU, teid, 0, payload)}
}

// NewTPDUWithSequence creates a new T-PDU message with the given Sequence Number.
func NewTPDUWithSequence(teid uint32, seq uint16, payload []byte) *TPDU {
	return &TPDU{Header: NewHeader(0x32, MsgTypeTPDU, teid, seq, payload)}
}

// NewTPDUWithExtentionHeader creates a new T-PDU message with the given Extension Headers.
func NewTPDUWithExtentionHeader(teid uint32, payload []byte, extHdrs ...*ExtensionHeader) *TPDU {
	return &TPDU{Header: NewHeaderWithExtensionHeaders(0x34, MsgTypeTPDU, teid, 0, payload, extHdrs...)}
}

// Marshal returns the byte sequence generated from a TPDU.
func (t *TPDU) Marshal() ([]byte, error) {
	if t == nil || t.Header == nil {
		return nil, ErrInvalidLength
	}
	b := make([]byte, t.MarshalLen())
	if err := t.MarshalTo(b); err != nil {
		return nil, err
	}

	return b, nil
}

// MarshalTo puts the byte sequence in the byte array given as b.
func (t *TPDU) MarshalTo(b []byte) error {
	if t == nil || t.Header == nil {
		return ErrInvalidLength
	}
	n := t.Header.MarshalLen()
	if len(b) < n {
		return ErrTooShortToMarshal
	}
	// TS 29.281 §5.1: Length excludes the mandatory eight octets.
	t.Header.Length = uint16(n - 8)
	return t.Header.marshalTo(b, n)
}

// ParseTPDU decodes a given byte sequence as a TPDU.
func ParseTPDU(b []byte) (*TPDU, error) {
	t := &TPDU{}
	if err := t.UnmarshalBinary(b); err != nil {
		return nil, err
	}
	return t, nil
}

// UnmarshalBinary decodes a given byte sequence as a TPDU.
func (t *TPDU) UnmarshalBinary(b []byte) error {
	if t == nil {
		return ErrInvalidLength
	}
	*t = TPDU{}
	var err error
	t.Header, err = ParseHeader(b)
	if err != nil {
		return err
	}
	if t.Header.Type != MsgTypeTPDU {
		return ErrInvalidMessageType
	}

	return nil
}

// MarshalLen returns the serial length of Data.
func (t *TPDU) MarshalLen() int {
	if t == nil || t.Header == nil {
		return 0
	}
	return t.Header.MarshalLen()
}

// SetLength sets the length in Length field.
func (t *TPDU) SetLength() {
	if t == nil || t.Header == nil {
		return
	}
	t.Header.SetLength()
}

// MessageTypeName returns the name of protocol.
func (t *TPDU) MessageTypeName() string {
	return "T-PDU"
}

// TEID returns the TEID in human-readable string.
func (t *TPDU) TEID() uint32 {
	if t == nil || t.Header == nil {
		return 0
	}
	return t.Header.TEID
}

// Decapsulate returns payload as raw []byte.
func (t *TPDU) Decapsulate() []byte {
	if t == nil || t.Header == nil {
		return nil
	}
	return t.Header.Payload
}
