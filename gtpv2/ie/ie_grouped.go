// Copyright 2019-2024 go-gtp authors. All rights reserved.
// Use of this source code is governed by a MIT-style license that can be
// found in the LICENSE file.

package ie

import "sync/atomic"

// NewGroupedIE creates a new IE with the given IEs.
//
// The IEs with nil value will be ignored.
func NewGroupedIE(itype uint8, ies ...*IE) *IE {
	i := &IE{Type: itype}
	if len(ies) > 0 {
		i.ChildIEs = make([]*IE, 0, len(ies))
		for _, child := range ies {
			if child != nil {
				i.ChildIEs = append(i.ChildIEs, child)
			}
		}
	}
	// Also preserve the payload for custom types not registered with IsGrouped.
	i.setGroupedLength()
	return i
}

// Type is one octet. Publish immutable snapshots so parsing and sizing
// need no locks, including when a custom classifier calls back into this package.
type groupRules struct {
	types  [256]bool
	custom func(uint8) bool
}

var groups atomic.Pointer[groupRules]

func init() {
	// TS 29.274 §§8.28, 8.39, 8.111–112, 8.122, 8.126, 8.139–140, 8.145.
	groups.Store(&groupRules{types: [256]bool{
		BearerContext: true, PDNConnection: true,
		OverloadControlInformation: true, LoadControlInformation: true,
		RemoteUEContext: true, SCEFPDNConnection: true,
		V2XContext: true, PC5QoSParameters: true, PGWChangeInfo: true,
	}})
}

func updateGroups(update func(*groupRules)) {
	for {
		current := groups.Load()
		next := *current
		update(&next)
		if groups.CompareAndSwap(current, &next) {
			return
		}
	}
}

// SetIsGroupedFun replaces the grouped type test. A nil callback disables grouping.
func SetIsGroupedFun(fun func(t uint8) bool) {
	if fun == nil {
		fun = func(uint8) bool { return false }
	}
	updateGroups(func(r *groupRules) { r.custom = fun })
}

// AddGroupedIEType adds types to the default classifier.
func AddGroupedIEType(ts ...uint8) {
	updateGroups(func(r *groupRules) {
		for _, t := range ts {
			r.types[t] = true
		}
	})
}

// IsGrouped reports whether this IE has a grouped type.
func (i *IE) IsGrouped() bool {
	if i == nil {
		return false
	}
	r := groups.Load()
	if r.custom != nil {
		return r.custom(i.Type)
	}
	return r.types[i.Type]
}

// Add adds variable number of IEs to a grouped IE and update length of it.
// This does nothing if the type of the IE is not grouped (no errors).
func (i *IE) Add(ies ...*IE) {
	if i == nil {
		return
	}
	if !i.IsGrouped() {
		return
	}

	for _, ie := range ies {
		if ie == nil {
			continue
		}
		i.ChildIEs = append(i.ChildIEs, ie)

	}
	i.SetLength()
}

// Remove removes an IE looked up by type and instance.
func (i *IE) Remove(typ, instance uint8) {
	if i == nil {
		return
	}
	if !i.IsGrouped() {
		return
	}

	i.Payload = nil
	newChildren := make([]*IE, 0, len(i.ChildIEs))
	for _, ie := range i.ChildIEs {
		if ie == nil {
			continue
		}
		if ie.Type == typ && ie.Instance() == instance {
			continue
		}
		newChildren = append(newChildren, ie)
	}
	i.ChildIEs = newChildren
	i.SetLength()
}

// FindByType returns IE looked up by type and instance.
//
// The program may be slower when calling this method multiple times
// because this ranges over a ChildIEs each time it is called.
func (i *IE) FindByType(typ, instance uint8) (*IE, error) {
	if err := i.Err(); err != nil {
		return nil, err
	}
	if !i.IsGrouped() {
		return nil, ErrInvalidType
	}

	for _, ie := range i.ChildIEs {
		if ie != nil && ie.Type == typ && ie.Instance() == instance {
			return ie, nil
		}
	}
	return nil, ErrIENotFound
}
