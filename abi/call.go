package abi

import (
	"context"
	"fmt"

	"github.com/amritraj7237/wazero-components/types"
)

func (s *shape) lowerFlat(ctx context.Context, a *Adapter, v any) ([]uint64, error) {
	switch s.typ.Kind {
	case types.String, types.List:
		ptr, count, err := s.lowerPair(ctx, a, v)
		return []uint64{uint64(ptr), uint64(count)}, err
	case types.Tuple, types.RecordKind:
		items, err := s.members(v)
		if err != nil {
			return nil, err
		}
		flat := make([]uint64, 0, len(s.Flat))
		for i, child := range s.children {
			values, err := child.lowerFlat(ctx, a, items[i])
			if err != nil {
				return nil, fmt.Errorf("field %d: %w", i, err)
			}
			flat = append(flat, values...)
		}
		return flat, nil
	case types.VariantKind, types.Enum, types.Option, types.ResultKind:
		id, payload, err := s.variant(v)
		if err != nil {
			return nil, err
		}
		flat := make([]uint64, len(s.Flat))
		flat[0] = uint64(id)
		if child := s.children[id]; child != nil {
			values, err := child.lowerFlat(ctx, a, payload)
			if err != nil {
				return nil, err
			}
			for i, value := range values {
				if child.Flat[i] == I32 || child.Flat[i] == F32 {
					value = uint64(uint32(value))
				}
				flat[i+1] = value
			}
		}
		return flat, nil
	default:
		value, err := s.scalar(v, a)
		return []uint64{value}, err
	}
}

func (s *shape) liftFlat(a *Adapter, flat []uint64) (any, error) {
	if len(flat) != len(s.Flat) {
		return nil, fmt.Errorf("unexpected core value count")
	}
	switch s.typ.Kind {
	case types.String, types.List:
		return s.liftPair(a, uint32(flat[0]), uint32(flat[1]))
	case types.Tuple, types.RecordKind:
		items := make([]any, len(s.children))
		for i, child := range s.children {
			n := len(child.Flat)
			v, err := child.liftFlat(a, flat[:n])
			if err != nil {
				return nil, fmt.Errorf("field %d: %w", i, err)
			}
			items[i], flat = v, flat[n:]
		}
		return s.aggregate(items), nil
	case types.VariantKind, types.Enum, types.Option, types.ResultKind:
		id := uint64(uint32(flat[0]))
		if id >= uint64(len(s.children)) {
			return s.tagged(id, nil)
		}
		var v any
		if child := s.children[id]; child != nil {
			var err error
			v, err = child.liftFlat(a, flat[1:1+len(child.Flat)])
			if err != nil {
				return nil, err
			}
		}
		return s.tagged(id, v)
	default:
		if s.Flat[0] == I32 || s.Flat[0] == F32 {
			return s.fromScalar(uint64(uint32(flat[0])), a)
		}
		return s.fromScalar(flat[0], a)
	}
}

// LowerParams turns Go arguments into the flat arguments of a lifted function.
func (s *Signature) LowerParams(ctx context.Context, a *Adapter, args []any) ([]uint64, error) {
	if len(s.params.Flat) <= MaxFlatParams {
		return s.params.lowerFlat(ctx, a, args)
	}
	ptr, err := a.alloc(ctx, s.params.Size, s.params.Align)
	if err != nil {
		return nil, err
	}
	return []uint64{uint64(ptr)}, s.params.store(ctx, a, ptr, args)
}

// LiftResult reads and copies the guest result before post-return is invoked.
func (s *Signature) LiftResult(a *Adapter, raw []uint64) (any, error) {
	switch {
	case s.result == nil:
		if len(raw) != 0 {
			return nil, fmt.Errorf("unexpected result from void core function")
		}
		return nil, nil
	case len(s.result.Flat) <= MaxFlatResults:
		return s.result.liftFlat(a, raw)
	case len(raw) != 1:
		return nil, fmt.Errorf("expected an indirect result pointer")
	default:
		return s.result.load(a, uint32(raw[0]))
	}
}

// LiftParams reads a lowered import's parameters and its optional return area.
func (s *Signature) LiftParams(a *Adapter, raw []uint64) ([]any, uint32, error) {
	params, _ := s.CoreTypes(true)
	if len(params) != len(raw) {
		return nil, 0, fmt.Errorf("unexpected lowered core argument count")
	}
	var ret uint32
	if s.result != nil && len(s.result.Flat) > MaxFlatResults {
		ret = uint32(raw[len(raw)-1])
		raw = raw[:len(raw)-1]
	}
	var args any
	var err error
	if len(s.params.Flat) > MaxFlatParams {
		args, err = s.params.load(a, uint32(raw[0]))
	} else {
		args, err = s.params.liftFlat(a, raw)
	}
	if err != nil {
		return nil, 0, err
	}
	return args.([]any), ret, nil
}

// LowerResult writes a lowered import's result back into its caller.
func (s *Signature) LowerResult(ctx context.Context, a *Adapter, ret uint32, value any) ([]uint64, error) {
	switch {
	case s.result == nil:
		if value != nil {
			return nil, fmt.Errorf("void host function returned a value")
		}
		return nil, nil
	case len(s.result.Flat) <= MaxFlatResults:
		return s.result.lowerFlat(ctx, a, value)
	default:
		return nil, s.result.store(ctx, a, ret, value)
	}
}
