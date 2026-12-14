package host_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	componentbinary "github.com/amritraj7237/wazero-components/binary"
	"github.com/tetratelabs/wazero"
)

func BenchmarkCoreWazero(b *testing.B) {
	for _, tc := range []struct {
		name, fixture, function string
		args                    []uint64
		data                    []byte
	}{
		{"add", "add", "add", []uint64{20, 22}, nil},
		{"string-1KiB", "greet", "greet", []uint64{4096, 1024}, make([]byte, 1024)},
		{"list-10k-records", "list-records", "echo", []uint64{4096, 10000}, make([]byte, 160000)},
	} {
		b.Run(tc.name, func(b *testing.B) {
			raw, err := os.ReadFile(filepath.Join("..", "testdata", tc.fixture+".wasm"))
			if err != nil {
				b.Fatal(err)
			}
			decoded, err := componentbinary.Decode(raw)
			if err != nil {
				b.Fatal(err)
			}
			ctx := context.Background()
			r := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfigInterpreter())
			defer r.Close(ctx)
			var core []byte
			for _, section := range decoded.Sections {
				if section.ID == 1 {
					core = section.Data.([]byte)
					break
				}
			}
			module, err := r.Instantiate(ctx, core)
			if err != nil {
				b.Fatal(err)
			}
			if len(tc.data) != 0 && !module.Memory().Write(4096, tc.data) {
				b.Fatal("could not prefill core memory")
			}
			f := module.ExportedFunction(tc.function)
			post := module.ExportedFunction("post")
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				out, err := f.Call(ctx, tc.args...)
				if err != nil {
					b.Fatal(err)
				}
				if post != nil {
					if _, err := post.Call(ctx, out...); err != nil {
						b.Fatal(err)
					}
				}
			}
		})
	}
}

func BenchmarkWasmtimeCLI(b *testing.B) {
	executable, err := exec.LookPath("wasmtime")
	if err != nil {
		b.Skip("install the Wasmtime CLI to measure process-level timing")
	}
	path := filepath.Join("..", "testdata", "add.wasm")
	for range b.N {
		if out, err := exec.Command(executable, "run", "-C", "cache=n", "--invoke", "add(20,22)", path).CombinedOutput(); err != nil {
			b.Fatalf("%v (%s)", err, out)
		}
	}
}
