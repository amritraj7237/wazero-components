// Package link instantiates decoded components on top of wazero.
//
// It resolves core and component index spaces, connects canonical callbacks,
// and manages resource handles. Linker coordinates instances that share a
// runtime and resolves registered instance imports by name.
package link
