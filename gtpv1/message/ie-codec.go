package message

import (
	"errors"
	"fmt"
	"slices"

	"github.com/gomaja-labs/go-gtp/gtpv1/ie"
	"github.com/gomaja-labs/go-gtp/internal/codec"
)

func messageLen(h *Header, ies []*ie.IE) int {
	if h == nil {
		return 0
	}
	n := h.MarshalLen() - len(h.Payload)
	for _, i := range ies {
		if i != nil {
			n += i.MarshalLen()
		}
	}
	return n
}

// Each typed caller owns the temporary slice of named and additional IEs.
// Compact and sort that slice without changing the message's own IE lists.
func marshalIEs(h *Header, b []byte, ies []*ie.IE) error {
	if h == nil {
		return ErrInvalidLength
	}
	n := messageLen(h, ies)
	ordered := ies[:0]
	for _, i := range ies {
		if i != nil {
			ordered = append(ordered, i)
		}
	}
	// TS 29.060 §7.7.0: ascending type order, stable repetitions.
	slices.SortStableFunc(ordered, func(a, b *ie.IE) int { return int(a.Type) - int(b.Type) })
	return writeIEs(h, b, n, ordered, nil, true)
}

// marshalGenericIEs is structural: preserve order and received invalid contents.
func marshalGenericIEs(h *Header, b []byte, ies []*ie.IE, received []byte) error {
	return writeIEs(h, b, messageLen(h, ies), ies, received, false)
}

func writeIEs(h *Header, b []byte, n int, ies []*ie.IE, received []byte, typed bool) error {
	if n-8 > 65535 {
		return ErrInvalidLength
	}
	if len(b) < n {
		return ErrTooShortToMarshal
	}
	// Even the prefix can overwrite a borrowed IE on a shifted write.
	dst := b[:n]
	if h.overlaps(dst) || codec.Overlap(dst, received) || overlapsIEs(dst, ies) {
		b = make([]byte, n)
	}
	if err := h.marshalPrefix(b, received, n); err != nil {
		return err
	}
	payload := b[h.MarshalLen()-len(h.Payload) : n]
	off := 0
	for _, i := range ies {
		if i == nil {
			continue
		}
		var err error
		if received == nil {
			err = i.MarshalTo(payload[off:])
		} else {
			err = i.MarshalToLossless(payload[off:])
		}
		if err != nil {
			return err
		}
		off += i.MarshalLen()
	}
	if typed {
		if err := validateMandatory(h.Type, ies); err != nil {
			return err
		}
	}
	copy(dst, b[:n])
	return nil
}

func overlapsIEs(dst []byte, ies []*ie.IE) bool {
	for _, i := range ies {
		if i != nil && codec.Overlap(dst, i.Payload) {
			return true
		}
	}
	return false
}

// ErrIEOutOfSequence identifies descending IE types in a typed message.
var ErrIEOutOfSequence = errors.New("IE out of sequence")

// ErrMissingIE identifies a message without a mandatory information element.
var ErrMissingIE = errors.New("missing mandatory IE")

// InvalidIEError identifies a mandatory IE whose contents are incorrect.
// Occurrence is zero-based among IEs of Type. GTPv0/v1 IEs have no instance field.
// The decoded message remains available so a caller can send the appropriate Cause.
type InvalidIEError struct {
	Type       uint8
	Occurrence int
	Err        error
}

func (e *InvalidIEError) Error() string {
	return fmt.Sprintf("mandatory IE %d occurrence %d: %v", e.Type, e.Occurrence, e.Err)
}

func (e *InvalidIEError) Unwrap() error { return e.Err }

func isIEContentError(err error) bool {
	var invalid *InvalidIEError
	return errors.As(err, &invalid)
}

func validateMandatory(typ uint8, ies []*ie.IE) error {
	// At most five mandatory occurrences are modeled. Find them in the
	// decoded slice without building a map of every optional IE.
	mandatory := make([]*ie.IE, 0, 5)
	require := func(t uint8, n int) error {
		for _, i := range ies {
			if i.Type == t {
				mandatory = append(mandatory, i)
				n--
				if n == 0 {
					return nil
				}
			}
		}
		return fmt.Errorf("message %d IE %d: %w", typ, t, ErrMissingIE)
	}
	var needed []uint8
	// TS 29.060 §7 Tables 3–12; TS 29.281 §§7.2.2, 7.2.3, 7.3.1;
	// GSM 09.60 §7 Tables 3–9: mandatory presence is checked before dispatch.
	switch typ {
	case MsgTypeEchoResponse:
		needed = []uint8{ie.Recovery}
	case MsgTypeCreatePDPContextResponse, MsgTypeUpdatePDPContextResponse, MsgTypeDeletePDPContextResponse:
		needed = []uint8{ie.Cause}
	case MsgTypeCreatePDPContextRequest:
		needed = []uint8{ie.TEIDDataI, ie.NSAPI, ie.QoSProfile}
		if err := require(ie.GSNAddress, 2); err != nil {
			return err
		}
	case MsgTypeUpdatePDPContextRequest, MsgTypeDeletePDPContextRequest:
		needed = []uint8{ie.NSAPI}
	case MsgTypeErrorIndication:
		needed = []uint8{ie.TEIDDataI, ie.GSNAddress}
	case MsgTypeSupportedExtensionHeaderNotification:
		needed = []uint8{ie.ExtensionHeaderTypeList}
	}
	for _, t := range needed {
		if err := require(t, 1); err != nil {
			return err
		}
	}
	// TS 29.060 §§11.1, 11.1.5–11.1.7; GSM 09.60 §§10.1, 10.1.5–10.1.7:
	// complete all presence checks before checking mandatory contents.
	occurrence := 0
	for j, i := range mandatory {
		if j > 0 && mandatory[j-1].Type == i.Type {
			occurrence++
		} else {
			occurrence = 0
		}
		if err := i.Err(); err != nil {
			return &InvalidIEError{Type: i.Type, Occurrence: occurrence, Err: err}
		}
	}
	// TS 29.060 §11.1; GSM 09.60 §10.1: missing/incorrect mandatory
	// IEs take priority over ordering (§11.1.10 / §10.1.10).
	return checkIEOrder(typ, ies)
}

// checkIEOrder reports IEs that are not in ascending type order (TS 29.060
// §§7.7.0, 11.1.10; GSM 09.60 §§7.9, 10.1.10). Repetitions of a type are in order.
func checkIEOrder(typ uint8, ies []*ie.IE) error {
	for j := 1; j < len(ies); j++ {
		if ies[j].Type < ies[j-1].Type {
			return fmt.Errorf("message %d IE %d after IE %d: %w", typ, ies[j].Type, ies[j-1].Type, ErrIEOutOfSequence)
		}
	}
	return nil
}
