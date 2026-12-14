package types

import (
	"context"
	"encoding/json"
	"testing"
)

type testResource struct{}

func (*testResource) Close(context.Context) error { return nil }

func TestTypeShapes(t *testing.T) {
	identity := new(int)
	n := 14
	for _, tc := range []struct {
		typ            *Type
		print          string
		valid, invalid any
	}{
		{New(Bool), "bool", true, 1},
		{New(S8), "s8", int8(-128), 128},
		{New(U8), "u8", json.Number("255"), -1},
		{New(S16), "s16", int16(-32768), -32769},
		{New(U16), "u16", uint16(65535), 65536},
		{New(S32), "s32", int32(-2147483648), uint64(2147483648)},
		{New(U32), "u32", uint32(4294967295), uint64(4294967296)},
		{New(S64), "s64", int64(-1 << 63), uint64(1 << 63)},
		{New(U64), "u64", uint64(1<<64 - 1), json.Number("18446744073709551616")},
		{New(F32), "f32", float32(2), float64(1e100)},
		{New(F64), "f64", json.Number("0.5"), json.Number("oops")},
		{New(Char), "char", "🍰", "ab"},
		{New(String), "string", "नमस्ते", "\xff"},
		{New(List, Field{Type: New(U8)}), "list<u8>", []byte{1, 2, 3}, []int{256}},
		{New(Tuple, Field{Type: New(String)}, Field{Type: New(U32)}), "tuple<string, u32>", []any{"x", 2}, []any{"x"}},
		{New(RecordKind, Field{"rows", New(List, Field{Type: New(Option, Field{Type: New(U32)})})}),
			"record{rows: list<option<u32>>}", Record{"rows": []any{&n, nil}}, Record{"rows": []any{-1}}},
		{New(VariantKind, Field{"none", nil}, Field{"text", New(String)}), "variant{none, text: string}", Variant{"text", "x"}, Variant{"none", "x"}},
		{New(Enum, Field{Name: "ready"}, Field{Name: "done"}), "enum{ready, done}", "ready", "waiting"},
		{New(FlagsKind, Field{Name: "read"}, Field{Name: "sync"}), "flags{read, sync}", Flags{"sync"}, Flags{"write"}},
		{New(Option, Field{Type: New(U32)}), "option<u32>", (*int)(nil), Variant{"some", -1}},
		{New(ResultKind, Field{"ok", New(U32)}, Field{"err", nil}), "result<u32, _>", Result[uint32, any]{OK: true, Value: 4}, Variant{"err", true}},
		{Handle(Own, identity), "own", &testResource{}, (*testResource)(nil)},
		{Handle(Borrow, identity), "borrow", &testResource{}, 1},
	} {
		t.Run(tc.print, func(t *testing.T) {
			if got := tc.typ.String(); got != tc.print {
				t.Fatalf("String() = %s, want %s", got, tc.print)
			}
			copy := New(tc.typ.Kind, tc.typ.Fields...)
			copy.Resource = tc.typ.Resource
			if !tc.typ.Equal(copy) || tc.typ.Equal(nil) {
				t.Fatal("invalid type equality")
			}
			if err := tc.typ.Check(tc.valid); err != nil {
				t.Fatalf("valid %T: %v", tc.valid, err)
			}
			if err := tc.typ.Check(tc.invalid); err == nil {
				t.Fatalf("accepted invalid value %#v", tc.invalid)
			}
		})
	}
}

func TestTypeEqualityAndLimits(t *testing.T) {
	p := []Field{{"value", New(U32)}}
	left := New(RecordKind, p...)
	p[0] = Field{"changed", New(String)}
	if left.String() != "record{value: u32}" || left.Equal(New(RecordKind, p...)) {
		t.Fatal("constructor aliased fields or equality ignored labels")
	}
	if Handle(Own, new(int)).Equal(Handle(Own, new(int))) || Handle(Borrow, []int{1}).Equal(Handle(Borrow, []int{1})) {
		t.Fatal("different resource identities compared equal")
	}
	f := Func{Params: []Field{{"value", left}}, Result: New(Bool)}
	g := Func{Params: []Field{{"value", New(RecordKind, Field{"value", New(U32)})}}, Result: New(Bool)}
	if !f.Equal(g) || f.Equal(Func{}) {
		t.Fatal("invalid function equality")
	}
	cycle := New(List)
	cycle.Fields = []Field{{Type: cycle}}
	other := New(List)
	other.Fields = []Field{{Type: other}}
	v := []any{nil}
	v[0] = v
	if cycle.String() != "list<...>" || !cycle.Equal(other) || cycle.Check(v) == nil {
		t.Fatal("cyclic types or values escaped their bounds")
	}
}
