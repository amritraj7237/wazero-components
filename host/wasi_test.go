package host_test

import (
	"testing"
	"testing/fstest"

	"github.com/amritraj7237/wazero-components/host"
)

func TestTinyGoWASIClocks(t *testing.T) {
	i := instantiate(t, "wasi-capabilities", host.WASI(host.WASIConfig{}))
	if got := call(t, i, "clocks"); got != true {
		t.Fatalf("guest rejected its clock and poll results: %v", got)
	}
}

func TestTinyGoWASIRandom(t *testing.T) {
	i := instantiate(t, "wasi-capabilities", host.WASI(host.WASIConfig{}))
	if got, ok := call(t, i, "random-bytes").([]byte); !ok || len(got) != 32 {
		t.Fatalf("guest random-bytes = %#v", got)
	}
	if got, ok := call(t, i, "random-integer").(uint64); !ok {
		t.Fatalf("guest random-integer = %#v", got)
	}
}

func TestTinyGoWASIFilesystem(t *testing.T) {
	i := instantiate(t, "wasi-capabilities", host.WASI(host.WASIConfig{
		Preopens: []host.Preopen{{GuestPath: "/data", FS: fstest.MapFS{
			"hello.txt": {Data: []byte("x:hello from a read-only preopen")},
		}}},
	}))
	if got := call(t, i, "filesystem"); got != "/data:hello from a read-only preopen" {
		t.Fatalf("guest filesystem = %#v", got)
	}
	empty := instantiate(t, "wasi-capabilities", host.WASI(host.WASIConfig{}))
	if got := call(t, empty, "filesystem"); got != "no preopens" {
		t.Fatalf("empty preopens should expose no filesystem, got %#v", got)
	}
}
