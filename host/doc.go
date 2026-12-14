// Package host loads and runs WebAssembly components from Go.
//
// Load validates a component and returns a definition that can be instantiated
// with Go imports. Use Linker to let components import named running instances.
// WASI supplies Preview 2 capabilities configured by the caller.
package host
