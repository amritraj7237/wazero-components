package abi

import (
	"fmt"
	"math"
	"reflect"
	"slices"
	"unicode/utf8"

	"github.com/amritraj7237/wazero-components/internal/value"
	"github.com/amritraj7237/wazero-components/types"
)

func (s *shape) scalar(v any, a *Adapter) (uint64, error) {
	switch s.typ.Kind {
	case types.Bool:
		if b, ok := v.(bool); ok {
			if b {
				return 1, nil
			}
			return 0, nil
		}
	case types.S8, types.S16, types.S32, types.S64:
		n, err := value.Integer(v, int(s.Size)*8, true)
		if s.Size <= 4 {
			n = uint64(uint32(n))
		}
		return n, err
	case types.U8, types.U16, types.U32, types.U64:
		return value.Integer(v, int(s.Size)*8, false)
	case types.F32, types.F64:
		f, err := value.Float(v, s.typ.Kind == types.F32)
		if err != nil {
			return 0, err
		}
		if s.typ.Kind == types.F32 {
			if math.IsNaN(f) {
				return 0x7fc00000, nil
			}
			return uint64(math.Float32bits(float32(f))), nil
		}
		if math.IsNaN(f) {
			return 0x7ff8000000000000, nil
		}
		return math.Float64bits(f), nil
	case types.Char:
		r, err := value.Rune(v)
		return uint64(r), err
	case types.FlagsKind:
		r := reflect.ValueOf(v)
		if r.Kind() != reflect.Slice && r.Kind() != reflect.Array {
			return 0, fmt.Errorf("expected a list of flag names")
		}
		var bits uint64
		for i := 0; i < r.Len(); i++ {
			f, ok := r.Index(i).Interface().(string)
			j := slices.Index(s.names, f)
			if !ok || j < 0 {
				return 0, fmt.Errorf("unknown flag %v", r.Index(i).Interface())
			}
			bits |= 1 << j
		}
		return bits, nil
	case types.Own, types.Borrow:
		if a.Resources == nil {
			return 0, fmt.Errorf("resource transfer requires a handle adapter")
		}
		id, err := a.Resources.Lower(s.typ, v)
		return uint64(id), err
	}
	return 0, fmt.Errorf("expected component type 0x%x, got %T", s.typ.Kind, v)
}

func (s *shape) fromScalar(n uint64, a *Adapter) (any, error) {
	switch s.typ.Kind {
	case types.Bool:
		return uint32(n) != 0, nil
	case types.S8:
		return int8(n), nil
	case types.U8:
		return uint8(n), nil
	case types.S16:
		return int16(n), nil
	case types.U16:
		return uint16(n), nil
	case types.S32:
		return int32(n), nil
	case types.U32:
		return uint32(n), nil
	case types.S64:
		return int64(n), nil
	case types.U64:
		return n, nil
	case types.F32:
		f := math.Float32frombits(uint32(n))
		if math.IsNaN(float64(f)) {
			f = math.Float32frombits(0x7fc00000)
		}
		return f, nil
	case types.F64:
		f := math.Float64frombits(n)
		if math.IsNaN(f) {
			f = math.Float64frombits(0x7ff8000000000000)
		}
		return f, nil
	case types.Char:
		if n > utf8.MaxRune || !utf8.ValidRune(rune(n)) {
			return nil, fmt.Errorf("invalid Unicode scalar U+%X", n)
		}
		return rune(n), nil
	case types.FlagsKind:
		var flags types.Flags
		for i, f := range s.names {
			if n&(1<<i) != 0 {
				flags = append(flags, f)
			}
		}
		if flags == nil {
			flags = types.Flags{}
		}
		return flags, nil
	case types.Own, types.Borrow:
		if a.Resources == nil {
			return nil, fmt.Errorf("resource transfer requires a handle adapter")
		}
		return a.Resources.Lift(s.typ, uint32(n))
	}
	return nil, fmt.Errorf("invalid scalar type 0x%x", s.typ.Kind)
}

func (s *shape) members(v any) ([]any, error) {
	r := reflect.ValueOf(v)
	size := len(s.children)
	items := make([]any, size)
	switch r.Kind() {
	case reflect.Array, reflect.Slice:
		if s.typ.Kind == types.Tuple && r.Len() == size {
			for i := range items {
				items[i] = r.Index(i).Interface()
			}
			return items, nil
		}
	case reflect.Map:
		if s.typ.Kind == types.RecordKind && r.Type().Key().Kind() == reflect.String && r.Len() == size {
			for i, name := range s.names {
				field := r.MapIndex(reflect.ValueOf(name).Convert(r.Type().Key()))
				if !field.IsValid() {
					return nil, fmt.Errorf("record field %q is missing", name)
				}
				items[i] = field.Interface()
			}
			return items, nil
		}
	case reflect.Struct:
		if s.typ.Kind == types.RecordKind && r.NumField() == size {
			for i := range items {
				if !r.Field(i).CanInterface() {
					return nil, fmt.Errorf("record field %d is unexported", i)
				}
				items[i] = r.Field(i).Interface()
			}
			return items, nil
		}
	}
	return nil, fmt.Errorf("expected %d %s fields, got %T", size, map[bool]string{true: "record", false: "tuple"}[s.typ.Kind == types.RecordKind], v)
}

func (s *shape) aggregate(items []any) any {
	if s.typ.Kind == types.RecordKind {
		record := make(types.Record, len(items))
		for i, name := range s.names {
			record[name] = items[i]
		}
		return record
	}
	return items
}

func (s *shape) variant(v any) (int, any, error) {
	tagged := types.AsVariant(v, s.typ.Kind == types.Option)
	index := slices.Index(s.names, tagged.Case)
	if index < 0 {
		return 0, nil, fmt.Errorf("unknown variant case %q", tagged.Case)
	}
	if s.children[index] == nil && tagged.Value != nil {
		return 0, nil, fmt.Errorf("variant case %q has no payload", tagged.Case)
	}
	return index, tagged.Value, nil
}

func (s *shape) tagged(id uint64, value any) (any, error) {
	if id >= uint64(len(s.names)) {
		return nil, fmt.Errorf("invalid variant discriminant %d", id)
	}
	name := s.names[id]
	if s.typ.Kind == types.Enum {
		return name, nil
	}
	return types.Variant{Case: name, Value: value}, nil
}
