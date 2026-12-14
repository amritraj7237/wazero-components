package binary

import (
	stdbinary "encoding/binary"
	"fmt"
	"slices"
	"strings"

	"github.com/amritraj7237/wazero-components/abi"
)

type coreSignature struct{ params, results []byte }

func (sig coreSignature) check(params, results []byte, purpose string, index uint32) error {
	if !slices.Equal(sig.params, params) || !slices.Equal(sig.results, results) {
		return invalid("core-signature", "%s core function index %d signature (%x) -> (%x), expected (%x) -> (%x)",
			purpose, index, sig.params, sig.results, params, results)
	}
	return nil
}

type coreModule struct {
	imports []coreImport
	exports interfaceShape
}

type coreImport struct {
	module, name string
	symbol
}

func (v *validator) core(code []byte) (coreModule, error) {
	result := coreModule{exports: make(interfaceShape)}
	forCompiler, err := coreValidationBytes(code)
	if err != nil {
		return result, err
	}
	compiled, err := v.runtime.CompileModule(v.ctx, forCompiler)
	if err != nil {
		message := err.Error()
		for _, feature := range []struct{ cause, name string }{
			{"at most one memory", "multiple core memories"},
			{"not in (0x00, 0x01, 0x02, 0x03)", "extended core memory limits"},
			{"invalid section id", "core proposal sections"},
			{"feature", "extended core features"},
		} {
			if strings.Contains(message, feature.cause) {
				return result, &UnsupportedError{feature.name}
			}
		}
		return result, invalid("core-module", "invalid embedded core module: %v", err)
	}
	defer compiled.Close(v.ctx)
	functions := compiled.ImportedFunctions()
	exports := compiled.ExportedFunctions()
	r := &Reader{Data: code}
	r.Take(8)
	nextFunction := 0
	for r.Pos < len(r.Data) && r.Err == nil {
		id := r.Byte()
		p := &Reader{Data: r.Take(r.U32())}
		switch id {
		case 2:
			for n := p.Count(); n > 0 && p.Err == nil; n-- {
				module, name := p.Name(), p.Name()
				kind := p.Byte()
				coreExternKind(p, kind)
				if p.Err != nil {
					break
				}
				item := coreImport{module: module, name: name, symbol: symbol{sort: 0x100 | uint16(kind)}}
				if kind == 0 {
					fn := functions[nextFunction]
					nextFunction++
					item.info = coreSignature{fn.ParamTypes(), fn.ResultTypes()}
				}
				result.imports = append(result.imports, item)
			}
		case 7:
			for n := p.Count(); n > 0 && p.Err == nil; n-- {
				name := p.Name()
				kind := p.Byte()
				p.U32()
				item := symbol{sort: 0x100 | uint16(kind)}
				if kind == 0 {
					fn := exports[name]
					item.info = coreSignature{fn.ParamTypes(), fn.ResultTypes()}
				}
				result.exports[name] = item
			}
		default:
			continue
		}
		if err := p.Done(); err != nil {
			return result, invalid("core-module", "invalid core section %d: %v", id, err)
		}
	}
	return result, r.Err
}

// Wazero requires non-empty import module names. Component core modules may
// use an empty name and have that namespace resolved at instantiation.
func coreValidationBytes(code []byte) ([]byte, error) {
	r := &Reader{Data: code}
	r.Take(8)
	for r.Pos < len(code) && r.Err == nil {
		start := r.Pos
		id := r.Byte()
		section := r.Take(r.U32())
		if id != 2 || r.Err != nil {
			continue
		}
		p := &Reader{Data: section}
		count := p.Count()
		var output []byte
		cursor := 0
		for range count {
			begin := p.Pos
			name := p.Name()
			if p.Err != nil {
				break
			}
			if name == "" {
				output = append(output, section[cursor:begin]...)
				output = append(output, 1, '_')
				cursor = p.Pos
			}
			p.Name()
			coreExtern(p)
			if p.Err != nil {
				break
			}
		}
		if err := p.Done(); err != nil {
			return nil, err
		}
		if cursor == 0 {
			return code, nil
		}
		output = append(output, section[cursor:]...)
		result := append(append([]byte(nil), code[:start]...), id)
		result = stdbinary.AppendUvarint(result, uint64(len(output)))
		result = append(result, output...)
		return append(result, code[r.Pos:]...), nil
	}
	return code, r.Err
}

func (m coreModule) match(args interfaceShape, index uint32) error {
	if m.exports == nil {
		return &UnsupportedError{"statically resolving imported core module types"}
	}
	for _, imp := range m.imports {
		module, ok := args[imp.module]
		shape, shapeOK := module.info.(interfaceShape)
		if !ok || !shapeOK {
			return invalid("core-import", "core module index %d has no instance argument %q", index, imp.module)
		}
		member, ok := shape[imp.name]
		if !ok || member.sort != imp.sort {
			return invalid("core-import", "core module index %d import %q.%q requires %s", index, imp.module, imp.name, sortName(imp.sort))
		}
		if want, ok := imp.info.(coreSignature); ok {
			got, ok := member.info.(coreSignature)
			if !ok {
				return &UnsupportedError{"unresolved core function signature"}
			}
			if !slices.Equal(got.params, want.params) || !slices.Equal(got.results, want.results) {
				return invalid("core-signature", "core module index %d import %q.%q has an incompatible signature", index, imp.module, imp.name)
			}
		}
	}
	return nil
}

func (s *validationScope) canon(c Canon) error {
	if c.Opcode >= 2 {
		resource, err := lookup[*resourceLabel](s, Type, c.Target)
		if err != nil {
			return err
		}
		switch c.Opcode {
		case 2, 4:
			if resource.owner != s {
				return invalid("resource", "canonical resource operation 0x%x requires a locally defined type at index %d", c.Opcode, c.Target)
			}
			return s.add(CoreFunc, coreSignature{[]byte{abi.I32}, []byte{abi.I32}})
		case 3:
			return s.add(CoreFunc, coreSignature{[]byte{abi.I32}, nil})
		default:
			return &UnsupportedError{fmt.Sprintf("canonical operation 0x%x", c.Opcode)}
		}
	}
	lower := c.Opcode == 1
	sort, index := Type, c.Type
	if lower {
		sort, index = Func, c.Target
	}
	ft, err := lookup[functionType](s, sort, index)
	if err != nil {
		return err
	}
	plan, err := abi.Plan(ft.typ)
	if err != nil {
		return invalid("layout", "canonical function type index %d: %v", index, err)
	}
	params, results := plan.CoreTypes(lower)
	if !lower {
		core, err := lookup[coreSignature](s, CoreFunc, c.Target)
		if err != nil {
			return err
		}
		if err := core.check(params, results, "canon lift", c.Target); err != nil {
			return err
		}
	}
	if err := s.canonOptions(c.Opts, plan, results, lower); err != nil {
		return err
	}
	if lower {
		return s.add(CoreFunc, coreSignature{params, results})
	}
	return s.add(Func, ft)
}

func (s *validationScope) canonOptions(options []Option, plan *abi.Signature, results []byte, lower bool) error {
	var seen [6]bool
	for _, option := range options {
		if option.Kind >= byte(len(seen)) {
			return &UnsupportedError{fmt.Sprintf("canonical option %d", option.Kind)}
		}
		slot := option.Kind
		if slot <= 2 {
			slot = 0
		}
		if seen[slot] {
			return invalid("canon-option", "duplicate or conflicting canonical option %d at index %d", option.Kind, option.Index)
		}
		seen[slot] = true
		switch option.Kind {
		case 3:
			if _, err := s.at(CoreMemory, option.Index); err != nil {
				return err
			}
		case 4, 5:
			fn, err := lookup[coreSignature](s, CoreFunc, option.Index)
			if err != nil {
				return err
			}
			if option.Kind == 4 {
				if err := fn.check([]byte{abi.I32, abi.I32, abi.I32, abi.I32}, []byte{abi.I32}, "realloc", option.Index); err != nil {
					return err
				}
			} else {
				if lower {
					return invalid("canon-option", "post-return index %d is invalid for a lower", option.Index)
				}
				if err := fn.check(results, nil, "post-return", option.Index); err != nil {
					return err
				}
			}
		}
	}
	memory, realloc := plan.Requirements(lower)
	if (memory || seen[4]) && !seen[3] {
		return invalid("canon-option", "canonical function type requires a memory option")
	}
	if realloc && !seen[4] {
		return invalid("canon-option", "canonical function type requires a realloc option")
	}
	return nil
}
