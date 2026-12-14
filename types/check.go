package types

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"unicode/utf8"

	"github.com/amritraj7237/wazero-components/internal/value"
)

// Check verifies a Go value's shape. The linker checks resource ownership and
// nominal identity when it moves or borrows a resource.
func (t *Type) Check(v any) error {
	budget := 1 << 20
	return t.check(v, 0, &budget)
}

func (t *Type) check(v any, depth int, budget *int) error {
	*budget -= 1
	if depth >= 64 || *budget < 0 {
		return fmt.Errorf("value exceeds type checking limits")
	}
	if t == nil {
		if v == nil {
			return nil
		}
		return fmt.Errorf("expected no payload, got %T", v)
	}
	switch t.Kind {
	case Bool:
		if _, ok := v.(bool); ok {
			return nil
		}
	case S8, S16, S32, S64, U8, U16, U32, U64:
		delta := int(S8 - t.Kind)
		_, err := value.Integer(v, 8<<(delta/2), delta%2 == 0)
		return err
	case F32, F64:
		_, err := value.Float(v, t.Kind == F32)
		return err
	case Char:
		_, err := value.Rune(v)
		return err
	case String:
		if s, ok := v.(string); ok && utf8.ValidString(s) {
			return nil
		}
	case List:
		r := reflect.ValueOf(v)
		if len(t.Fields) == 1 && (r.Kind() == reflect.Array || r.Kind() == reflect.Slice) {
			for i := 0; i < r.Len(); i++ {
				if err := t.Fields[0].Type.check(r.Index(i).Interface(), depth+1, budget); err != nil {
					return fmt.Errorf("list item %d: %w", i, err)
				}
			}
			return nil
		}
	case RecordKind, Tuple:
		return t.checkMembers(v, depth, budget)
	case FlagsKind:
		r := reflect.ValueOf(v)
		if r.Kind() == reflect.Array || r.Kind() == reflect.Slice {
			for i := 0; i < r.Len(); i++ {
				label, ok := r.Index(i).Interface().(string)
				if !ok || !slices.ContainsFunc(t.Fields, func(f Field) bool { return f.Name == label }) {
					return fmt.Errorf("unknown flag %v", r.Index(i).Interface())
				}
			}
			return nil
		}
	case Enum, VariantKind, Option, ResultKind:
		tag := AsVariant(v, t.Kind == Option)
		fields := t.Fields
		if t.Kind == Option && len(t.Fields) == 1 {
			fields = []Field{{Name: "none"}, {Name: "some", Type: t.Fields[0].Type}}
		}
		for _, f := range fields {
			if f.Name == tag.Case {
				return f.Type.check(tag.Value, depth+1, budget)
			}
		}
		return fmt.Errorf("unknown %s case %q", t.Kind, tag.Case)
	case Own, Borrow:
		if _, ok := v.(interface{ Close(context.Context) error }); ok {
			r := reflect.ValueOf(v)
			if r.Kind() != reflect.Pointer || !r.IsNil() {
				return nil
			}
		}
	}
	return fmt.Errorf("expected %s, got %T", t.Kind, v)
}

func (t *Type) checkMembers(v any, depth int, budget *int) error {
	r := reflect.ValueOf(v)
	var member func(int, Field) reflect.Value
	switch r.Kind() {
	case reflect.Array, reflect.Slice:
		if t.Kind == Tuple && r.Len() == len(t.Fields) {
			member = func(i int, _ Field) reflect.Value { return r.Index(i) }
		}
	case reflect.Map:
		if t.Kind == RecordKind && r.Len() == len(t.Fields) && r.Type().Key().Kind() == reflect.String {
			member = func(_ int, f Field) reflect.Value {
				return r.MapIndex(reflect.ValueOf(f.Name).Convert(r.Type().Key()))
			}
		}
	case reflect.Struct:
		if t.Kind == RecordKind && r.NumField() == len(t.Fields) {
			member = func(i int, _ Field) reflect.Value { return r.Field(i) }
		}
	}
	if member == nil {
		return fmt.Errorf("expected %d %s fields, got %T", len(t.Fields), t.Kind, v)
	}
	for i, f := range t.Fields {
		item := member(i, f)
		if !item.IsValid() || !item.CanInterface() {
			return fmt.Errorf("invalid %s field %d (%q)", t.Kind, i, f.Name)
		}
		if err := f.Type.check(item.Interface(), depth+1, budget); err != nil {
			return fmt.Errorf("field %d (%q): %w", i, f.Name, err)
		}
	}
	return nil
}

// AsVariant reads the Go representations shared by options, enums, results
// and variants. An empty case means that the input did not describe a case.
func AsVariant(v any, option bool) Variant {
	r := reflect.ValueOf(v)
	if !r.IsValid() || (r.Kind() == reflect.Pointer && r.IsNil()) {
		if option {
			return Variant{Case: "none"}
		}
		return Variant{}
	}
	switch value := v.(type) {
	case Variant:
		return value
	case interface{ Variant() Variant }:
		return value.Variant()
	case string:
		return Variant{Case: value}
	case map[string]any:
		name, _ := value["case"].(string)
		return Variant{Case: name, Value: value["value"]}
	}
	if option && r.Kind() == reflect.Pointer {
		return Variant{Case: "some", Value: r.Elem().Interface()}
	}
	return Variant{}
}
