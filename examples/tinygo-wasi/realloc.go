package main

import "unsafe"

var scratch [1 << 20]byte
var scratchUsed uintptr

// The bare Wasm target does not supply a canonical realloc. The fixture uses
// a fixed region so allocations remain live while its exports run.
//
//go:wasmexport cabi_realloc
//export cabi_realloc
func realloc(old unsafe.Pointer, oldSize, alignment, size uint32) unsafe.Pointer {
	if alignment == 0 || alignment&(alignment-1) != 0 {
		panic("invalid canonical alignment")
	}
	base := unsafe.Pointer(&scratch[0])
	mask := uintptr(alignment - 1)
	address := (uintptr(base) + scratchUsed + mask) &^ mask
	start := address - uintptr(base)
	if start >= uintptr(len(scratch)) || uintptr(size) > uintptr(len(scratch))-start {
		panic("fixture memory exhausted")
	}
	result := unsafe.Add(base, start)
	if old != nil && size > 0 && oldSize > 0 {
		n := min(size, oldSize)
		copy(unsafe.Slice((*byte)(result), n), unsafe.Slice((*byte)(old), n))
	}
	scratchUsed = start + uintptr(size)
	return result
}
