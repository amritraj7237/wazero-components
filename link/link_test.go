package link

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amritraj7237/wazero-components/abi"
	b "github.com/amritraj7237/wazero-components/binary"
	"github.com/amritraj7237/wazero-components/types"
	"github.com/tetratelabs/wazero"
)

func TestIndexSpacesAndAliases(t *testing.T) {
	root := newScope(nil, nil)
	child := newScope(nil, root)
	for _, sort := range []uint16{b.CoreFunc, b.CoreTable, b.CoreMemory, b.CoreGlobal, b.CoreType, b.CoreModule, b.CoreInstance, b.CoreTag, b.Func, b.Value, b.Type, b.InstanceKind, b.ComponentKind} {
		root.add(sort, sort)
		if value, err := get[uint16](root, sort, 0); err != nil || value != sort {
			t.Fatalf("sort %#x returned %v (%v)", sort, value, err)
		}
		if _, err := root.value(sort, 1); err == nil {
			t.Fatalf("sort %#x accepted an invalid index", sort)
		}
		if _, err := get[string](root, sort, 0); err == nil {
			t.Fatalf("sort %#x accepted a wrong Go value type", sort)
		}
	}
	for _, sort := range []uint16{b.CoreType, b.CoreModule, b.Type, b.ComponentKind} {
		if err := child.applyAlias(b.Alias{Sort: sort, Source: 2, Scope: 1}); err != nil {
			t.Fatal(err)
		}
		if v, err := get[uint16](child, sort, 0); err != nil || v != sort {
			t.Fatalf("outer alias of %#x: %v (%v)", sort, v, err)
		}
	}
	child.add(b.InstanceKind, exports{fields: map[string]entry{"f": {b.Func, "component function"}}})
	child.add(b.CoreInstance, exports{fields: map[string]entry{"f": {b.CoreFunc, "core function"}}})
	for _, a := range []b.Alias{{Sort: b.Func, Name: "f"}, {Sort: b.CoreFunc, Source: 1, Name: "f"}} {
		if err := child.applyAlias(a); err != nil {
			t.Fatal(err)
		}
		if _, err := get[string](child, a.Sort, 0); err != nil {
			t.Fatal(err)
		}
	}
	for _, a := range []b.Alias{
		{Sort: b.CoreType, Source: 2, Scope: 2},
		{Sort: b.CoreFunc, Source: 2, Scope: 1},
		{Sort: b.Func, Scope: 1, Name: "f"},
		{Sort: b.Type, Name: "f"},
		{Sort: b.CoreFunc, Source: 1, Name: "missing"},
	} {
		if err := child.applyAlias(a); err == nil {
			t.Fatalf("accepted invalid alias %#v", a)
		}
	}
}

func testScope(t *testing.T) *scope {
	t.Helper()
	runtime := wazero.NewRuntimeConfigInterpreter()
	r := wazero.NewRuntimeWithConfig(context.Background(), runtime)
	t.Cleanup(func() { _ = r.Close(context.Background()) })
	return newScope(&engine{runtime: r}, nil)
}

func TestCanonicalWiring(t *testing.T) {
	ctx := context.Background()
	s := testScope(t)
	u32 := types.New(types.U32)
	ft := types.Func{Params: []types.Field{{Name: "value", Type: u32}}, Result: u32}
	plan, err := abi.Plan(ft)
	if err != nil {
		t.Fatal(err)
	}
	signature := &funcType{typ: ft, plan: plan}
	s.add(b.Type, signature)
	s.add(b.Func, componentFunc{typ: signature, call: func(_ context.Context, input []any) (any, error) {
		return input[0].(uint32) + 1, nil
	}})
	if err := s.canonical(ctx, b.Canon{Opcode: 1}); err != nil {
		t.Fatal(err)
	}
	if err := s.canonical(ctx, b.Canon{}); err != nil {
		t.Fatal(err)
	}
	fn, err := get[componentFunc](s, b.Func, 1)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := fn.call(ctx, []any{uint32(41)}); err != nil || got != uint32(42) {
		t.Fatalf("lifted lower: %v (%v)", got, err)
	}
	s.add(b.CoreFunc, coreRef{direct: func(context.Context, []uint64) ([]uint64, error) { return nil, nil }})
	for _, c := range []b.Canon{{Target: 1}, {Target: 4}, {Type: 4}, {Opcode: 1, Target: 3}, {Opts: []b.Option{{Kind: 4, Index: 1}}}, {Opts: []b.Option{{Kind: 0}, {Kind: 1}}}} {
		if err := s.canonical(ctx, c); err == nil {
			t.Fatalf("accepted invalid canonical instruction %#v", c)
		}
	}
}

func TestResourceTableRetainsLentBorrow(t *testing.T) {
	ctx := context.Background()
	s := testScope(t)
	rt := &resourceType{}
	s.add(b.Type, rt)
	if err := s.resourceBuiltin(ctx, b.Canon{Opcode: 3}); err != nil {
		t.Fatal(err)
	}
	drop, err := get[coreRef](s, b.CoreFunc, 0)
	if err != nil {
		t.Fatal(err)
	}
	borrow := types.Handle(types.Borrow, rt)
	caller := &transfers{scope: s}
	defer caller.close()
	r := NewResource(42, nil)
	id, err := caller.Lower(borrow, r)
	if err != nil {
		t.Fatal(err)
	}
	callee := &transfers{scope: s}
	if _, err := callee.Lift(borrow, id); err != nil {
		t.Fatal(err)
	}
	if _, err := drop.direct(ctx, []uint64{uint64(id)}); err == nil || !strings.Contains(err.Error(), "while it is lent") {
		t.Fatalf("expected a trap when dropping the active borrow, got %v", err)
	}
	callee.close()
	if _, err := drop.direct(ctx, []uint64{uint64(id)}); err != nil {
		t.Fatal(err)
	}
	other := &transfers{scope: s}
	defer other.close()
	reused, err := other.Lower(borrow, r)
	if err != nil || reused != id {
		t.Fatalf("freed index was not reused: %v, %v", reused, err)
	}
	caller.close()
	caller.cleanup = nil
	if _, err := drop.direct(ctx, []uint64{uint64(reused)}); err != nil {
		t.Fatalf("old cleanup invalidated a reused handle: %v", err)
	}
}

func TestFixtureLinking(t *testing.T) {
	ctx := context.Background()
	bytes, err := os.ReadFile(filepath.Join("..", "testdata", "nested.wasm"))
	if err != nil {
		t.Fatal(err)
	}
	c, err := b.Decode(bytes)
	if err != nil {
		t.Fatal(err)
	}
	i, err := Instantiate(ctx, c, Imports{"double": func(_ context.Context, args []any) (any, error) {
		return 2 * args[0].(uint32), nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer i.Close(ctx)
	if got, err := i.Call(ctx, "nested#call", uint32(20)); err != nil || got != uint32(41) {
		t.Fatalf("linked call returned %v (%v)", got, err)
	}
	if _, err := i.Call(ctx, "nested#missing"); err == nil {
		t.Fatal("missing component export was accepted")
	}
}
