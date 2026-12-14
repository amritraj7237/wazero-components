package witgen_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/amritraj7237/wazero-components/host"
	greeting "github.com/amritraj7237/wazero-components/testdata/wrappers/greet"
	interfaces "github.com/amritraj7237/wazero-components/testdata/wrappers/interfaces"
	resources "github.com/amritraj7237/wazero-components/testdata/wrappers/resources"
	guest "github.com/amritraj7237/wazero-components/testdata/wrappers/tinygoguest"
	values "github.com/amritraj7237/wazero-components/testdata/wrappers/values"
	"github.com/amritraj7237/wazero-components/witgen"
)

func TestWITGoldens(t *testing.T) {
	if _, err := exec.LookPath("wasm-tools"); err != nil {
		t.Skip("wasm-tools is required to verify WIT golden files")
	}
	paths, err := filepath.Glob("../testdata/*.wit")
	if err != nil || len(paths) == 0 {
		t.Fatalf("could not enumerate WIT fixtures: %v", err)
	}
	for _, path := range paths {
		base := strings.TrimSuffix(filepath.Base(path), ".wit")
		t.Run(base, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			resolved, err := witgen.ReadWIT(ctx, path)
			if err != nil {
				t.Fatal(err)
			}
			pkg := strings.ReplaceAll(base, "-", "")
			output, err := witgen.Generate(resolved, witgen.Options{Package: pkg})
			if err != nil {
				t.Fatal(err)
			}
			golden, err := os.ReadFile(filepath.Join("..", "testdata", "wrappers", pkg, "bindings.go"))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(output, bytes.ReplaceAll(golden, []byte("\r\n"), []byte("\n"))) {
				t.Fatalf("%s wrappers differ from the golden file", base)
			}
			build := exec.CommandContext(ctx, "go", "build", "./testdata/wrappers/"+pkg)
			build.Dir = ".."
			if out, err := build.CombinedOutput(); err != nil {
				t.Fatalf("compile %s: %v\n%s", pkg, err, out)
			}
		})
	}
}

func instance(t *testing.T, file string, imports host.Imports) *host.Instance {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "testdata", file+".wasm"))
	if err != nil {
		t.Fatal(err)
	}
	component, err := host.Load(raw)
	if err != nil {
		t.Fatal(err)
	}
	i, err := component.Instantiate(context.Background(), imports)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = i.Close(context.Background()) })
	return i
}

func TestTypedGuestCalls(t *testing.T) {
	ctx := context.Background()
	greet := instance(t, "greet", nil)
	typed, err := greeting.NewGreeting(greet).Greet(ctx, "नमस्ते")
	raw, rawErr := greet.Call(ctx, "greet", "नमस्ते")
	if err != nil || rawErr != nil || typed != raw {
		t.Fatalf("typed greet = %v, %v, raw = %v, %v", typed, err, raw, rawErr)
	}
	// An explicit empty interface name selects a freestanding export.
	named, err := interfaces.NewGreeter(greet, "").Greet(ctx, "नमस्ते")
	if named != typed || err != nil {
		t.Fatalf("interface client = %v, %v", named, err)
	}

	valueInstance := instance(t, "values", nil)
	input := values.Sample{
		Boolean: true, SEight: -128, UEight: 255, SSixtyFour: -1 << 63,
		USixtyFour: 1<<64 - 1, Letter: '🌱', Text: "café",
		Selected: values.Choice{Case: "large", PayloadLarge: 1<<64 - 1},
		State:    values.StateDone, Permissions: values.Permissions{values.PermissionsFlagRead},
		Bytes: []byte{0, 255}, Rows: []values.Row{{}},
		Pair:   values.Tuple7{Item0: "go", Item1: 21},
		Result: values.Result8{OK: false, Error: 9},
	}
	got, err := values.NewValues(valueInstance).Identity(ctx, input)
	raw, rawErr = valueInstance.Call(ctx, "identity", witgen.Argument(input))
	rawTyped, decodeErr := witgen.Result[values.Sample](raw, rawErr)
	if err != nil || decodeErr != nil || !reflect.DeepEqual(input, got) || !reflect.DeepEqual(rawTyped, got) {
		t.Fatalf("typed value = %#v (%v), untyped = %#v (%v)", got, err, rawTyped, decodeErr)
	}

	resourceInstance := instance(t, "resources", nil)
	counters := resources.NewCounters(resourceInstance, "")
	counter, err := counters.NewCounter(ctx, 41)
	if err != nil {
		t.Fatal(err)
	}
	count, err := counters.CounterRead(ctx, counter)
	raw, rawErr = resourceInstance.Call(ctx, "[method]counter.read", counter.Resource)
	if err != nil || rawErr != nil || count != raw {
		t.Fatalf("typed resource = %v, %v, raw = %v, %v", count, err, raw, rawErr)
	}
	if err := counter.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if drops, err := counters.Drops(ctx); err != nil || drops != 41 {
		t.Fatalf("resource drops = %v, %v", drops, err)
	}
}

type doubler struct{}

func (doubler) Double(_ context.Context, value uint32) (uint32, error) {
	if value == 0 {
		return 0, errors.New("zero rejected")
	}
	return value * 2, nil
}

func TestTypedTinyGoImports(t *testing.T) {
	ctx := context.Background()
	imports := make(host.Imports)
	if err := guest.RegisterHost(imports, doubler{}); err != nil {
		t.Fatal(err)
	}
	i := instance(t, "tinygo-guest", imports)
	value, err := guest.NewGuest(i).Run(ctx, 21)
	raw, rawErr := i.Call(ctx, "run", uint32(21))
	if err != nil || rawErr != nil || value != raw || value != 43 {
		t.Fatalf("typed TinyGo = %v, %v, raw = %v, %v", value, err, raw, rawErr)
	}
	if _, err := guest.NewGuest(i).Run(ctx, 0); err == nil || !strings.Contains(err.Error(), "zero rejected") {
		t.Fatalf("typed import did not propagate the trap: %v", err)
	}
	named := make(host.Imports)
	if err := interfaces.RegisterHost(named, doubler{}); err != nil || named["calls#double"] == nil {
		t.Fatalf("named import registration failed: %v", err)
	}
}
