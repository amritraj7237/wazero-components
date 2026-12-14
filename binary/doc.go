// Package binary reads and validates the synchronous WebAssembly component
// format. Decode reads sections and nested components. Validate checks
// supported rules against the resolved index spaces without invoking guest code.
package binary
