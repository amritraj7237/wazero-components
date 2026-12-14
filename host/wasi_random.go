package host

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"fmt"
)

const maxWASIBytes = 16 << 20

func addRandomImports(entries Imports, version string) {
	entries["wasi:random/random"+version+"get-random-bytes"] = wasiRandomBytes
	entries["wasi:random/random"+version+"get-random-u64"] = wasiRandomU64
	entries["wasi:random/insecure"+version+"get-insecure-random-bytes"] = wasiRandomBytes
	entries["wasi:random/insecure"+version+"get-insecure-random-u64"] = wasiRandomU64
	entries["wasi:random/insecure-seed"+version+"insecure-seed"] = func(context.Context, []any) (any, error) {
		var bytes [16]byte
		if _, err := rand.Read(bytes[:]); err != nil {
			return nil, err
		}
		return [2]uint64{binary.LittleEndian.Uint64(bytes[:8]), binary.LittleEndian.Uint64(bytes[8:])}, nil
	}
}

func wasiRandomBytes(_ context.Context, args []any) (any, error) {
	if len(args) != 1 {
		return nil, fmt.Errorf("get-random-bytes expects one length")
	}
	length, ok := args[0].(uint64)
	if !ok || length > maxWASIBytes {
		return nil, fmt.Errorf("invalid get-random-bytes length")
	}
	data := make([]byte, int(length))
	if _, err := rand.Read(data); err != nil {
		return nil, err
	}
	return data, nil
}

func wasiRandomU64(context.Context, []any) (any, error) {
	var bytes [8]byte
	if _, err := rand.Read(bytes[:]); err != nil {
		return nil, err
	}
	return binary.LittleEndian.Uint64(bytes[:]), nil
}
