package abi

import (
	"context"
	"encoding/binary"
	"fmt"
	"reflect"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/amritraj7237/wazero-components/types"
)

type Memory interface {
	Read(offset, count uint32) ([]byte, bool)
	Write(offset uint32, value []byte) bool
}

type ResourceAdapter interface {
	Lower(*types.Type, any) (uint32, error)
	Lift(*types.Type, uint32) (any, error)
}

type Encoding byte

const (
	UTF8 Encoding = iota
	UTF16
	Latin1UTF16
	maxValueBytes          = 64 << 20
	maxListElements        = 1 << 20
	utf16Tag        uint32 = 1 << 31
)

type Adapter struct {
	Memory    Memory
	Realloc   func(context.Context, uint32, uint32, uint32, uint32) (uint32, error)
	Encoding  Encoding
	Resources ResourceAdapter
	work      uint64
}

func (a *Adapter) charge(size uint64) error {
	a.work += size
	if a.work > maxValueBytes {
		return fmt.Errorf("canonical call exceeds its memory transfer limit")
	}
	return nil
}

func (a *Adapter) read(ptr, size, alignment uint32) ([]byte, error) {
	if a.Memory == nil {
		return nil, fmt.Errorf("canonical operation requires guest memory")
	}
	if ptr%alignment != 0 || size > maxValueBytes || uint64(ptr)+uint64(size) > 1<<32 {
		return nil, fmt.Errorf("invalid guest memory range at 0x%x with size %d and alignment %d", ptr, size, alignment)
	}
	if b, ok := a.Memory.Read(ptr, size); ok && uint32(len(b)) == size {
		return b, nil
	}
	return nil, fmt.Errorf("guest memory range at 0x%x with size %d is out of bounds", ptr, size)
}

func (a *Adapter) alloc(ctx context.Context, size, alignment uint32) (uint32, error) {
	if size > maxValueBytes {
		return 0, fmt.Errorf("canonical allocation exceeds %d bytes", maxValueBytes)
	}
	if a.Realloc == nil {
		return 0, fmt.Errorf("canonical operation requires guest realloc")
	}
	ptr, err := a.Realloc(ctx, 0, 0, alignment, size)
	if err != nil {
		return 0, fmt.Errorf("guest realloc: %w", err)
	}
	_, err = a.read(ptr, size, alignment)
	return ptr, err
}

func (a *Adapter) write(ptr uint32, bytes []byte) error {
	if len(bytes) == 0 {
		return nil
	}
	if !a.Memory.Write(ptr, bytes) {
		return fmt.Errorf("guest memory write at 0x%x is out of bounds", ptr)
	}
	return nil
}

func (a *Adapter) lowerString(ctx context.Context, v any) (uint32, uint32, error) {
	text, ok := v.(string)
	if !ok || !utf8.ValidString(text) {
		return 0, 0, fmt.Errorf("expected a valid UTF-8 Go string")
	}
	if len(text) > maxValueBytes {
		return 0, 0, fmt.Errorf("string exceeds the size limit")
	}
	if err := a.charge(uint64(len(text))); err != nil {
		return 0, 0, err
	}
	size, alignment := uint32(len(text)), uint32(1)
	var data []byte
	switch a.Encoding {
	case UTF8:
		data = []byte(text)
	case UTF16, Latin1UTF16:
		alignment = 2
		if a.Encoding == Latin1UTF16 {
			data = make([]byte, 0, len(text))
			for _, r := range text {
				if r > 255 {
					data = nil
					break
				}
				data = append(data, byte(r))
			}
			if data != nil {
				size = uint32(len(data))
				break
			}
		}
		units := utf16.Encode([]rune(text))
		size = uint32(len(units))
		data = make([]byte, 2*len(units))
		for i, unit := range units {
			binary.LittleEndian.PutUint16(data[i*2:], unit)
		}
		if a.Encoding == Latin1UTF16 {
			size |= utf16Tag
		}
	default:
		return 0, 0, fmt.Errorf("unknown string encoding %d", a.Encoding)
	}
	ptr, err := a.alloc(ctx, uint32(len(data)), alignment)
	if err != nil {
		return 0, 0, err
	}
	return ptr, size, a.write(ptr, data)
}

func (a *Adapter) liftString(ptr, length uint32) (string, error) {
	utf16Encoded := a.Encoding == UTF16 || (a.Encoding == Latin1UTF16 && length&utf16Tag != 0)
	align := uint32(1)
	if a.Encoding == Latin1UTF16 {
		length &^= utf16Tag
		align = 2
	}
	if utf16Encoded {
		align = 2
		if length > maxValueBytes/2 {
			return "", fmt.Errorf("UTF-16 string exceeds the size limit")
		}
		length *= 2
	}
	if err := a.charge(uint64(length)); err != nil {
		return "", err
	}
	data, err := a.read(ptr, length, align)
	if err != nil {
		return "", err
	}
	switch {
	case utf16Encoded:
		units := make([]uint16, length/2)
		for i := range units {
			units[i] = binary.LittleEndian.Uint16(data[i*2:])
		}
		for i := 0; i < len(units); i++ {
			c := units[i]
			if c >= 0xd800 && c <= 0xdbff {
				i++
				if i < len(units) && units[i] >= 0xdc00 && units[i] <= 0xdfff {
					continue
				}
				return "", fmt.Errorf("invalid UTF-16 high surrogate")
			}
			if c >= 0xdc00 && c <= 0xdfff {
				return "", fmt.Errorf("invalid UTF-16 low surrogate")
			}
		}
		return string(utf16.Decode(units)), nil
	case a.Encoding == Latin1UTF16:
		runes := make([]rune, len(data))
		for i, b := range data {
			runes[i] = rune(b)
		}
		return string(runes), nil
	case a.Encoding == UTF8 && utf8.Valid(data):
		return string(data), nil
	default:
		return "", fmt.Errorf("invalid UTF-8 guest string")
	}
}

func (s *shape) lowerList(ctx context.Context, a *Adapter, value any) (uint32, uint32, error) {
	r := reflect.ValueOf(value)
	if r.Kind() != reflect.Slice && r.Kind() != reflect.Array {
		return 0, 0, fmt.Errorf("expected a list, got %T", value)
	}
	child := s.children[0]
	n := r.Len()
	if n > maxListElements || uint64(n)*uint64(child.Size) > maxValueBytes {
		return 0, 0, fmt.Errorf("list exceeds the canonical value limit")
	}
	size := uint32(n) * child.Size
	if err := a.charge(uint64(n) * uint64(max(child.Size, 16))); err != nil {
		return 0, 0, err
	}
	ptr, err := a.alloc(ctx, size, child.Align)
	if err != nil {
		return 0, 0, err
	}
	if b, ok := value.([]byte); ok && child.typ.Kind == types.U8 {
		return ptr, uint32(n), a.write(ptr, b)
	}
	for i := 0; i < n; i++ {
		if err := child.store(ctx, a, ptr+uint32(i)*child.Size, r.Index(i).Interface()); err != nil {
			return 0, 0, fmt.Errorf("list item %d: %w", i, err)
		}
	}
	return ptr, uint32(n), nil
}

func (s *shape) liftList(a *Adapter, ptr, length uint32) (any, error) {
	child := s.children[0]
	if length > maxListElements || uint64(length)*uint64(child.Size) > maxValueBytes {
		return nil, fmt.Errorf("list exceeds the canonical value limit")
	}
	if err := a.charge(uint64(length) * uint64(max(child.Size, 16))); err != nil {
		return nil, err
	}
	data, err := a.read(ptr, child.Size*length, child.Align)
	if err != nil {
		return nil, err
	}
	if child.typ.Kind == types.U8 {
		return append([]byte{}, data...), nil
	}
	values := make([]any, length)
	for i := range values {
		values[i], err = child.load(a, ptr+uint32(i)*child.Size)
		if err != nil {
			return nil, fmt.Errorf("list item %d: %w", i, err)
		}
	}
	return values, nil
}

func (s *shape) store(ctx context.Context, a *Adapter, ptr uint32, value any) error {
	if _, err := a.read(ptr, s.Size, s.Align); err != nil {
		return err
	}
	switch s.typ.Kind {
	case types.String, types.List:
		ref, count, err := s.lowerPair(ctx, a, value)
		if err != nil {
			return err
		}
		var b [8]byte
		binary.LittleEndian.PutUint32(b[:], ref)
		binary.LittleEndian.PutUint32(b[4:], count)
		return a.write(ptr, b[:])
	case types.Tuple, types.RecordKind:
		items, err := s.members(value)
		if err != nil {
			return err
		}
		for i, child := range s.children {
			if err := child.store(ctx, a, ptr+s.offsets[i], items[i]); err != nil {
				return fmt.Errorf("field %d: %w", i, err)
			}
		}
		return nil
	case types.VariantKind, types.Enum, types.Option, types.ResultKind:
		id, payload, err := s.variant(value)
		if err != nil {
			return err
		}
		if err := put(a, ptr, s.tagSize, uint64(id)); err != nil {
			return err
		}
		if child := s.children[id]; child != nil {
			return child.store(ctx, a, ptr+s.payload, payload)
		}
		return nil
	default:
		v, err := s.scalar(value, a)
		if err != nil {
			return err
		}
		return put(a, ptr, s.Size, v)
	}
}

func (s *shape) load(a *Adapter, ptr uint32) (any, error) {
	data, err := a.read(ptr, s.Size, s.Align)
	if err != nil {
		return nil, err
	}
	switch s.typ.Kind {
	case types.String, types.List:
		return s.liftPair(a, binary.LittleEndian.Uint32(data), binary.LittleEndian.Uint32(data[4:]))
	case types.Tuple, types.RecordKind:
		values := make([]any, len(s.children))
		for i, child := range s.children {
			values[i], err = child.load(a, ptr+s.offsets[i])
			if err != nil {
				return nil, fmt.Errorf("field %d: %w", i, err)
			}
		}
		return s.aggregate(values), nil
	case types.VariantKind, types.Enum, types.Option, types.ResultKind:
		id := get(data[:s.tagSize])
		if id >= uint64(len(s.children)) {
			return s.tagged(id, nil)
		}
		var v any
		if child := s.children[id]; child != nil {
			v, err = child.load(a, ptr+s.payload)
			if err != nil {
				return nil, err
			}
		}
		return s.tagged(id, v)
	default:
		return s.fromScalar(get(data), a)
	}
}

func put(a *Adapter, ptr, size uint32, v uint64) error {
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], v)
	return a.write(ptr, b[:size])
}

func get(data []byte) uint64 {
	var buffer [8]byte
	copy(buffer[:], data)
	return binary.LittleEndian.Uint64(buffer[:])
}

func (s *shape) lowerPair(ctx context.Context, a *Adapter, v any) (uint32, uint32, error) {
	if s.typ.Kind == types.String {
		return a.lowerString(ctx, v)
	}
	return s.lowerList(ctx, a, v)
}

func (s *shape) liftPair(a *Adapter, ptr, count uint32) (any, error) {
	if s.typ.Kind == types.String {
		return a.liftString(ptr, count)
	}
	return s.liftList(a, ptr, count)
}
