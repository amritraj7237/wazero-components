// Package abi implements the synchronous, memory32 WebAssembly Canonical ABI.
//
// Describe reports the guest memory layout and flat core types. Plan prepares
// a signature for repeated calls. Give each call its own Adapter so that its
// allocation budget, memory scratch space, and resource transfers stay local.
package abi
