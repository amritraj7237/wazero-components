package link

import (
	"fmt"

	"github.com/amritraj7237/wazero-components/abi"
	b "github.com/amritraj7237/wazero-components/binary"
	"github.com/amritraj7237/wazero-components/types"
)

type funcType struct {
	typ  types.Func
	plan *abi.Signature
}

type shapeType struct {
	node  b.Definition
	outer *scope
}

func (s *scope) val(ref b.ValType) (*types.Type, error) {
	if ref.Primitive != 0 {
		return &types.Type{Kind: types.Kind(ref.Primitive)}, nil
	}
	return get[*types.Type](s, b.Type, ref.Index)
}

func (s *scope) fields(labels []b.Label) ([]types.Field, error) {
	fields := make([]types.Field, len(labels))
	names := map[string]bool{}
	for i, label := range labels {
		fields[i].Name = label.Name
		if label.Name != "" && names[label.Name] {
			return nil, fmt.Errorf("duplicate label %q", label.Name)
		}
		names[label.Name] = true
		if label.Type != nil {
			t, err := s.val(*label.Type)
			if err != nil {
				return nil, err
			}
			fields[i].Type = t
		}
	}
	return fields, nil
}

func (s *scope) resolveType(def b.Definition) (any, error) {
	switch def.Kind {
	case 0x40:
		fields, err := s.fields(def.Args)
		if err != nil {
			return nil, err
		}
		ft := types.Func{Params: fields}
		if def.Result != nil {
			ft.Result, err = s.val(*def.Result)
			if err != nil {
				return nil, err
			}
		}
		plan, err := abi.Plan(ft)
		if err != nil {
			return nil, err
		}
		return &funcType{typ: ft, plan: plan}, nil
	case 0x41, 0x42:
		return shapeType{node: def, outer: s}, nil
	case 0x3f:
		rt := &resourceType{owner: s}
		if def.Dtor != nil {
			ref, err := get[coreRef](s, b.CoreFunc, *def.Dtor)
			if err != nil {
				return nil, err
			}
			call, p, r, err := ref.function()
			if err != nil {
				return nil, err
			}
			if err := checkSig(p, r, []byte{abi.I32}, nil); err != nil {
				return nil, err
			}
			rt.drop = call
		}
		return rt, nil
	case byte(types.Own), byte(types.Borrow):
		resource, err := get[*resourceType](s, b.Type, def.Index)
		if err != nil {
			return nil, err
		}
		return &types.Type{Kind: types.Kind(def.Kind), Resource: resource}, nil
	default:
		fields, err := s.fields(def.Fields)
		if err != nil {
			return nil, err
		}
		return &types.Type{Kind: types.Kind(def.Kind), Fields: fields}, nil
	}
}

func (s *scope) externalType(t b.External) (any, error) {
	switch t.Sort {
	case b.Func, b.ComponentKind, b.InstanceKind:
		return s.value(b.Type, t.ID)
	case b.Type:
		if t.Bound == 0 {
			return s.value(b.Type, t.ID)
		}
		return &resourceType{}, nil
	case b.CoreModule:
		return s.value(b.CoreType, t.ID)
	default:
		return nil, fmt.Errorf("unsupported component import sort 0x%x", t.Sort)
	}
}

func equalFunc(a, b *funcType) bool {
	return a == b || (a != nil && b != nil && a.typ.Equal(b.typ))
}

func equivalentType(a, b any) bool {
	switch expected := a.(type) {
	case *types.Type:
		actual, ok := b.(*types.Type)
		return ok && expected.Equal(actual)
	case *resourceType:
		actual, ok := b.(*resourceType)
		return ok && expected == actual
	case *funcType:
		actual, ok := b.(*funcType)
		return ok && equalFunc(expected, actual)
	default:
		_, ok := b.(shapeType)
		return ok
	}
}
