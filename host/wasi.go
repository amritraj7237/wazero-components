package host

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"sync"
	"time"

	"github.com/amritraj7237/wazero-components/types"
)

// WASIConfig defines the capabilities exposed to a Preview 2 command.
// Environment and arguments are explicit, in the supplied order.
type WASIConfig struct {
	Stdout      io.Writer
	Stderr      io.Writer
	Environment [][2]string
	Args        []string
	Preopens    []Preopen
}

type streamState struct {
	writer io.Writer
	mutex  *sync.Mutex
}

// WASI creates synchronous Preview 2 imports for the configured capabilities.
func WASI(config WASIConfig) Imports {
	out, errOut := config.Stdout, config.Stderr
	if out == nil {
		out = io.Discard
	}
	if errOut == nil {
		errOut = io.Discard
	}
	lock := new(sync.Mutex)
	entries := make(Imports)
	environment := append([][2]string(nil), config.Environment...)
	args := append([]string{}, config.Args...)
	preopens := append([]Preopen(nil), config.Preopens...)
	clockOrigin := time.Now()
	for minor := 0; minor <= 12; minor++ {
		version := "@0.2." + strconv.Itoa(minor) + "#"
		entries["wasi:cli/stdout"+version+"get-stdout"] = streamConstructor(out, lock)
		entries["wasi:cli/stderr"+version+"get-stderr"] = streamConstructor(errOut, lock)
		entries["wasi:cli/environment"+version+"get-environment"] = func(context.Context, []any) (any, error) {
			return environment, nil
		}
		entries["wasi:cli/environment"+version+"get-arguments"] = func(context.Context, []any) (any, error) {
			return args, nil
		}
		entries["wasi:cli/environment"+version+"initial-cwd"] = func(context.Context, []any) (any, error) {
			return types.Variant{Case: "none"}, nil
		}
		prefix := "wasi:io/streams" + version + "[method]output-stream."
		for _, name := range []string{"write", "blocking-write-and-flush", "flush", "blocking-flush", "check-write", "write-zeroes", "blocking-write-zeroes-and-flush"} {
			entries[prefix+name] = streamMethod(name)
		}
		addClockImports(entries, version, clockOrigin)
		addRandomImports(entries, version)
		addFilesystemImports(entries, version, preopens)
	}
	return entries
}

func streamConstructor(w io.Writer, lock *sync.Mutex) Func {
	return func(context.Context, []any) (any, error) {
		return NewResource(streamState{writer: w, mutex: lock}, nil), nil
	}
}

func streamMethod(name string) Func {
	return func(_ context.Context, args []any) (any, error) {
		if len(args) == 0 {
			return nil, fmt.Errorf("missing WASI output stream")
		}
		r, ok := args[0].(*Resource)
		if !ok {
			return nil, fmt.Errorf("expected WASI output stream resource")
		}
		rep, err := r.Value()
		if err != nil {
			return nil, err
		}
		stream, ok := rep.(streamState)
		if !ok {
			return nil, fmt.Errorf("invalid WASI output stream")
		}
		stream.mutex.Lock()
		defer stream.mutex.Unlock()
		var value any
		switch name {
		case "check-write":
			value = uint64(4096)
		case "write", "blocking-write-and-flush":
			if len(args) != 2 {
				return nil, fmt.Errorf("output stream write requires bytes")
			}
			data, ok := args[1].([]byte)
			if !ok {
				return nil, fmt.Errorf("output stream write requires list<u8>")
			}
			n, writeErr := stream.writer.Write(data)
			err = writeErr
			if err == nil && n != len(data) {
				err = io.ErrShortWrite
			}
		case "write-zeroes", "blocking-write-zeroes-and-flush":
			if len(args) != 2 {
				return nil, fmt.Errorf("output stream write-zeroes requires a count")
			}
			n, ok := args[1].(uint64)
			if !ok || n > 1<<20 {
				return nil, fmt.Errorf("invalid WASI zero-write count")
			}
			written, writeErr := stream.writer.Write(make([]byte, n))
			err = writeErr
			if err == nil && uint64(written) != n {
				err = io.ErrShortWrite
			}
		}
		if err == nil && (name == "flush" || name == "blocking-flush" ||
			name == "blocking-write-and-flush" || name == "blocking-write-zeroes-and-flush") {
			if writer, ok := stream.writer.(interface{ Flush() error }); ok {
				err = writer.Flush()
			}
		}
		if err != nil {
			return types.Variant{Case: "err", Value: types.Variant{Case: "closed"}}, nil
		}
		return types.Variant{Case: "ok", Value: value}, nil
	}
}
