# wazero-components

A pure-Go host for synchronous WebAssembly components. It loads a component
binary, instantiates its core modules with wazero, and lets Go code call typed
exports or supply typed host imports. The runtime builds with `CGO_ENABLED=0`.

## Use it

```go
import "github.com/amritraj7237/wazero-components/host"

// data contains a WebAssembly component binary.
component, err := host.Load(data)
if err != nil { return err }
instance, err := component.Instantiate(ctx, nil)
if err != nil { return err }
defer instance.Close(context.WithoutCancel(ctx))
value, err := instance.Call(ctx, "add", uint32(20), uint32(22))
```

The runnable [Go example](host/host_test.go) prints `42`. Typed Go callbacks go
in a `host.Imports` map keyed by the import name, or by
`interface-name#member` for an imported interface. Use the same separator to
call a function in an exported interface.

```sh
go build ./cmd/wcrun
go run ./cmd/wcrun inspect testdata/greet.wasm
go run ./cmd/wcrun testdata/greet.wasm --invoke 'greet("bob")'
go run ./cmd/wcrun testdata/wasi-hello.wasm
```

Arguments after `--invoke` use JSON values inside the function call. Represent
an enum as its case name, flags as an array of names, and variants, options,
and results as objects such as `{"case":"some","value":"hello"}`. The default
invocation runs an exported `wasi:cli/run` interface with explicit stdout and
stderr capabilities.

### Typed WIT wrappers

Run `go run ./cmd/witgen -package greet -o bindings.go testdata/greet.wit` to
emit a typed client. The command also accepts the JSON from
`wasm-tools component wit -j`. For a world with imports, register a Go
implementation on a `host.Imports` map before instantiation.

```go
import (
    "context"
    "github.com/amritraj7237/wazero-components/host"
    "github.com/amritraj7237/wazero-components/testdata/wrappers/greet"
)
func greetBob(data []byte) (string, error) {
    ctx := context.Background()
    component, err := host.Load(data)
    if err != nil { return "", err }
    instance, err := component.Instantiate(ctx, nil)
    if err != nil { return "", err }
    defer instance.Close(ctx)
    client := greet.NewGreeting(instance)
    return client.Greet(ctx, "bob")
}
```

## Supported scope

| Area | Support |
| --- | --- |
| Values | Booleans, signed and unsigned integers, floats, Unicode chars, strings, lists, records, tuples, variants, enums, options, results and flags |
| Canonical ABI | Synchronous memory32, UTF-8, UTF-16, compact Latin-1/UTF-16, flat and indirect calls, realloc and post-return |
| Linking | Multiple core instances, nested components, core and component aliases, and host functions and interfaces |
| Resources | Owned and borrowed handles, nominal type checks, guest resource creation, representation access, drop and destructors |
| WASI Preview 2 | The command entry point, explicit args and environment, standard output and error, and synchronous output writes |

Go calls lift lists to `[]any`, byte lists to `[]byte`, tuples to `[]any`,
records to `types.Record`, enums to strings and tagged values to `types.Variant`.
Calls accept typed slices and Go structs with fields in WIT declaration order.
A nil pointer represents an empty option. A pointer to a value represents a
present option. Resource owners should call `Close(ctx)` on handles they
retain or transfer them into an owned parameter.

The supported profile uses one 32-bit memory per core module. Async operations,
streams and futures in the component ABI, multi-memory, memory64, proposals
such as map types, and arbitrary WASI interfaces are outside this profile.
`host.Load` checks supported static rules for type and index spaces, names,
canonical options, and resource types before instantiation. Trusted callers
can use `host.LoadWithOptions(data, host.LoadOptions{SkipValidation: true})`.
Use `wasm-tools validate` to check the wider specification during fixture
preparation. Instance calls serialize guest execution. Use the
provided context in host callbacks and set deadlines for untrusted workloads.

## Build and test

Use Go 1.23 or newer. The checked-in fixture binaries make the core Go tests
usable offline after the Go module download. For external checks, put
[wasm-tools](https://github.com/bytecodealliance/wasm-tools/releases) and
[Wasmtime](https://github.com/bytecodealliance/wasmtime/releases) on PATH.

```sh
go vet ./...
go test ./...
go test -race ./...
go test ./binary -run '^$' -fuzz '^FuzzDecode$' -fuzztime 10s
go test ./host -run '^$' -bench . -benchtime 100ms
```

With PowerShell, run `./scripts/build-fixtures.ps1` to rebuild and validate
the WAT fixtures. Add `-TinyGo` to regenerate the real Go guest using TinyGo
0.45, Binaryen, and `wit-bindgen-go` 0.7. Its WIT world imports a host
function and exports one function that calls it. The script builds the core
guest, embeds the WIT metadata and creates the component.

The suite checks normalized structure for 20 components against
`wasm-tools print` and 194 memory layouts against the Canonical ABI Python
reference. It also runs randomized value round trips, Wasmtime value and trap
comparisons, decoder fuzzing and integration tests for linking, resources,
TinyGo, and WASI.

Set `WCRUN_SPEC_TEST` to the absolute path of the upstream
[Component Model test directory](https://github.com/WebAssembly/component-model/tree/main/test)
and run `go test -v ./host -run TestSpecCorpus`. The report lists pass, fail,
and skip counts by directory. Set `WCRUN_SPEC_STRICT=1` to make mismatches
fail the command. The checked-in CI matrix runs on Windows, Linux and macOS.
The race detector needs cgo and a compatible C compiler. It is independent
of building the runtime with cgo disabled.

See [test results](testdata/RESULTS.md) for the reference run and the scope of
the benchmark comparisons.

## Packages

| Package | Role |
| --- | --- |
| `binary` | Component sections, type declarations, aliases and instruction decoding |
| `types` | Resolved component types and Go value representations |
| `abi` | Memory layout, flattening, lifting and lowering |
| `link` | Index spaces, canonical definitions, resource tables and core instantiation |
| `host` | Public Go API and WASI host integrations |
| `cmd/wcrun` | Command-line inspection and invocation |
| `witgen` | Typed clients and host import registrations from WIT |
| `cmd/witgen` | Command-line wrapper generation |

Licensed under [Apache-2.0](LICENSE).
