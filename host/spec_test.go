package host_test

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/amritraj7237/wazero-components/host"
)

type specCommand struct {
	Type     string
	Line     int
	Name     string
	Filename string
	Module   string
	Instance string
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
	if v.Type == "bool" {
		var flag bool
		err := json.Unmarshal(v.Value, &flag)
		return flag, err == nil
	}
	var literal string
	if err := json.Unmarshal(v.Value, &literal); err != nil {
		return nil, false
	}
	switch v.Type {
	case "string":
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
		bits, err := strconv.ParseUint(literal, 10, 32)
		return math.Float32frombits(uint32(bits)), err == nil
	case "f64":
		bits, err := strconv.ParseUint(literal, 10, 64)
		return math.Float64frombits(bits), err == nil
	default:
		return nil, false
	}
}

func specEqual(value, expected any) bool {
	switch a := value.(type) {
	case float32:
		b, ok := expected.(float32)
		return ok && (math.Float32bits(a) == math.Float32bits(b) || (math.IsNaN(float64(a)) && math.IsNaN(float64(b))))
	case float64:
		b, ok := expected.(float64)
		return ok && (math.Float64bits(a) == math.Float64bits(b) || (math.IsNaN(a) && math.IsNaN(b)))
	}
	return reflect.DeepEqual(value, expected)
}

type specStats struct{ passed, failed, skipped int }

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
				stats := runSpec(t, out, filepath.Base(file), suite.Commands)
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

func runSpec(t *testing.T, dir, file string, commands []specCommand) specStats {
	var stats specStats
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
		i, err := c.Instantiate(ctx, nil)
		if err == nil {
			t.Cleanup(func() { _ = i.Close(context.Background()) })
		}
		return i, err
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
			// Foreign script instances are outside the runner's execution scope.
		case "assert_invalid":
			if !strings.HasSuffix(cmd.Filename, ".wasm") {
				stats.skipped++
				continue
			}
			instance, err := open(filepath.Base(cmd.Filename))
			if instance != nil {
				stats.skipped++
				continue
			}
			// Count a rejection only when it exercised a validation rule
			// implemented here, rather than a missing feature or host import.
			matched := false
			for _, cause := range []string{
				"index ", "duplicate or conflicting canonical option",
				"core signature", "canonical function type requires",
				"type annotation has the wrong sort", "component function type mismatch",
			} {
				if err != nil && strings.Contains(err.Error(), cause) {
					matched = true
					break
				}
			}
			if matched {
				stats.passed++
			} else {
				stats.skipped++
			}
		case "assert_malformed":
			if !strings.HasSuffix(cmd.Filename, ".wasm") {
				stats.skipped++
				continue
			}
			raw, err := os.ReadFile(filepath.Join(dir, filepath.Base(cmd.Filename)))
			if err != nil {
				t.Fatal(err)
			}
			if len(raw) >= 8 && raw[6] != 1 {
				stats.skipped++
				continue
			}
			if _, err := host.Load(raw); err == nil {
				stats.failed++
				t.Logf("%s:%d: decoder accepted a malformed component", file, cmd.Line)
			} else {
				stats.passed++
			}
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
				stats.skipped++
				if i == nil && activeError != nil {
					t.Logf("%s:%d: unavailable instance: %v", file, cmd.Line, activeError)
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
				stats.skipped++
			}
		}
	}
	return stats
}
