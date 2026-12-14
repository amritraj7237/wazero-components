package value

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"unicode/utf8"
)

func Integer(v any, bits int, signed bool) (uint64, error) {
	if n, ok := v.(json.Number); ok {
		if signed {
			parsed, err := strconv.ParseInt(string(n), 10, bits)
			return uint64(parsed), err
		}
		return strconv.ParseUint(string(n), 10, bits)
	}
	return IntegerValue(reflect.ValueOf(v), bits, signed)
}

func IntegerValue(r reflect.Value, bits int, signed bool) (uint64, error) {
	switch r.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		i := r.Int()
		if signed && (bits == 64 || (i >= -(int64(1)<<(bits-1)) && i < int64(1)<<(bits-1))) ||
			!signed && i >= 0 && (bits == 64 || uint64(i) < uint64(1)<<bits) {
			return uint64(i), nil
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		u := r.Uint()
		if signed && u < uint64(1)<<(bits-1) || !signed && (bits == 64 || u < uint64(1)<<bits) {
			return u, nil
		}
	}
	return 0, fmt.Errorf("%v does not fit a %d-bit integer of the requested type", r, bits)
}

func Float(v any, narrow bool) (float64, error) {
	var f float64
	switch n := v.(type) {
	case float32:
		f = float64(n)
	case float64:
		f = n
	case json.Number:
		var err error
		f, err = n.Float64()
		if err != nil {
			return 0, err
		}
	default:
		return 0, fmt.Errorf("expected float, got %T", v)
	}
	if narrow && math.IsInf(float64(float32(f)), 0) && !math.IsInf(f, 0) {
		return 0, fmt.Errorf("f32 overflow")
	}
	return f, nil
}

func Rune(v any) (rune, error) {
	switch c := v.(type) {
	case rune:
		if utf8.ValidRune(c) {
			return c, nil
		}
	case string:
		r, size := utf8.DecodeRuneInString(c)
		if utf8.ValidString(c) && size > 0 && size == len(c) {
			return r, nil
		}
	}
	return 0, fmt.Errorf("invalid Unicode scalar %v", v)
}
