# Test results

The Windows amd64 reference run used Go 1.27.4, wazero 1.9.0, wasm-tools
1.264.0 and Wasmtime 48.0.11. The upstream
[Component Model corpus](https://github.com/WebAssembly/component-model/tree/fcdecfa312c904f46546ab9bc68a686a5c4157f9/test)
was pinned at `fcdecfa312c904f46546ab9bc68a686a5c4157f9`.

| Upstream directory | Passed | Failed | Skipped |
| --- | ---: | ---: | ---: |
| binary | 95 | 0 | 1 |
| values | 87 | 0 | 48 |
| resources | 17 | 0 | 0 |
| linking | 183 | 0 | 24 |
| validation | 255 | 0 | 175 |
| **Total** | **637** | **0** | **248** |

Each malformed or invalid case counted as a pass was also rejected by
`wasm-tools validate`. The runner logs the reason, file and line for each
skipped assertion.

| Skip category | Count | Reason |
| --- | ---: | --- |
| Async canonical ABI | 41 | The sync profile does not execute async intrinsics, stream and future types, or task callbacks. The sole binary skip is the gated `stream<char>` case. |
| Maps and unions | 18 | Some scripts use gated map or union value definitions, including the component that groups the concatenation cases. |
| Core tags | 6 | Wazero 1.9 cannot compile exception tag sections. |
| Multiple memories | 18 | Wazero 1.9 does not support multiple memories in a core module. |
| Memory64 | 2 | Wazero 1.9 rejects 64-bit core memory limits. |
| Extended core validation | 1 | The core module uses instructions outside wazero 1.9's enabled instruction set. |
| External-name attributes | 21 | The decoder does not read attributed external names such as `implements` and `external-id`. |
| Version suffix attributes | 33 | The decoder does not read the proposal's `version-suffix` name encoding. |
| Fixed-length lists | 7 | The list layout is defined for pointer-and-length lists. |
| Text-only malformed inputs | 5 | These have no component binary for the binary decoder to check. |
| Other validation rules | 96 | These assertions exercise rules still outside the checker, including full core module subtyping, annotation and visibility rules, and some cross-import resource constraints. |

The layout fixtures contain 194 shapes. To regenerate them, get
`design/mvp/CanonicalABI.md` from the pinned revision and run
`python scripts/layout_reference.py PATH_TO_CanonicalABI.md testdata/layout-reference.json`.
The Wasmtime differential suite passed all six result and trap comparisons.
The five WIT worlds matched their checked-in Go wrappers and compiled.
The TinyGo fixture was compiled with TinyGo 0.45.0 from
`examples/tinygo` and is tested by calling the real host import. The
WASI fixtures print `Hello from WASI!` and pass environment variables
through the Go host. A separate guest round-trips 96 randomly populated
records that contain all supported non-resource value types.
The capability guest in `examples/tinygo-wasi` exercises wall and
monotonic clocks, timer polling, random values, and a read-only filesystem
mount that rejects writes and paths outside the mount.

## Benchmarks

The refresh used Windows amd64 on an AMD Ryzen 7 7435HS. The table gives
the median of three samples with `-benchtime 300ms`. The component and
core results use the wazero interpreter.

| Workload | Go component call | Core wazero call |
| --- | ---: | ---: |
| Add two u32 values | 2.25 µs | 163.9 ns |
| Greet with a 1 KiB string | 8.58 µs | 860.5 ns |
| Round-trip 10,000 records | 4.89 ms | 200.6 ns |

The component calls include type conversion and memory copying. Core calls
begin with pre-encoded data in guest memory and return the raw core values.
The Wasmtime CLI median was 50.34 ms per `add` invocation, including process
startup, compilation with caching disabled, instantiation and one call.

Run `go test ./host -run '^$' -bench . -benchmem -benchtime 300ms -count 3`
to repeat the timing.

### Profiled 10,000-record round trip

The before and after runs used the same Windows amd64 machine, Go 1.27.4
and the wazero interpreter. The table gives the median of five benchmark
samples per revision with `-benchtime 500ms -benchmem -cpuprofile`.

| Revision | Time per call | Bytes per call | Allocations per call |
| --- | ---: | ---: | ---: |
| Before | 7.18 ms | 4,484,652 | 70,022 |
| After | 4.34 ms | 3,524,718 | 20,023 |

The CPU profile showed time in record loads, stores, memory reads and
allocation. The hot path now reads typed Go fields directly, fills lifted
record maps without an intermediate slice, and reuses a per-call scratch
buffer. The ABI plan also stores the core signatures for both call directions.
