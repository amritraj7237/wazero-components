// Package abi implements the synchronous, memory32 WebAssembly Canonical ABI.
package abi

import (
	"fmt"
	"slices"

	"github.com/amritraj7237/wazero-components/types"
)

const (
	MaxFlatParams       = 16
	MaxFlatResults      = 1
	I32            byte = 0x7f
	I64            byte = 0x7e
	F32            byte = 0x7d
	F64            byte = 0x7c
)

// Layout holds the canonical memory size/alignment and core flattening of a type.
type Layout struct {
	Size  uint32
	Align uint32
	Flat  []byte
}

type shape struct {
	Layout
	typ      *types.Type
	children []*shape
	offsets  []uint32
	names    []string
	tagSize  uint32
	payload  uint32
}

func Describe(t *types.Type) (Layout, error) {
	s, err := build(t, 0, newBudget())
	if err != nil {
		return Layout{}, err
	}
	return s.Layout, nil
}

func newBudget() *int {
	n := 1 << 16
	return &n
}

func align(size, a uint32) uint32 {
	return (size + a - 1) &^ (a - 1)
}

func build(t *types.Type, depth int, budget *int) (*shape, error) {
	*budget = *budget - 1
	if depth > 64 || *budget < 0 {
		return nil, fmt.Errorf("type shape exceeds the layout complexity limit")
	}
	if t == nil {
		return nil, nil
	}
	s := &shape{typ: t}
	scalar := func(size uint32, core byte) {
		s.Layout = Layout{Size: size, Align: size, Flat: []byte{core}}
	}
	switch t.Kind {
	case types.Bool, types.S8, types.U8:
		scalar(1, I32)
	case types.S16, types.U16:
		scalar(2, I32)
	case types.S32, types.U32, types.Char, types.Own, types.Borrow:
		scalar(4, I32)
	case types.S64, types.U64:
		scalar(8, I64)
	case types.F32:
		scalar(4, F32)
	case types.F64:
		scalar(8, F64)
	case types.String:
		s.Layout = Layout{Size: 8, Align: 4, Flat: []byte{I32, I32}}
	case types.List:
		if len(t.Fields) != 1 || t.Fields[0].Type == nil {
			return nil, fmt.Errorf("list requires a value type")
		}
		child, err := build(t.Fields[0].Type, depth+1, budget)
		if err != nil {
			return nil, err
		}
		s.children = []*shape{child}
		s.Layout = Layout{Size: 8, Align: 4, Flat: []byte{I32, I32}}
	case types.Tuple, types.RecordKind:
		s.Align = 1
		for _, f := range t.Fields {
			if f.Type == nil {
				return nil, fmt.Errorf("tuple or record field has no type")
			}
			child, err := build(f.Type, depth+1, budget)
			if err != nil {
				return nil, err
			}
			s.Align = max(s.Align, child.Align)
			offset := align(s.Size, child.Align)
			s.offsets = append(s.offsets, offset)
			s.children = append(s.children, child)
			s.names = append(s.names, f.Name)
			s.Flat = append(s.Flat, child.Flat...)
			s.Size = offset + child.Size
			if s.Size >= 1<<28 {
				return nil, fmt.Errorf("type exceeds the canonical element size limit")
			}
		}
		s.Size = align(s.Size, s.Align)
	case types.Enum, types.VariantKind, types.Option, types.ResultKind:
		fields := t.Fields
		if t.Kind == types.Option {
			if len(fields) != 1 || fields[0].Type == nil {
				return nil, fmt.Errorf("option requires a value type")
			}
			fields = []types.Field{{Name: "none"}, {Name: "some", Type: fields[0].Type}}
		}
		if len(fields) == 0 || (t.Kind == types.ResultKind && len(fields) != 2) {
			return nil, fmt.Errorf("invalid variant case count")
		}
		s.tagSize = 1
		if len(fields) > 1<<16 {
			s.tagSize = 4
		} else if len(fields) > 1<<8 {
			s.tagSize = 2
		}
		s.Align = s.tagSize
		s.Flat = []byte{I32}
		var a, size uint32 = 1, 0
		for _, f := range fields {
			child, err := build(f.Type, depth+1, budget)
			if err != nil {
				return nil, err
			}
			s.children, s.names = append(s.children, child), append(s.names, f.Name)
			if child == nil {
				continue
			}
			a, size = max(a, child.Align), max(size, child.Size)
			for j, core := range child.Flat {
				if j+1 == len(s.Flat) {
					s.Flat = append(s.Flat, core)
				} else {
					s.Flat[j+1] = join(s.Flat[j+1], core)
				}
			}
		}
		s.Align = max(s.Align, a)
		s.payload = align(s.tagSize, a)
		s.Size = align(s.payload+size, s.Align)
	case types.FlagsKind:
		if len(t.Fields) == 0 || len(t.Fields) > 32 {
			return nil, fmt.Errorf("flags require between 1 and 32 labels")
		}
		size := uint32(1)
		if len(t.Fields) > 16 {
			size = 4
		} else if len(t.Fields) > 8 {
			size = 2
		}
		scalar(size, I32)
		for _, f := range t.Fields {
			s.names = append(s.names, f.Name)
		}
	default:
		return nil, fmt.Errorf("unsupported value type 0x%x", t.Kind)
	}
	if s.Size >= 1<<28 {
		return nil, fmt.Errorf("type exceeds the canonical element size limit")
	}
	return s, nil
}

func join(a, b byte) byte {
	switch {
	case a == b:
		return a
	case (a == I32 && b == F32) || (a == F32 && b == I32):
		return I32
	default:
		return I64
	}
}

// Signature binds a resolved component function to its canonical layout.
type Signature struct {
	params      *shape
	result      *shape
	lift, lower coreSignature
}

type coreSignature struct{ params, results []byte }

func Plan(ft types.Func) (*Signature, error) {
	budget := newBudget()
	p, err := build(&types.Type{Kind: types.Tuple, Fields: ft.Params}, 0, budget)
	if err != nil {
		return nil, err
	}
	r, err := build(ft.Result, 0, budget)
	if err != nil {
		return nil, err
	}
	s := &Signature{params: p, result: r}
	s.lift.params, s.lift.results = s.coreTypes(false)
	s.lower.params, s.lower.results = s.coreTypes(true)
	return s, nil
}

// CoreTypes returns the core parameter and result types. A lowered import
// receives an extra return-area pointer when its result cannot fit flat.
func (s *Signature) CoreTypes(lower bool) (params, results []byte) {
	signature := s.lift
	if lower {
		signature = s.lower
	}
	return slices.Clone(signature.params), slices.Clone(signature.results)
}

func (s *Signature) coreTypes(lower bool) (params, results []byte) {
	if len(s.params.Flat) > MaxFlatParams {
		params = []byte{I32}
	} else {
		params = append([]byte(nil), s.params.Flat...)
	}
	if s.result != nil {
		if len(s.result.Flat) > MaxFlatResults {
			if lower {
				params = append(params, I32)
			} else {
				results = []byte{I32}
			}
		} else {
			results = append([]byte(nil), s.result.Flat...)
		}
	}
	return
}

// Requirements reports which canonical options the function needs before a call.
func (s *Signature) Requirements(lower bool) (memory, realloc bool) {
	paramIndirect := len(s.params.Flat) > MaxFlatParams
	resultIndirect := s.result != nil && len(s.result.Flat) > MaxFlatResults
	paramAlloc := s.params.usesAllocation()
	resultAlloc := s.result.usesAllocation()
	memory = paramIndirect || resultIndirect || paramAlloc || resultAlloc
	if lower {
		realloc = resultAlloc
	} else {
		realloc = paramIndirect || paramAlloc
	}
	return
}

func (s *shape) usesAllocation() bool {
	if s == nil {
		return false
	}
	if s.typ.Kind == types.String || s.typ.Kind == types.List {
		return true
	}
	for _, child := range s.children {
		if child.usesAllocation() {
			return true
		}
	}
	return false
}
