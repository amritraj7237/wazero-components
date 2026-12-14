// Package witgen emits typed Go clients and host import registrars from WIT.
//
// Generate accepts the resolved JSON emitted by wasm-tools. ReadWIT invokes
// that tool for WIT sources or component binaries. Argument and Result
// translate between wrapper types and the Go values used by host.
package witgen
