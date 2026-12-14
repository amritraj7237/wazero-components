package abi

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/amritraj7237/wazero-components/types"
)

var kinds = map[string]types.Kind{
	"bool": types.Bool, "s8": types.S8, "u8": types.U8, "s16": types.S16,
	"u16": types.U16, "s32": types.S32, "u32": types.U32, "s64": types.S64,
	"u64": types.U64, "f32": types.F32, "f64": types.F64, "char": types.Char,
	"string": types.String, "record": types.RecordKind, "tuple": types.Tuple,
	"option": types.Option, "variant": types.VariantKind, "result": types.ResultKind,
	"list": types.List, "flags": types.FlagsKind, "enum": types.Enum,
}

func valueType(shape any) *types.Type {
	switch expr := shape.(type) {
	case nil:
		return nil
	case string:
		return &types.Type{Kind: kinds[expr]}
	case []any:
		name := expr[0].(string)
		v := &types.Type{Kind: kinds[name]}
		if v.Kind == types.FlagsKind || v.Kind == types.Enum {
			for i := 0; i < int(expr[1].(float64)); i++ {
				v.Fields = append(v.Fields, types.Field{Name: fmt.Sprintf("item-%d", i)})
			}
			return v
		}
		for i, member := range expr[1:] {
			label := fmt.Sprintf("field-%d", i)
			if v.Kind == types.ResultKind {
				label = []string{"ok", "err"}[i]
			}
			v.Fields = append(v.Fields, types.Field{Name: label, Type: valueType(member)})
		}
		return v
	default:
		panic("unexpected test shape")
	}
}

func referenceCases(t testing.TB) []struct {
	Kind  any
	Size  uint32
	Align uint32
	Flat  []string
} {
	t.Helper()
	var fixtures []struct {
		Kind  any
		Size  uint32
		Align uint32
		Flat  []string
	}
	data, err := os.ReadFile("../testdata/layout-reference.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &fixtures); err != nil {
		t.Fatal(err)
	}
	return fixtures
}

func TestSpecReferenceLayouts(t *testing.T) {
	cases := referenceCases(t)
	if len(cases) < 100 {
		t.Fatal("expected at least 100 independently generated layout cases")
	}
	flatNames := map[byte]string{I32: "i32", I64: "i64", F32: "f32", F64: "f64"}
	for _, c := range cases {
		actual, err := Describe(valueType(c.Kind))
		if err != nil {
			t.Fatal(err)
		}
		var flat []string
		for _, name := range actual.Flat {
			flat = append(flat, flatNames[name])
		}
		if actual.Align != c.Align || actual.Size != c.Size || !slices.Equal(flat, c.Flat) {
			t.Errorf("%v got (%d,%d,%v) want (%d,%d,%v)", c.Kind, actual.Size, actual.Align, flat, c.Size, c.Align, c.Flat)
		}
	}
}

type testMemory []byte

func (m testMemory) Read(offset, count uint32) ([]byte, bool) {
	if uint64(offset)+uint64(count) > uint64(len(m)) {
		return nil, false
	}
	return m[offset : offset+count], true
}

func (m testMemory) Write(offset uint32, value []byte) bool {
	p, ok := m.Read(offset, uint32(len(value)))
	if ok {
		copy(p, value)
	}
	return ok
}

func testAdapter(memory testMemory, encoding Encoding) *Adapter {
	var next uint32 = 256
	return &Adapter{Memory: memory, Encoding: encoding, Realloc: func(_ context.Context, _, _, a, n uint32) (uint32, error) {
		ptr := align(next, a)
		next = ptr + n
		return ptr, nil
	}}
}

func randomValue(typ *types.Type, r *rand.Rand) any {
	if typ == nil {
		return nil
	}
	switch typ.Kind {
	case types.Bool:
		return r.IntN(2) == 0
	case types.S8:
		return int8(r.Uint64())
	case types.U8:
		return uint8(r.Uint64())
	case types.S16:
		return int16(r.Uint64())
	case types.U16:
		return uint16(r.Uint64())
	case types.S32:
		return int32(r.Uint64())
	case types.U32:
		return uint32(r.Uint64())
	case types.S64:
		return int64(r.Uint64())
	case types.U64:
		return r.Uint64()
	case types.F32:
		return r.Float32() * math.MaxFloat32
	case types.F64:
		return r.Float64() * math.MaxFloat64
	case types.Char:
		return []rune{'x', 'ä', '₹', '🌻'}[r.IntN(4)]
	case types.String:
		return []string{"", "abc", "café", "नमस्ते", "🪙"}[r.IntN(5)]
	case types.FlagsKind:
		flags := types.Flags{}
		for _, f := range typ.Fields {
			if r.IntN(2) == 1 {
				flags = append(flags, f.Name)
			}
		}
		return flags
	case types.Enum:
		return typ.Fields[r.IntN(len(typ.Fields))].Name
	case types.List:
		if typ.Fields[0].Type.Kind == types.U8 {
			out := make([]byte, r.IntN(6))
			for i := range out {
				out[i] = uint8(r.Uint64())
			}
			return out
		}
		out := make([]any, r.IntN(6))
		for i := range out {
			out[i] = randomValue(typ.Fields[0].Type, r)
		}
		return out
	case types.RecordKind:
		out := make(types.Record, len(typ.Fields))
		for _, f := range typ.Fields {
			out[f.Name] = randomValue(f.Type, r)
		}
		return out
	case types.Tuple:
		out := make([]any, len(typ.Fields))
		for i, f := range typ.Fields {
			out[i] = randomValue(f.Type, r)
		}
		return out
	case types.Option:
		if r.IntN(2) == 0 {
			return types.Variant{Case: "none"}
		}
		return types.Variant{Case: "some", Value: randomValue(typ.Fields[0].Type, r)}
	default:
		f := typ.Fields[r.IntN(len(typ.Fields))]
		return types.Variant{Case: f.Name, Value: randomValue(f.Type, r)}
	}
}

func roundTrip(ctx context.Context, p *Signature, a *Adapter, value any) (any, error) {
	args, err := p.LowerParams(ctx, a, []any{value})
	if err != nil {
		return nil, err
	}
	indirect := p.result != nil && len(p.result.Flat) > MaxFlatResults
	if indirect {
		args = append(args, 0)
	}
	values, ret, err := p.LiftParams(a, args)
	if err != nil {
		return nil, err
	}
	coreRes, err := p.LowerResult(ctx, a, ret, values[0])
	if err != nil {
		return nil, err
	}
	if indirect {
		coreRes = []uint64{uint64(ret)}
	}
	return p.LiftResult(a, coreRes)
}

func TestTypedRoundTrips(t *testing.T) {
	r := rand.New(rand.NewPCG(48, 95))
	memory := make(testMemory, 64<<10)
	cases := referenceCases(t)
	for _, c := range cases {
		typ := valueType(c.Kind)
		p, err := Plan(types.Func{Params: []types.Field{{Name: "value", Type: typ}}, Result: typ})
		if err != nil {
			t.Fatal(err)
		}
		for encoding := UTF8; encoding <= Latin1UTF16; encoding++ {
			for range 15 {
				input := randomValue(typ, r)
				actual, err := roundTrip(context.Background(), p, testAdapter(memory, encoding), input)
				if err != nil || !reflect.DeepEqual(actual, input) {
					t.Fatalf("%v encoding %d: got %#v (%v), want %#v", c.Kind, encoding, actual, err, input)
				}
			}
		}
	}
}

func TestFlatLimitsAndBadDiscriminant(t *testing.T) {
	u32 := &types.Type{Kind: types.U32}
	fields := make([]types.Field, 17)
	args := make([]any, len(fields))
	for i := range fields {
		fields[i], args[i] = types.Field{Type: u32}, uint32(i)
	}
	p, err := Plan(types.Func{Params: fields})
	if err != nil {
		t.Fatal(err)
	}
	a := testAdapter(make(testMemory, 1024), UTF8)
	flat, err := p.LowerParams(context.Background(), a, args)
	if err != nil || len(flat) != 1 {
		t.Fatalf("expected indirect argument pointer, got %v (%v)", flat, err)
	}
	got, _, err := p.LiftParams(a, flat)
	if err != nil || !reflect.DeepEqual(got, args) {
		t.Fatalf("arguments got %v (%v)", got, err)
	}
	p, err = Plan(types.Func{Result: &types.Type{Kind: types.Enum, Fields: []types.Field{{Name: "valid"}}}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = p.LiftResult(a, []uint64{3})
	if err == nil || !strings.Contains(err.Error(), "discriminant") {
		t.Fatalf("expected discriminant error, got %v", err)
	}
}
