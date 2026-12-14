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
| Linking | Multiple core instances, nested components, core and component aliases, named instance registration, and host functions and interfaces |
| Static validation | Supported type and index rules, external names, canonical signatures and options, and resource constraints |
| Typed host bindings | Go clients, import registration helpers, typed value wrappers, and closable resource handles from WIT |
| Resources | Owned and borrowed handles, nominal type checks, guest resource creation, representation access, drop and destructors |
| WASI Preview 2 | Command entry point, args and environment, stdout and stderr, clocks and timer polling, random bytes and integers, and read-only filesystem preopens |

Go calls lift lists to `[]any`, byte lists to `[]byte`, tuples to `[]any`,
records to `types.Record`, enums to strings and tagged values to `types.Variant`.
Calls accept typed slices and Go structs with fields in WIT declaration order.
A nil pointer represents an empty option. A pointer to a value represents a
present option. Resource owners should call `Close(ctx)` on handles they
retain or transfer them into an owned parameter.

`host.Load` checks supported static rules for type and index spaces, names,
canonical options, and resource types before instantiation. Trusted callers
can use `host.LoadWithOptions(data, host.LoadOptions{SkipValidation: true})`.
Use `wasm-tools validate` to check the wider specification during fixture
preparation. Instance calls serialize guest execution. Use the
provided context in host callbacks and set deadlines for untrusted workloads.

### Limitations

- **Multi-memory.** Wazero 1.9 rejects core modules with more than one
  memory. A component can still use memory from different core instances,
  each of which may export one memory. [Wazero memory section decoder](https://github.com/tetratelabs/wazero/blob/v1.9.0/internal/wasm/binary/section.go#L111-L119)
- **Memory64.** The wazero decoder accepts memory32 limits and its
  host memory API takes 32-bit addresses. Memory64 needs executable i64
  memory operations and a 64-bit host memory API. [Wazero memory64 tracking](https://github.com/wazero/wazero/issues/2452)
- **Component async ABI.** Wazero 1.9 exposes synchronous calls and offers
  no core stack-suspension or continuation API. The pinned stackful ABI
  needs that support. Callback-based tasks also need a component scheduler
  with task, stream, future and waitable-set lifecycles. The runtime
  currently executes the synchronous ABI, including synchronous WASI timer
  polling. [Pinned concurrency design](https://github.com/WebAssembly/component-model/blob/fcdecfa312c904f46546ab9bc68a686a5c4157f9/design/mvp/Concurrency.md)
- **Filesystem scope.** A caller supplies each preopen as an `fs.FS` with a
  guest path. The supported descriptor operations are relative open, read,
  type and flags. Use a trusted filesystem implementation with a stable
  rooted view. The host exposes no preopens by default.
- **Other proposals.** Maps, unions, fixed-length lists, core exception
  tags and additional WASI interfaces remain outside the supported profile.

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
the WAT fixtures. Add `-TinyGo` to regenerate both Go guests using TinyGo
0.45, Binaryen, and `wit-bindgen-go` 0.7. The script builds the core guests,
embeds the WIT metadata and creates the components.

The suite checks normalized structure for 20 components against
`wasm-tools print` and 194 memory layouts against the Canonical ABI Python
reference. It also runs randomized value round trips, Wasmtime value and trap
comparisons, decoder fuzzing and integration tests for linking, resources,
TinyGo, and WASI.

The reference run used Go 1.27.4, wazero 1.9.0, wasm-tools 1.264.0,
Wasmtime 48.0.11 and TinyGo 0.45.0. Set `WCRUN_SPEC_TEST` to the absolute
path of the upstream test directory at
[`fcdecfa312c904f46546ab9bc68a686a5c4157f9`](https://github.com/WebAssembly/component-model/tree/fcdecfa312c904f46546ab9bc68a686a5c4157f9/test)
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
