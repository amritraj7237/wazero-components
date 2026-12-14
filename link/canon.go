package link

import (
	"context"
	"fmt"

	"github.com/amritraj7237/wazero-components/abi"
	b "github.com/amritraj7237/wazero-components/binary"
	"github.com/tetratelabs/wazero/api"
)

type coreCall func(context.Context, []uint64) ([]uint64, error)

func (s *scope) canonical(ctx context.Context, c b.Canon) error {
	if c.Opcode >= 2 {
		return s.resourceBuiltin(ctx, c)
	}
	if c.Opcode == 1 {
		target, err := get[componentFunc](s, b.Func, c.Target)
		if err != nil {
			return err
		}
		adapter, _, err := s.options(c.Opts, nil, false)
		if err != nil {
			return err
		}
		if err := checkOptions(target.typ.plan, adapter, true); err != nil {
			return err
		}
		params, results := target.typ.plan.CoreTypes(true)
		return s.register(ctx, params, results, func(ctx context.Context, args []uint64) ([]uint64, error) {
			if s.disabled {
				return nil, fmt.Errorf("guest cannot call host during realloc or post-return")
			}
			transfers := &transfers{scope: s}
			defer transfers.close()
			local := adapter
			local.Resources = transfers
			values, ret, err := target.typ.plan.LiftParams(&local, args)
			if err != nil {
				return nil, err
			}
			result, err := target.call(ctx, values)
			if err != nil {
				return nil, err
			}
			return target.typ.plan.LowerResult(ctx, &local, ret, result)
		})
	}
	ft, err := get[*funcType](s, b.Type, c.Type)
	if err != nil {
		return err
	}
	target, err := get[coreRef](s, b.CoreFunc, c.Target)
	if err != nil {
		return err
	}
	call, coreParams, coreResults, err := target.function()
	if err != nil {
		return err
	}
	params, results := ft.plan.CoreTypes(false)
	if err := checkSig(coreParams, coreResults, params, results); err != nil {
		return err
	}
	adapter, post, err := s.options(c.Opts, results, true)
	if err != nil {
		return err
	}
	if err := checkOptions(ft.plan, adapter, false); err != nil {
		return err
	}
	fn := componentFunc{typ: ft, call: func(ctx context.Context, args []any) (any, error) {
		if s.entered {
			return nil, fmt.Errorf("cannot re-enter an active component")
		}
		s.entered = true
		defer func() { s.entered = false }()
		transfers := &transfers{scope: s}
		defer transfers.close()
		local := adapter
		local.Resources = transfers
		raw, err := ft.plan.LowerParams(ctx, &local, args)
		if err != nil {
			return nil, err
		}
		result, err := call(ctx, raw)
		if err != nil {
			return nil, err
		}
		value, err := ft.plan.LiftResult(&local, result)
		if err != nil {
			return nil, err
		}
		if post != nil {
			s.disabled = true
			defer func() { s.disabled = false }()
			if _, err := post(ctx, result); err != nil {
				return nil, fmt.Errorf("post-return: %w", err)
			}
		}
		return value, nil
	}}
	s.add(b.Func, fn)
	return nil
}

func checkOptions(plan *abi.Signature, adapter abi.Adapter, lower bool) error {
	memory, realloc := plan.Requirements(lower)
	if memory && adapter.Memory == nil {
		return fmt.Errorf("canonical function type requires a memory option")
	}
	if realloc && adapter.Realloc == nil {
		return fmt.Errorf("canonical function type requires a realloc option")
	}
	return nil
}

func (s *scope) options(options []b.Option, results []byte, lift bool) (abi.Adapter, coreCall, error) {
	var adapter abi.Adapter
	var post coreCall
	seen := make(map[byte]bool)
	for _, o := range options {
		key := o.Kind
		if key <= 2 {
			key = 0
		}
		if seen[key] {
			return adapter, nil, fmt.Errorf("duplicate or conflicting canonical option %d", o.Kind)
		}
		seen[key] = true
		switch o.Kind {
		case 0, 1, 2:
			adapter.Encoding = abi.Encoding(o.Kind)
		case 3:
			ref, err := get[coreRef](s, b.CoreMemory, o.Index)
			if err != nil {
				return adapter, nil, err
			}
			if memory := ref.module.ExportedMemory(ref.name); memory != nil {
				adapter.Memory = memory
			} else {
				return adapter, nil, fmt.Errorf("canonical memory export %q is missing", ref.name)
			}
		case 4, 5:
			ref, err := get[coreRef](s, b.CoreFunc, o.Index)
			if err != nil {
				return adapter, nil, err
			}
			call, p, r, err := ref.function()
			if err != nil {
				return adapter, nil, err
			}
			if o.Kind == 5 {
				if !lift {
					return adapter, nil, fmt.Errorf("post-return is only valid for a lift")
				}
				if err := checkSig(p, r, results, nil); err != nil {
					return adapter, nil, err
				}
				post = call
			} else {
				if err := checkSig(p, r, []byte{abi.I32, abi.I32, abi.I32, abi.I32}, []byte{abi.I32}); err != nil {
					return adapter, nil, err
				}
				adapter.Realloc = func(ctx context.Context, old, count, align, size uint32) (uint32, error) {
					if s.disabled {
						return 0, fmt.Errorf("recursive canonical realloc is forbidden")
					}
					s.disabled = true
					defer func() { s.disabled = false }()
					result, err := call(ctx, []uint64{uint64(old), uint64(count), uint64(align), uint64(size)})
					if err != nil {
						return 0, err
					}
					return uint32(result[0]), nil
				}
			}
		}
	}
	if adapter.Realloc != nil && adapter.Memory == nil {
		return adapter, nil, fmt.Errorf("a realloc requires a canonical memory option")
	}
	return adapter, post, nil
}

func (s *scope) register(ctx context.Context, params, results []byte, fn coreCall) error {
	builder := s.engine.runtime.NewHostModuleBuilder(s.engine.name())
	builder.NewFunctionBuilder().WithGoModuleFunction(api.GoModuleFunc(func(ctx context.Context, _ api.Module, stack []uint64) {
		values, err := fn(ctx, stack[:len(params)])
		if err != nil {
			// wazero translates host callback panics into WebAssembly trap errors.
			panic(err)
		}
		copy(stack, values)
	}), params, results).Export("call")
	module, err := builder.Instantiate(ctx)
	if err != nil {
		return err
	}
	s.add(b.CoreFunc, coreRef{module: module, name: "call", direct: fn, params: params, results: results})
	return nil
}
