// Copyright 2019-2024 go-gtp authors. All rights reserved.
// Use of this source code is governed by a MIT-style license that can be
// found in the LICENSE file.

package ie_test

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/gomaja-labs/go-gtp/gtpv2/ie"
)

func FuzzParse(f *testing.F) {
	for _, c := range cases {
		f.Add(c.serialized)
	}

	testIE := func(t *testing.T, v *ie.IE) {
		// Generated with
		// grep -ho -e "Must.*()" * | sort | uniq | sed -e 's/^/v./'
		v.MustAccessMode()
		v.MustAccessPointName()
		v.MustAggregateMaximumBitRateDown()
		v.MustAggregateMaximumBitRateUp()
		v.MustAPNRestriction()
		v.MustBearerFlags()
		v.MustCause()
		v.MustCauseFlags()
		v.MustChargingCharacteristics()
		v.MustChargingID()
		v.MustCMI()
		v.MustCNID()
		v.MustCSGID()
		v.MustCSIDs()
		v.MustDaylightSaving()
		v.MustDelayValue()
		v.MustDetachType()
		v.MustEBIs()
		v.MustEnterpriseID()
		v.MustEPCTimer()
		v.MustEPSBearerID()
		v.MustFullyQualifiedDomainName()
		v.MustGBRForDownlink()
		v.MustGBRForUplink()
		v.MustGREKey()
		v.MustHopCounter()
		v.MustHSGWAddress()
		v.MustIMSI()
		v.MustIntegerNumber()
		v.MustInterfaceType()
		v.MustIP()
		v.MustIPAddress()
		v.MustIPv4()
		v.MustIPv6()
		v.MustLocalDistinguishedName()
		v.MustMBMSFlags()
		v.MustMBRForDownlink()
		v.MustMBRForUplink()
		v.MustMCC()
		v.MustMMECode()
		v.MustMMEGroupID()
		v.MustMNC()
		v.MustMobileEquipmentIdentity()
		v.MustMSISDN()
		v.MustMTMSI()
		v.MustNodeFeatures()
		v.MustNodeID()
		v.MustNodeIDType()
		v.MustNodeType()
		v.MustOffendingIE()
		v.MustPacketTMSI()
		v.MustPagingPolicyIndication()
		v.MustPDNType()
		v.MustPLMNID()
		v.MustPortNumber()
		v.MustPrivateExtension()
		v.MustProcedureTransactionID()
		v.MustProtocolConfigurationOptions()
		v.MustPTMSISignature()
		v.MustRATType()
		v.MustRecovery()
		v.MustRFSPIndex()
		v.MustSelectionMode()
		v.MustServiceIndicator()
		v.MustServingNetwork()
		v.MustSGWAddress()
		v.MustTEID()
		v.MustTimestamp()
		v.MustTimeZone()
		v.MustTMSI()
		v.MustTraceID()
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		if v, err := ie.Parse(data); err == nil && v == nil {
			t.Errorf("nil without error")
		} else if err == nil {
			testIE(t, v)
			for _, cie := range v.ChildIEs {
				testIE(t, cie)
			}
		}
	})
}

// Keep outer TLIV lengths consistent so mutations reach the innermost IE.
// Lossless replay must retain even unknown children and spare bits (TS 29.274 §8.2.1).
func FuzzGroupedRoundTrip(f *testing.F) {
	f.Add(byte(127), []byte{73, 0, 1, 0, 5})
	f.Add(byte(1), []byte{93, 0, 2, 0xf1, 1, 2})
	f.Fuzz(func(t *testing.T, depth byte, inner []byte) {
		if len(inner) > 4096 {
			return
		}
		n := 4 * (int(depth) + 1)
		wire := make([]byte, n+len(inner))
		copy(wire[n:], inner)
		for off := 0; off < n; off += 4 {
			wire[off] = ie.BearerContext
			binary.BigEndian.PutUint16(wire[off+1:], uint16(len(wire)-off-4))
			wire[off+3] = byte(off/4) & 15
		}
		i, err := ie.Parse(wire)
		if err != nil {
			t.Fatal(err)
		}
		out := make([]byte, i.MarshalLen())
		if err := i.MarshalToLossless(out); err != nil || !bytes.Equal(wire, out) {
			t.Fatalf("depth %d: lossless replay failed: %v", depth, err)
		}
		if err := i.MarshalTo(out); err == nil {
			decoded, err := ie.Parse(out)
			if err != nil {
				t.Fatal(err)
			}
			again, err := decoded.Marshal()
			if err != nil || !bytes.Equal(out, again) {
				t.Fatalf("depth %d: unstable encoding: %v", depth, err)
			}
		}
	})
}
