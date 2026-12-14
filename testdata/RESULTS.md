# Test results

The Windows amd64 reference run used Go 1.27.4, wazero 1.9.0, wasm-tools
1.264.0 and Wasmtime 48.0.11. The upstream
[Component Model corpus](https://github.com/WebAssembly/component-model/tree/fcdecfa312c904f46546ab9bc68a686a5c4157f9/test)
was pinned at `fcdecfa312c904f46546ab9bc68a686a5c4157f9`.

| Upstream directory | Passed | Failed | Skipped |
| --- | ---: | ---: | ---: |
| binary | 93 | 0 | 3 |
| values | 51 | 0 | 84 |
| resources | 17 | 0 | 0 |
| linking | 183 | 0 | 24 |
| validation | 255 | 0 | 175 |
| **Total** | **599** | **0** | **286** |

Each malformed or invalid case counted as a pass was also rejected by
`wasm-tools validate`. The runner reports skips for
unsupported proposals, complex script values, external registration,
and invalid cases it cannot classify. These totals describe the exercised
subset of the upstream corpus.

The layout fixtures contain 194 shapes. To regenerate them, get
`design/mvp/CanonicalABI.md` from the pinned revision and run
`python scripts/layout_reference.py PATH_TO_CanonicalABI.md testdata/layout-reference.json`.
The TinyGo fixture was compiled with TinyGo 0.45.0 from
`examples/tinygo` and is tested by calling the real host import. The
WASI fixtures print `Hello from WASI!` and pass environment variables
through the Go host. A separate guest round-trips 96 randomly populated
records that contain all supported non-resource value types.

## Benchmarks

One run on Windows amd64 with an AMD Ryzen 7 7435HS and `-benchtime 150ms`.
The component and core results use the wazero interpreter.

| Workload | Go component call | Core wazero call |
| --- | ---: | ---: |
| Add two u32 values | 1.01 µs | 81 ns |
| Greet with a 1 KiB string | 3.68 µs | 486 ns |
| Round-trip 10,000 records | 4.19 ms | 101 ns |

The component calls include type conversion and memory copying. Core calls
begin with pre-encoded data in guest memory and return the raw core values.
Wasmtime CLI took about 36.2 ms per `add` invocation, including process
startup, compilation with caching disabled, instantiation and one call.

Run `go test ./host -run '^$' -bench . -benchtime 150ms` to repeat the timing.
