// Package binary decodes the synchronous, memory32 WebAssembly component format.
package binary

import (
	"fmt"
	"unicode/utf8"
)

const maxEntries = 1 << 16

// Reader reads Wasm binary fields using sticky, offset-bearing errors.
type Reader struct {
	Data []byte
	Pos  int
	Err  error
}

func (r *Reader) Fail(format string, args ...any) {
	if r.Err == nil {
		r.Err = fmt.Errorf("offset 0x%x: %s", r.Pos, fmt.Sprintf(format, args...))
	}
}

func (r *Reader) Take(size uint32) []byte {
	if r.Err != nil {
		return nil
	}
	if uint64(size) > uint64(len(r.Data)-r.Pos) {
		r.Fail("truncated field of %d bytes", size)
		return nil
	}
	start := r.Pos
	r.Pos += int(size)
	return r.Data[start:r.Pos]
}

func (r *Reader) Byte() byte {
	if b := r.Take(1); len(b) != 0 {
		return b[0]
	}
	return 0
}

func (r *Reader) Expect(want byte) {
	if got := r.Byte(); got != want {
		r.Fail("expected opcode 0x%02x, got 0x%02x", want, got)
	}
}

func (r *Reader) U32() uint32 {
	var value uint32
	for i := uint(0); i < 5; i++ {
		b := r.Byte()
		if i == 4 && b > 0x0f {
			r.Fail("invalid u32 LEB128")
			return 0
		}
		value |= uint32(b&0x7f) << (7 * i)
		if b&0x80 == 0 {
			return value
		}
	}
	return 0
}

func (r *Reader) Count() int {
	count := r.U32()
	if count > maxEntries || uint64(count) > uint64(len(r.Data)-r.Pos) {
		r.Fail("invalid or oversized vector of %d entries", count)
		return 0
	}
	return int(count)
}

func (r *Reader) Name() string {
	b := r.Take(r.U32())
	if !utf8.Valid(b) {
		r.Fail("invalid UTF-8 name")
	}
	return string(b)
}

func (r *Reader) Done() error {
	if r.Pos != len(r.Data) {
		r.Fail("unexpected trailing bytes")
	}
	return r.Err
}

func readVector[T any](r *Reader, next func(*Reader) T) []T {
	n := r.Count()
	result := make([]T, 0, n)
	for i := 0; i < n && r.Err == nil; i++ {
		result = append(result, next(r))
	}
	return result
}
