package witgen

import (
	"fmt"
	"reflect"
	"strconv"

	"github.com/amritraj7237/wazero-components/host"
	"github.com/amritraj7237/wazero-components/types"
)

type componentEncoder interface{ ComponentValue() any }
type componentDecoder interface{ SetComponentValue(any) error }

// Argument maps a typed wrapper value to the Go representation used by host.
func Argument(v any) any {
	r := reflect.ValueOf(v)
	if !r.IsValid() || r.Kind() == reflect.Pointer && r.IsNil() {
		return nil
	}
	if encoder, ok := v.(componentEncoder); ok {
		return encoder.ComponentValue()
	}
	switch r.Kind() {
	case reflect.String:
		return r.String()
	case reflect.Struct:
		if r.NumField() > 0 && r.Type().Field(0).Tag.Get("wit") == "0" {
			result := make([]any, r.NumField())
			for i := range result {
				result[i] = Argument(r.Field(i).Interface())
			}
			return result
		}
		result := make(types.Record, r.NumField())
		for i := 0; i < r.NumField(); i++ {
			name := r.Type().Field(i).Tag.Get("wit")
			if name == "" || !r.Field(i).CanInterface() {
				return v
			}
			result[name] = Argument(r.Field(i).Interface())
		}
		return result
	case reflect.Slice, reflect.Array:
		if data, ok := v.([]byte); ok {
			return data
		}
		result := make([]any, r.Len())
		for i := range result {
			result[i] = Argument(r.Index(i).Interface())
		}
		return result
	default:
		return v
	}
}

// Result converts the result from Instance.Call to a wrapper's Go type.
func Result[T any](v any, err error) (T, error) {
	var result T
	if err == nil {
		err = assign(reflect.ValueOf(&result).Elem(), v)
	}
	return result, err
}

var resourceType = reflect.TypeOf((*host.Resource)(nil))

func assign(dst reflect.Value, v any) error {
	if dst.CanAddr() {
		if decoder, ok := dst.Addr().Interface().(componentDecoder); ok {
			return decoder.SetComponentValue(v)
		}
	}
	src := reflect.ValueOf(v)
	if src.IsValid() && src.Type().AssignableTo(dst.Type()) {
		dst.Set(src)
		return nil
	}
	if src.IsValid() && src.Kind() == dst.Kind() && src.Type().ConvertibleTo(dst.Type()) {
		dst.Set(src.Convert(dst.Type()))
		return nil
	}
	switch dst.Kind() {
	case reflect.Pointer:
		if r, ok := v.(*host.Resource); ok && r != nil && dst.Type().Elem().Kind() == reflect.Struct {
			wrapper := reflect.New(dst.Type().Elem())
			if wrapper.Elem().NumField() == 1 && wrapper.Elem().Field(0).Type() == resourceType && wrapper.Elem().Field(0).CanSet() {
				wrapper.Elem().Field(0).Set(src)
				dst.Set(wrapper)
				return nil
			}
		}
	case reflect.Struct:
		return assignFields(dst, v)
	case reflect.Slice:
		if src.Kind() == reflect.Slice || src.Kind() == reflect.Array {
			list := reflect.MakeSlice(dst.Type(), src.Len(), src.Len())
			for i := 0; i < src.Len(); i++ {
				if err := assign(list.Index(i), src.Index(i).Interface()); err != nil {
					return fmt.Errorf("element %d: %w", i, err)
				}
			}
			dst.Set(list)
			return nil
		}
	}
	return fmt.Errorf("cannot decode %T as %s", v, dst.Type())
}

func assignFields(dst reflect.Value, v any) error {
	for i := 0; i < dst.NumField(); i++ {
		tag := dst.Type().Field(i).Tag.Get("wit")
		field := dst.Field(i)
		if !field.CanSet() || tag == "" {
			return fmt.Errorf("missing WIT field mapping for %s", dst.Type().Field(i).Name)
		}
		var value any
		var ok bool
		switch source := v.(type) {
		case types.Record:
			value, ok = source[tag]
		case []any:
			ok = i < len(source) && tag == strconv.Itoa(i)
			if ok {
				value = source[i]
			}
		}
		if !ok {
			return fmt.Errorf("missing field %q in %T", tag, v)
		}
		if err := assign(field, value); err != nil {
			return fmt.Errorf("field %q: %w", tag, err)
		}
	}
	return nil
}
