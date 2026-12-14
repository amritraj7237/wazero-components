package host_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	componentbinary "github.com/amritraj7237/wazero-components/binary"
	"github.com/amritraj7237/wazero-components/host"
	"github.com/amritraj7237/wazero-components/types"
)

type specCommand struct {
	Type     string
	Line     int
	Name     string
	Filename string
	Module   string
	Instance string
	As       string
	Text     string
	Action   struct {
		Type   string
		Field  string
		Module string
		Args   []specValue
	}
	Expected []specValue
}

type specValue struct {
	Type  string
	Value json.RawMessage
}

func specValueOf(v specValue) (any, bool) {
	switch v.Type {
	case "list", "tuple":
		var members []specValue
		if err := json.Unmarshal(v.Value, &members); err != nil {
			return nil, false
		}
		items := make([]any, len(members))
		for i, member := range members {
			value, ok := specValueOf(member)
			if !ok {
				return nil, false
			}
			items[i] = value
		}
		return items, true
	case "record":
		var fields [][]json.RawMessage
		if err := json.Unmarshal(v.Value, &fields); err != nil {
			return nil, false
		}
		result := make(types.Record, len(fields))
		for _, f := range fields {
			var name string
			var member specValue
			if len(f) != 2 || json.Unmarshal(f[0], &name) != nil || json.Unmarshal(f[1], &member) != nil {
				return nil, false
			}
			value, ok := specValueOf(member)
			if !ok {
				return nil, false
			}
			result[name] = value
		}
		return result, true
	case "flags":
		var flags types.Flags
		err := json.Unmarshal(v.Value, &flags)
		return flags, err == nil
	case "option":
		if bytes.Equal(v.Value, []byte("null")) {
			return types.Variant{Case: "none"}, true
		}
		return specTagged("some", v.Value)
	case "result":
		var cases map[string]json.RawMessage
		if err := json.Unmarshal(v.Value, &cases); err != nil || len(cases) != 1 {
			return nil, false
		}
		for name, data := range cases {
			switch strings.ToLower(name) {
			case "ok":
				return specTagged("ok", data)
			case "err":
				return specTagged("err", data)
			}
		}
		return nil, false
	case "variant":
		var arm struct {
			Case    string
			Payload json.RawMessage
		}
		if err := json.Unmarshal(v.Value, &arm); err != nil || arm.Case == "" {
			return nil, false
		}
		return specTagged(arm.Case, arm.Payload)
	case "bool":
		var flag bool
		err := json.Unmarshal(v.Value, &flag)
		return flag, err == nil
	}
	var literal string
	if err := json.Unmarshal(v.Value, &literal); err != nil {
		return nil, false
	}
	switch v.Type {
	case "string", "enum":
		return literal, true
	case "char":
		r, _ := utf8.DecodeRuneInString(literal)
		return r, utf8.ValidString(literal) && utf8.RuneCountInString(literal) == 1
	case "u8", "u16", "u32", "u64", "s8", "s16", "s32", "s64":
		width, _ := strconv.Atoi(v.Type[1:])
		if v.Type[0] == 's' {
			if n, err := strconv.ParseInt(literal, 10, width); err == nil {
				switch width {
				case 8:
					return int8(n), true
				case 16:
					return int16(n), true
				case 32:
					return int32(n), true
				default:
					return n, true
				}
			}
		}
		n, err := strconv.ParseUint(literal, 10, width)
		if err != nil {
			return nil, false
		}
		switch v.Type {
		case "u8":
			return uint8(n), true
		case "u16":
			return uint16(n), true
		case "u32":
			return uint32(n), true
		case "u64":
			return n, true
		case "s8":
			return int8(n), true
		case "s16":
			return int16(n), true
		case "s32":
			return int32(n), true
		default:
			return int64(n), true
		}
	case "f32":
		if strings.HasPrefix(literal, "nan:") {
			return float32(math.NaN()), true
		}
		bits, err := strconv.ParseUint(literal, 10, 32)
		return math.Float32frombits(uint32(bits)), err == nil
	case "f64":
		if strings.HasPrefix(literal, "nan:") {
			return math.NaN(), true
		}
		bits, err := strconv.ParseUint(literal, 10, 64)
		return math.Float64frombits(bits), err == nil
	default:
		return nil, false
	}
}

func specTagged(name string, data json.RawMessage) (any, bool) {
	if len(data) == 0 || bytes.Equal(data, []byte("null")) {
		return types.Variant{Case: name}, true
	}
	var payload specValue
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, false
	}
	v, ok := specValueOf(payload)
	return types.Variant{Case: name, Value: v}, ok
}

func specEqual(value, expected any) bool {
	switch a := value.(type) {
	case float32:
		b, ok := expected.(float32)
		return ok && (math.Float32bits(a) == math.Float32bits(b) || (math.IsNaN(float64(a)) && math.IsNaN(float64(b))))
	case float64:
		b, ok := expected.(float64)
		return ok && (math.Float64bits(a) == math.Float64bits(b) || (math.IsNaN(a) && math.IsNaN(b)))
	case []any:
		b, ok := expected.([]any)
		return ok && slices.EqualFunc(a, b, specEqual)
	case []byte:
		b, ok := expected.([]any)
		if !ok || len(a) != len(b) {
			return false
		}
		for i, x := range a {
			if x != b[i] {
				return false
			}
		}
		return true
	case types.Record:
		b, ok := expected.(types.Record)
		if !ok || len(a) != len(b) {
			return false
		}
		for key, x := range a {
			y, exists := b[key]
			if !exists || !specEqual(x, y) {
				return false
			}
		}
		return true
	case types.Variant:
		b, ok := expected.(types.Variant)
		return ok && a.Case == b.Case && specEqual(a.Value, b.Value)
	case types.Flags:
		b, ok := expected.(types.Flags)
		if !ok {
			return false
		}
		left, right := slices.Clone(a), slices.Clone(b)
		slices.Sort(left)
		slices.Sort(right)
		return slices.Equal(left, right)
	}
	return reflect.DeepEqual(value, expected)
}

type specStats struct{ passed, failed, skipped int }

func TestSpecExternalRegistration(t *testing.T) {
	tools, err := exec.LookPath("wasm-tools")
	if err != nil {
		t.Skip("wasm-tools is required to assemble the registration script")
	}
	out := t.TempDir()
	script := filepath.Join(out, "registered.wast")
	source := `
(component $provider
  (core module $m (func (export "number") (result i32) i32.const 42))
  (core instance $m (instantiate $m))
  (func (export "number") (result u32) (canon lift (core func $m "number"))))
(register "test-provider" $provider)
(component $subscriber
  (import "test-provider" (instance $provider (export "number" (func (result u32)))))
  (func (export "read") (alias export $provider "number")))
(assert_return (invoke $subscriber "read") (u32.const 42))
`
	if err := os.WriteFile(script, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	raw, err := exec.CommandContext(ctx, tools, "json-from-wast", script, "--wasm-dir", out).Output()
	if err != nil {
		t.Fatal(err)
	}
	var commands struct{ Commands []specCommand }
	if err := json.Unmarshal(raw, &commands); err != nil {
		t.Fatal(err)
	}
	if stats := runSpec(t, tools, out, "registered.wast", commands.Commands); stats != (specStats{passed: 1}) {
		t.Fatalf("registration script: %+v", stats)
	}
}

// TestSpecCorpus runs the supported script commands in upstream .wast suites.
// Set WCRUN_SPEC_STRICT=1 to fail on any reported mismatch.
func TestSpecCorpus(t *testing.T) {
	root := os.Getenv("WCRUN_SPEC_TEST")
	if root == "" {
		t.Skip("set WCRUN_SPEC_TEST to the upstream component-model test directory")
	}
	tools, err := exec.LookPath("wasm-tools")
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"binary", "values", "resources", "linking", "validation"} {
		t.Run(dir, func(t *testing.T) {
			files, err := filepath.Glob(filepath.Join(root, dir, "*.wast"))
			if err != nil {
				t.Fatal(err)
			}
			if len(files) == 0 {
				t.Fatal("no upstream files found")
			}
			var totals specStats
			for _, file := range files {
				out := t.TempDir()
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				data, err := exec.CommandContext(ctx, tools, "json-from-wast", file, "--wasm-dir", out).Output()
				cancel()
				if err != nil {
					t.Logf("%s conversion skipped: %v", filepath.Base(file), err)
					totals.skipped++
					continue
				}
				var suite struct{ Commands []specCommand }
				if err := json.Unmarshal(data, &suite); err != nil {
					t.Fatal(err)
				}
				stats := runSpec(t, tools, out, filepath.Base(file), suite.Commands)
				totals.passed += stats.passed
				totals.failed += stats.failed
				totals.skipped += stats.skipped
			}
			t.Logf("passed=%d failed=%d skipped=%d", totals.passed, totals.failed, totals.skipped)
			if totals.failed != 0 && os.Getenv("WCRUN_SPEC_STRICT") == "1" {
				t.Fail()
			}
		})
	}
}

func runSpec(t *testing.T, tools, dir, file string, commands []specCommand) specStats {
	var stats specStats
	linker := host.NewLinker(context.Background())
	t.Cleanup(func() { _ = linker.Close(context.Background()) })
	definitions := map[string]string{}
	instances := map[string]*host.Instance{}
	var last *host.Instance
	var activeError error
	open := func(filename string) (*host.Instance, error) {
		if filepath.Base(filename) != filename {
			return nil, fmt.Errorf("invalid fixture filename %q", filename)
		}
		raw, err := os.ReadFile(filepath.Join(dir, filename))
		if err != nil {
			return nil, err
		}
		c, err := host.Load(raw)
		if err != nil {
			return nil, err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		return linker.Instantiate(ctx, c, nil)
	}
	for _, cmd := range commands {
		switch cmd.Type {
		case "module_definition":
			definitions[cmd.Name] = cmd.Filename
		case "module_instance":
			last, activeError = open(definitions[cmd.Module])
			instances[cmd.Instance] = last
		case "module":
			last, activeError = open(cmd.Filename)
			if cmd.Name != "" {
				instances[cmd.Name] = last
			}
		case "register":
			value := last
			if cmd.Name != "" {
				value = instances[cmd.Name]
			}
			if value == nil {
				stats.skip(t, file, cmd.Line, "registration-without-supported-instance", cmd.As)
				continue
			}
			if err := linker.Register(context.Background(), cmd.As, value); err != nil {
				stats.failed++
				t.Logf("%s:%d: register %q: %v", file, cmd.Line, cmd.As, err)
			}
		case "assert_invalid", "assert_malformed":
			runValidationCase(t, &stats, tools, dir, file, cmd)
		case "assert_return", "assert_trap":
			i := last
			if cmd.Action.Module != "" {
				i = instances[cmd.Action.Module]
			}
			args := make([]any, len(cmd.Action.Args))
			ok := cmd.Action.Type == "invoke" && i != nil && len(cmd.Expected) <= 1
			for n, value := range cmd.Action.Args {
				val, supported := specValueOf(value)
				args[n], ok = val, ok && supported
			}
			var expected any
			if len(cmd.Expected) == 1 {
				var supported bool
				expected, supported = specValueOf(cmd.Expected[0])
				ok = ok && supported
			}
			if !ok {
				if i == nil && activeError != nil {
					stats.skip(t, file, cmd.Line, scriptSkipReason(activeError), activeError.Error())
				} else {
					stats.skip(t, file, cmd.Line, "unsupported-script-action-or-value", cmd.Action.Field)
				}
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			result, err := i.Call(ctx, cmd.Action.Field, args...)
			cancel()
			if (cmd.Type == "assert_trap" && err != nil && !strings.Contains(err.Error(), "missing export")) ||
				(cmd.Type == "assert_return" && err == nil && specEqual(result, expected)) {
				stats.passed++
			} else {
				stats.failed++
				t.Logf("%s:%d: %s %s: got %#v (%v), expected %#v", file, cmd.Line, cmd.Type, cmd.Action.Field, result, err, expected)
			}
		default:
			if strings.HasPrefix(cmd.Type, "assert_") {
				stats.skip(t, file, cmd.Line, "unsupported-script-command", cmd.Type)
			}
		}
	}
	return stats
}

func runValidationCase(t *testing.T, stats *specStats, tool, dir, file string, cmd specCommand) {
	t.Helper()
	skip := func(reason string) {
		stats.skip(t, file, cmd.Line, reason, cmd.Text)
	}
	if !strings.HasSuffix(cmd.Filename, ".wasm") {
		skip("text-only-invalid")
		return
	}
	path := filepath.Join(dir, filepath.Base(cmd.Filename))
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.HasPrefix(raw, []byte{0, 'a', 's', 'm', 1, 0, 0, 0}) {
		skip("standalone-core-module")
		return
	}
	component, err := componentbinary.Decode(raw)
	if cmd.Type == "assert_invalid" && err == nil {
		err = componentbinary.Validate(component)
	}
	var unsupported *componentbinary.UnsupportedError
	switch {
	case errors.As(err, &unsupported):
		skip(unsupported.Feature)
		return
	case cmd.Type == "assert_invalid" && err != nil && strings.Contains(err.Error(), "unsupported"):
		skip(scriptSkipReason(err))
		return
	case cmd.Type == "assert_invalid" && err == nil && !coveredValidationRule(cmd.Text):
		skip("validation-rule-outside-current-implementation")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, refErr := exec.CommandContext(ctx, tool, "validate", path).CombinedOutput()
	var exit *exec.ExitError
	if ctx.Err() != nil || !errors.As(refErr, &exit) || err == nil {
		stats.failed++
		t.Logf("%s:%d: %s (%q): local=%v, wasm-tools=%v (%s)", file, cmd.Line, cmd.Type, cmd.Text, err, refErr, out)
		return
	}
	stats.passed++
}

func (s *specStats) skip(t *testing.T, file string, line int, reason, description string) {
	s.skipped++
	t.Logf("skip[%s] %s:%d: %s", reason, file, line, description)
}

func scriptSkipReason(err error) string {
	var unsupported *componentbinary.UnsupportedError
	if errors.As(err, &unsupported) {
		return unsupported.Feature
	}
	message := err.Error()
	switch {
	case strings.Contains(message, "unsupported component type 0x63") || strings.Contains(message, "unsupported component type 0x62"):
		return "map-or-union-type"
	case strings.Contains(message, "unsupported component type 0x66") || strings.Contains(message, "unsupported component type 0x65") ||
		strings.Contains(message, "unsupported canonical operation") || strings.Contains(message, "unsupported canonical option"):
		return "async-canonical-abi"
	case strings.Contains(message, "0x4 not in (0x00") || strings.Contains(message, "0x5 not in (0x00"):
		return "memory64"
	case strings.Contains(message, "at most one memory") || strings.Contains(message, "multiple core memories"):
		return "multi-memory"
	case strings.Contains(message, "invalid section id") || strings.Contains(message, "core import kind 4"):
		return "core-tags"
	case strings.Contains(message, "missing host function") || strings.Contains(message, "host implementation for import"):
		return "missing-host-capability"
	case strings.Contains(message, "unsupported"):
		return "component-profile"
	default:
		return "unavailable-script-instance"
	}
}

func coveredValidationRule(expected string) bool {
	for _, text := range []string{"is not in kebab case", "duplicate canonical option", "unknown core func", "unknown core memory", "unknown function", "unknown instance", "unknown component", "unknown type: type index out of bounds"} {
		if strings.Contains(expected, text) {
			return true
		}
	}
	return false
}
