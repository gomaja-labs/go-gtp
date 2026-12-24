package ie

import "github.com/gomaja-labs/go-gtp/utils"

// ExtendedBearerQoSFields holds the four 40-bit rates in bits per second
// (TS 29.274 §8.155). BearerQoSFields uses kilobits per second.
type ExtendedBearerQoSFields struct {
	MaximumBitRateForUplink      uint64
	MaximumBitRateForDownlink    uint64
	GuaranteedBitRateForUplink   uint64
	GuaranteedBitRateForDownlink uint64
}

// NewExtendedBearerQoS encodes exact GBR bearer rates in bits per second.
func NewExtendedBearerQoS(umbr, dmbr, ugbr, dgbr uint64) *IE {
	// TS 29.274 Figure 8.155-1: UL/DL MBR, then UL/DL GBR.
	payload := make([]byte, 20)
	for n, rate := range [...]uint64{umbr, dmbr, ugbr, dgbr} {
		v, err := utils.Uint64To40(rate)
		if err != nil {
			return newErrorIE(ExtendedBearerQoS, err)
		}
		copy(payload[n*5:], v)
	}
	return New(ExtendedBearerQoS, 0, payload)
}

// NewGBRBearerQoS takes rates in bits per second and returns the Bearer QoS
// and, only when needed, Extended Bearer QoS IEs for a GBR bearer. Both can
// be passed to NewBearerContext, which ignores a nil extension.
func NewGBRBearerQoS(pci, pl, pvi, qci uint8, umbr, dmbr, ugbr, dgbr uint64) (base, extended *IE) {
	// TS 29.274 §§8.15, 8.155: round each fractional kbps upward, retaining
	// all four original rates if any one of them needs the extra precision.
	var kbps [4]uint64
	for n, rate := range [...]uint64{umbr, dmbr, ugbr, dgbr} {
		kbps[n] = rate / 1000
		if rate%1000 != 0 {
			kbps[n]++
			if extended == nil {
				extended = NewExtendedBearerQoS(umbr, dmbr, ugbr, dgbr)
			}
		}
	}
	return NewBearerQoS(pci, pl, pvi, qci, kbps[0], kbps[1], kbps[2], kbps[3]), extended
}

// ExtendedBearerQoS decodes exact rates from an IE or a Bearer Context.
func (i *IE) ExtendedBearerQoS() (*ExtendedBearerQoSFields, error) {
	if err := i.Err(); err != nil {
		return nil, err
	}
	if i.Type == BearerContext {
		child, err := i.FindByType(ExtendedBearerQoS, 0)
		if err != nil {
			return nil, err
		}
		return child.ExtendedBearerQoS()
	}
	if i.Type != ExtendedBearerQoS {
		return nil, &InvalidTypeError{Type: i.Type}
	}
	// TS 29.274 §§7.7.7, 8.155: ignore extra octets of a fixed-length IE.
	if len(i.Payload) < 20 {
		return nil, ErrInvalidLength
	}
	return &ExtendedBearerQoSFields{
		MaximumBitRateForUplink:      utils.Uint40To64(i.Payload[0:5]),
		MaximumBitRateForDownlink:    utils.Uint40To64(i.Payload[5:10]),
		GuaranteedBitRateForUplink:   utils.Uint40To64(i.Payload[10:15]),
		GuaranteedBitRateForDownlink: utils.Uint40To64(i.Payload[15:20]),
	}, nil
}
