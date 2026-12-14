package host_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/amritraj7237/wazero-components/host"
	"github.com/amritraj7237/wazero-components/types"
)

func fixture(t testing.TB, name string) *host.Component {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "testdata", name+".wasm"))
	if err != nil {
		t.Fatal(err)
	}
	component, err := host.Load(raw)
	if err != nil {
		t.Fatal(err)
	}
	return component
}

func instantiate(t testing.TB, name string, imports host.Imports) *host.Instance {
	t.Helper()
	instance, err := fixture(t, name).Instantiate(context.Background(), imports)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = instance.Close(context.Background()) })
	return instance
}

func call(t testing.TB, i *host.Instance, name string, args ...any) any {
	t.Helper()
	result, err := i.Call(context.Background(), name, args...)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return result
}

func ExampleComponent() {
	ctx := context.Background()
	data, _ := os.ReadFile("../testdata/add.wasm")
	component, err := host.Load(data)
	if err != nil {
		panic(err)
	}
	instance, err := component.Instantiate(ctx, nil)
	if err != nil {
		panic(err)
	}
	defer instance.Close(ctx)
	value, err := instance.Call(ctx, "add", uint32(20), uint32(22))
	if err != nil {
		panic(err)
	}
	fmt.Println(value)
	// Output: 42
}

func TestTextAndPostReturn(t *testing.T) {
	i := instantiate(t, "greet", nil)
	for _, text := range []string{"", "bob", "café", "नमस्ते 🌎", strings.Repeat("a", 1024)} {
		if got := call(t, i, "greet", text); got != "Hello, "+text {
			t.Errorf("greet(%q) = %q", text, got)
		}
		for _, name := range []string{"echo-utf16", "echo-compact"} {
			if got := call(t, i, name, text); got != text {
				t.Errorf("%s(%q) = %q", name, text, got)
			}
		}
	}
	if got := call(t, i, "post-count"); got != uint32(15) {
		t.Fatalf("post-return count = %v", got)
	}
	for _, tc := range []struct {
		name string
		args []any
		want string
	}{
		{"greet", []any{"\xff"}, "UTF-8"},
		{"bad-utf8", nil, "UTF-8"},
		{"bad-realloc", []any{"long enough"}, "memory range"},
	} {
		_, err := i.Call(context.Background(), tc.name, tc.args...)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s got %v, want %q", tc.name, err, tc.want)
		}
	}
}

func TestNestedImports(t *testing.T) {
	c := fixture(t, "nested")
	if i, err := c.Instantiate(context.Background(), nil); err == nil {
		i.Close(context.Background())
		t.Fatal("missing host function was accepted")
	}
	i := instantiate(t, "nested", host.Imports{"double": func(ctx context.Context, args []any) (any, error) {
		if args[0] == uint32(0) {
			return nil, errors.New("zero rejected by callback")
		}
		return args[0].(uint32) * 2, nil
	}})
	if got := call(t, i, "nested#call", uint32(20)); got != uint32(41) {
		t.Fatalf("nested call returned %v", got)
	}
	if _, err := i.Call(context.Background(), "nested#call", uint32(0)); err == nil ||
		!strings.Contains(err.Error(), "zero rejected by callback") {
		t.Fatalf("expected callback trap, got %v", err)
	}
}

func TestResources(t *testing.T) {
	i := instantiate(t, "resources", nil)
	r, ok := call(t, i, "[constructor]counter", uint32(11)).(*host.Resource)
	if !ok {
		t.Fatal("constructor did not return an owned handle")
	}
	if got := call(t, i, "[method]counter.read", r); got != uint32(11) {
		t.Fatalf("borrowed read = %v", got)
	}
	call(t, i, "dispose", r)
	if got := call(t, i, "drops"); got != uint32(11) {
		t.Fatalf("guest destructor read = %v", got)
	}
	if _, err := i.Call(context.Background(), "[method]counter.read", r); err == nil {
		t.Fatal("moved handle was accepted")
	}
	r = call(t, i, "[constructor]counter", uint32(8)).(*host.Resource)
	if err := r.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := call(t, i, "drops"); got != uint32(19) {
		t.Fatalf("host destructor read = %v", got)
	}
}

func TestWASIHello(t *testing.T) {
	var output bytes.Buffer
	i := instantiate(t, "wasi-hello", host.WASI(host.WASIConfig{Stdout: &output}))
	if got := call(t, i, "wasi:cli/run@0.2.0#run"); got != (types.Variant{Case: "ok"}) {
		t.Fatalf("WASI run status = %#v", got)
	}
	if got := output.String(); got != "Hello from WASI!\n" {
		t.Fatalf("WASI stdout = %q", got)
	}
}

func TestWASIEnvironment(t *testing.T) {
	env := [][2]string{{"LANG", "hi_IN.UTF-8"}, {"MESSAGE", "नमस्ते"}, {"EMPTY", ""}}
	i := instantiate(t, "wasi-environment", host.WASI(host.WASIConfig{Environment: env}))
	expected := []any{[]any{"LANG", "hi_IN.UTF-8"}, []any{"MESSAGE", "नमस्ते"}, []any{"EMPTY", ""}}
	for range 2 {
		if got := call(t, i, "environment"); !reflect.DeepEqual(got, expected) {
			t.Fatalf("environment = %#v, want %#v", got, expected)
		}
	}
}

func TestGuestValueRoundTrips(t *testing.T) {
	i := instantiate(t, "values", nil)
	r := rand.New(rand.NewPCG(15, 47))
	texts := []string{"", "hi", "über", "नमस्ते 🏔️"}
	for n := range 96 {
		text := texts[n%len(texts)]
		selected := types.Variant{Case: "small", Value: r.Float32()}
		result := types.Variant{Case: "ok", Value: text}
		flags := types.Flags{}
		if n%2 != 0 {
			selected = types.Variant{Case: "large", Value: r.Uint64()}
			result = types.Variant{Case: "err", Value: r.Uint32()}
			flags = types.Flags{"read", "sync"}
		}
		bytes := []byte{byte(r.Uint64()), byte(r.Uint64())}
		rows := []any{
			types.Record{"item": types.Variant{Case: "none"}},
			types.Record{"item": types.Variant{Case: "some", Value: text}},
		}
		if n%3 == 0 {
			rows, bytes = []any{}, []byte{}
		}
		input := types.Record{
			"boolean": n%2 == 0, "s-eight": int8(r.Uint64()), "u-eight": uint8(r.Uint64()),
			"s-sixteen": int16(r.Uint64()), "u-sixteen": uint16(r.Uint64()),
			"s-thirty-two": int32(r.Uint32()), "u-thirty-two": r.Uint32(),
			"s-sixty-four": int64(r.Uint64()), "u-sixty-four": r.Uint64(),
			"f-thirty-two": r.Float32(), "f-sixty-four": r.Float64(),
			"letter": '🏔', "text": text, "bytes": bytes, "rows": rows, "pair": []any{text, r.Uint32()},
			"selected": selected, "state": []string{"ready", "done"}[n%2], "result": result, "permissions": flags,
		}
		if n == 0 {
			input["s-sixty-four"], input["u-sixty-four"] = int64(-1<<63), uint64(1<<64-1)
		}
		if output := call(t, i, "identity", input); !reflect.DeepEqual(output, input) {
			t.Fatalf("sample %d returned %#v, expected %#v", n, output, input)
		}
	}
}

func TestTinyGoGuest(t *testing.T) {
	i := instantiate(t, "tinygo-guest", host.Imports{"double": func(_ context.Context, args []any) (any, error) {
		return args[0].(uint32) * 2, nil
	}})
	if got := call(t, i, "run", uint32(21)); got != uint32(43) {
		t.Fatalf("TinyGo guest returned %v", got)
	}
}

func TestLoadValidationOptions(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "testdata", "add.wasm"))
	if err != nil {
		t.Fatal(err)
	}
	bad := bytes.ReplaceAll(raw, []byte("add"), []byte("Add"))
	if _, err := host.Load(bad); err == nil || !strings.Contains(err.Error(), "kebab-case") {
		t.Fatalf("default loader accepted an invalid export name: %v", err)
	}
	if _, err := host.LoadWithOptions(bad, host.LoadOptions{SkipValidation: true}); err != nil {
		t.Fatalf("opt-out did not skip static validation: %v", err)
	}
}

func TestWasmtimeDifferential(t *testing.T) {
	wasmtime, err := exec.LookPath("wasmtime")
	if err != nil {
		t.Skip("install wasmtime to enable differential tests")
	}
	for _, tc := range []struct {
		fixture, expression, export string
		args                        []any
		trap                        bool
	}{
		{"add", "add(20,42)", "add", []any{uint32(20), uint32(42)}, false},
		{"add", "trap()", "trap", nil, true},
		{"greet", `greet("नमस्ते")`, "greet", []any{"नमस्ते"}, false},
		{"greet", `echo-utf16("🍰")`, "echo-utf16", []any{"🍰"}, false},
		{"greet", `echo-compact("über")`, "echo-compact", []any{"über"}, false},
		{"greet", "bad-utf8()", "bad-utf8", nil, true},
	} {
		t.Run(tc.expression, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			output, refErr := exec.CommandContext(ctx, wasmtime, "run", "-C", "cache=n", "--invoke", tc.expression, filepath.Join("..", "testdata", tc.fixture+".wasm")).CombinedOutput()
			if tc.trap {
				_, err := instantiate(t, tc.fixture, nil).Call(ctx, tc.export, tc.args...)
				message := "unreachable"
				if tc.export == "bad-utf8" {
					message = "utf-8"
				}
				if refErr == nil || err == nil || !strings.Contains(strings.ToLower(string(output)), message) ||
					!strings.Contains(strings.ToLower(err.Error()), message) {
					t.Fatalf("expected traps in both runtimes, reference=%v (%s), Go=%v", refErr, output, err)
				}
				return
			}
			if refErr != nil {
				t.Fatalf("%v: %s", refErr, output)
			}
			got := call(t, instantiate(t, tc.fixture, nil), tc.export, tc.args...)
			reference := strings.TrimSpace(string(output))
			if s, ok := got.(string); ok {
				ref, err := readWaveString(reference)
				if err != nil {
					t.Fatal(err)
				}
				reference, got = ref, s
			}
			if fmt.Sprint(got) != reference {
				t.Fatalf("Go=%v, Wasmtime=%s", got, output)
			}
		})
	}
}

var waveEscape = regexp.MustCompile(`\\u\{([a-fA-F0-9]+)\}`)

func readWaveString(source string) (string, error) {
	quoted := waveEscape.ReplaceAllStringFunc(source, func(match string) string {
		value, err := strconv.ParseUint(match[3:len(match)-1], 16, 32)
		if err != nil {
			return match
		}
		return fmt.Sprintf(`\U%08X`, value)
	})
	return strconv.Unquote(quoted)
}

func BenchmarkComponent(b *testing.B) {
	b.Run("add", func(b *testing.B) {
		i := instantiate(b, "add", nil)
		ctx := context.Background()
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if _, err := i.Call(ctx, "add", uint32(20), uint32(22)); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("string-1KiB", func(b *testing.B) {
		i := instantiate(b, "greet", nil)
		arg := strings.Repeat("x", 1024)
		ctx := context.Background()
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if _, err := i.Call(ctx, "greet", arg); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("list-10k-records", func(b *testing.B) {
		i := instantiate(b, "list-records", nil)
		values := make([]struct {
			Number  uint64
			Enabled bool
		}, 10_000)
		ctx := context.Background()
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if _, err := i.Call(ctx, "echo", values); err != nil {
				b.Fatal(err)
			}
		}
	})
}
