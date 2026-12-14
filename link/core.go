package link

import (
	"bytes"
	"context"
	"fmt"
	"slices"

	componentbinary "github.com/amritraj7237/wazero-components/binary"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

type coreRef struct {
	module  api.Module
	name    string
	direct  func(context.Context, []uint64) ([]uint64, error)
	params  []byte
	results []byte
}

func (r coreRef) function() (func(context.Context, []uint64) ([]uint64, error), []byte, []byte, error) {
	if r.direct != nil {
		return r.direct, r.params, r.results, nil
	}
	f := r.module.ExportedFunction(r.name)
	if f == nil {
		return nil, nil, nil, fmt.Errorf("missing core function %q", r.name)
	}
	return func(ctx context.Context, values []uint64) ([]uint64, error) { return f.Call(ctx, values...) },
		f.Definition().ParamTypes(), f.Definition().ResultTypes(), nil
}

type entry struct {
	sort  uint16
	value any
}

type exports struct {
	fields map[string]entry
	module api.Module
}

func (e exports) get(name string, sort uint16) (entry, error) {
	if value, ok := e.fields[name]; ok {
		if value.sort == sort {
			return value, nil
		}
		return entry{}, fmt.Errorf("export %q has sort 0x%x, wanted 0x%x", name, value.sort, sort)
	}
	if e.module != nil {
		ref := coreRef{module: e.module, name: name}
		switch sort {
		case componentbinary.CoreFunc:
			if e.module.ExportedFunctionDefinitions()[name] != nil {
				return entry{sort, ref}, nil
			}
		case componentbinary.CoreMemory:
			if e.module.ExportedMemory(name) != nil {
				return entry{sort, ref}, nil
			}
		case componentbinary.CoreGlobal:
			if e.module.ExportedGlobal(name) != nil {
				return entry{sort, ref}, nil
			}
		case componentbinary.CoreTable:
			// wazero checks the table export when an importing module is instantiated.
			return entry{sort, ref}, nil
		}
	}
	return entry{}, fmt.Errorf("missing export %q of sort 0x%x", name, sort)
}

func (s *scope) instantiateCore(ctx context.Context, inst componentbinary.Instance) (exports, error) {
	if inst.Inline {
		return s.inline(inst.Bindings)
	}
	value, err := get[[]byte](s, componentbinary.CoreModule, inst.Target)
	if err != nil {
		return exports{}, err
	}
	modules := make(map[string]exports)
	for _, bind := range inst.Bindings {
		if _, exists := modules[bind.Name]; exists {
			return exports{}, fmt.Errorf("duplicate core instance argument %q", bind.Name)
		}
		e, err := get[exports](s, componentbinary.CoreInstance, bind.ID)
		if err != nil {
			return exports{}, err
		}
		modules[bind.Name] = e
	}
	code, err := rewriteImports(value, modules)
	if err != nil {
		return exports{}, err
	}
	compiled, err := s.engine.runtime.CompileModule(ctx, code)
	if err != nil {
		return exports{}, fmt.Errorf("compile core module %d: %w", inst.Target, err)
	}
	defer compiled.Close(ctx)
	mod, err := s.engine.runtime.InstantiateModule(ctx, compiled, wazero.NewModuleConfig().WithName(s.engine.name()).WithStartFunctions())
	if err != nil {
		return exports{}, fmt.Errorf("instantiate core module %d: %w", inst.Target, err)
	}
	return exports{module: mod}, nil
}

func rewriteImports(code []byte, modules map[string]exports) ([]byte, error) {
	r := &componentbinary.Reader{Data: code}
	r.Take(8)
	for r.Pos < len(code) && r.Err == nil {
		start := r.Pos
		id := r.Byte()
		section := r.Take(r.U32())
		if id != 2 || r.Err != nil {
			continue
		}
		p := &componentbinary.Reader{Data: section}
		count := p.Count()
		output := appendU32(nil, uint32(count))
		importedMemories := 0
		for range count {
			module, name := p.Name(), p.Name()
			descStart := p.Pos
			kind := p.Byte()
			switch kind {
			case 0:
				p.U32()
			case 1:
				readRefType(p)
				readLimits(p)
			case 2:
				importedMemories++
				if importedMemories > 1 {
					return nil, fmt.Errorf("multiple core memories in one module are unsupported")
				}
				readLimits(p)
			case 3:
				readRefType(p)
				p.Byte()
			default:
				p.Fail("unsupported core import kind %d", kind)
			}
			if p.Err != nil {
				break
			}
			e, ok := modules[module]
			if !ok {
				return nil, fmt.Errorf("no component instance argument supplies core import %q.%q", module, name)
			}
			ref, err := e.get(name, 0x100|uint16(kind))
			if err != nil {
				return nil, fmt.Errorf("core import %q.%q: %w", module, name, err)
			}
			from := ref.value.(coreRef)
			output = appendName(output, from.module.Name())
			output = appendName(output, from.name)
			output = append(output, section[descStart:p.Pos]...)
		}
		if err := p.Done(); err != nil {
			return nil, err
		}
		result := bytes.Clone(code[:start])
		result = append(result, id)
		result = appendU32(result, uint32(len(output)))
		result = append(result, output...)
		return append(result, code[r.Pos:]...), nil
	}
	return code, r.Err
}

func readRefType(r *componentbinary.Reader) {
	b := r.Byte()
	if b == 0x63 || b == 0x64 {
		r.Fail("typed core references are unsupported")
	}
}

func readLimits(r *componentbinary.Reader) {
	f := r.Byte()
	if f > 3 {
		r.Fail("unsupported core memory or table limits flags")
	}
	r.U32()
	if f&1 != 0 {
		r.U32()
	}
}

func appendU32(dst []byte, n uint32) []byte {
	for n >= 0x80 {
		dst = append(dst, byte(n)|0x80)
		n >>= 7
	}
	return append(dst, byte(n))
}

func appendName(dst []byte, v string) []byte {
	return append(appendU32(dst, uint32(len(v))), v...)
}

func checkSig(gotP, gotR, wantP, wantR []byte) error {
	if !slices.Equal(gotP, wantP) || !slices.Equal(gotR, wantR) {
		return fmt.Errorf("core signature (%x) -> (%x), wanted (%x) -> (%x)", gotP, gotR, wantP, wantR)
	}
	return nil
}
