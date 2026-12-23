// Package codec provides shared helpers for wire encoders.
package codec

import "unsafe"

// Overlap reports whether a and b share any bytes, excluding spare capacity.
func Overlap(a, b []byte) bool {
	if len(a) == 0 || len(b) == 0 {
		return false
	}
	// Compare addresses only, without converting integers back to pointers.
	return uintptr(unsafe.Pointer(&a[0])) <= uintptr(unsafe.Pointer(&b[len(b)-1])) &&
		uintptr(unsafe.Pointer(&b[0])) <= uintptr(unsafe.Pointer(&a[len(a)-1]))
}
