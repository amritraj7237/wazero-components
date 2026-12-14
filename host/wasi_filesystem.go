package host

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"path"
	"slices"
	"strings"

	"github.com/amritraj7237/wazero-components/types"
)

// Preopen exposes a caller-owned filesystem under a name in the guest.
// The guest can only open and read relative paths in that filesystem.
type Preopen struct {
	GuestPath string
	FS        fs.FS
}

type wasiDescriptor struct {
	fsys fs.FS
	name string
	read bool
}

func addFilesystemImports(entries Imports, version string, preopens []Preopen) {
	prefix := "wasi:filesystem/types" + version + "[method]descriptor."
	entries["wasi:filesystem/preopens"+version+"get-directories"] = func(context.Context, []any) (any, error) {
		dirs := make([][2]any, 0, len(preopens))
		for _, preopen := range preopens {
			if preopen.FS == nil || preopen.GuestPath == "" {
				return nil, fmt.Errorf("each WASI preopen requires a filesystem and a guest path")
			}
			dirs = append(dirs, [2]any{NewResource(wasiDescriptor{fsys: preopen.FS, name: ".", read: true}, nil), preopen.GuestPath})
		}
		return dirs, nil
	}
	entries[prefix+"open-at"] = descriptorOpenAt
	entries[prefix+"read"] = descriptorRead
	entries[prefix+"get-flags"] = func(_ context.Context, args []any) (any, error) {
		d, err := descriptorArg(args, 1)
		if err != nil {
			return nil, err
		}
		flags := types.Flags{}
		if d.read {
			flags = append(flags, "read")
		}
		return wasiOK(flags), nil
	}
	entries[prefix+"get-type"] = func(_ context.Context, args []any) (any, error) {
		d, err := descriptorArg(args, 1)
		if err != nil {
			return nil, err
		}
		info, err := fs.Stat(d.fsys, d.name)
		if err != nil {
			return wasiFSError(err), nil
		}
		var tag string
		switch mode := info.Mode(); {
		case mode.IsRegular():
			tag = "regular-file"
		case mode.IsDir():
			tag = "directory"
		case mode&fs.ModeSymlink != 0:
			tag = "symbolic-link"
		case mode&fs.ModeSocket != 0:
			tag = "socket"
		case mode&fs.ModeNamedPipe != 0:
			tag = "fifo"
		case mode&fs.ModeCharDevice != 0:
			tag = "character-device"
		case mode&fs.ModeDevice != 0:
			tag = "block-device"
		default:
			tag = "unknown"
		}
		return wasiOK(tag), nil
	}
}

func descriptorArg(args []any, count int) (wasiDescriptor, error) {
	if len(args) != count {
		return wasiDescriptor{}, fmt.Errorf("descriptor method expects %d arguments", count)
	}
	r, ok := args[0].(*Resource)
	if !ok {
		return wasiDescriptor{}, fmt.Errorf("expected a filesystem descriptor")
	}
	value, err := r.Value()
	if err != nil {
		return wasiDescriptor{}, err
	}
	desc, ok := value.(wasiDescriptor)
	if !ok {
		return wasiDescriptor{}, fmt.Errorf("invalid filesystem descriptor")
	}
	return desc, nil
}

func descriptorOpenAt(_ context.Context, args []any) (any, error) {
	base, err := descriptorArg(args, 5)
	if err != nil {
		return nil, err
	}
	pathFlags, flagsOK := args[1].(types.Flags)
	name, pathOK := args[2].(string)
	openFlags, openOK := args[3].(types.Flags)
	descriptorFlags, descriptorOK := args[4].(types.Flags)
	if !flagsOK || !pathOK || !openOK || !descriptorOK {
		return nil, fmt.Errorf("invalid descriptor open-at arguments")
	}
	for _, flag := range openFlags {
		if flag != "directory" {
			return wasiErr("read-only"), nil
		}
	}
	for _, flag := range descriptorFlags {
		if flag != "read" {
			return wasiErr("read-only"), nil
		}
	}
	for _, flag := range pathFlags {
		if flag != "symlink-follow" {
			return wasiErr("invalid"), nil
		}
	}
	if !fs.ValidPath(name) || strings.ContainsAny(name, "\\:\x00") {
		return wasiErr("not-permitted"), nil
	}
	if name != "." && !base.read {
		return wasiErr("not-permitted"), nil
	}
	baseInfo, err := fs.Stat(base.fsys, base.name)
	if err != nil {
		return wasiFSError(err), nil
	}
	if !baseInfo.IsDir() {
		return wasiErr("not-directory"), nil
	}
	full, err := resolvePreopenPath(base, name)
	if err != nil {
		return wasiFSError(err), nil
	}
	info, err := fs.Stat(base.fsys, full)
	if err != nil {
		return wasiFSError(err), nil
	}
	if slices.Contains(openFlags, "directory") && !info.IsDir() {
		return wasiErr("not-directory"), nil
	}
	if !info.IsDir() && !info.Mode().IsRegular() {
		return wasiErr("unsupported"), nil
	}
	handle := NewResource(wasiDescriptor{fsys: base.fsys, name: full, read: slices.Contains(descriptorFlags, "read")}, nil)
	return wasiOK(handle), nil
}

func resolvePreopenPath(base wasiDescriptor, name string) (string, error) {
	current := base.name
	if name == "." {
		return current, nil
	}
	for _, part := range strings.Split(name, "/") {
		entries, err := fs.ReadDir(base.fsys, current)
		if err != nil {
			return "", err
		}
		i := slices.IndexFunc(entries, func(entry fs.DirEntry) bool { return entry.Name() == part })
		if i < 0 {
			return "", fs.ErrNotExist
		}
		if entries[i].Type()&fs.ModeSymlink != 0 {
			return "", fs.ErrPermission
		}
		current = path.Join(current, part)
	}
	return current, nil
}

func descriptorRead(ctx context.Context, args []any) (any, error) {
	desc, err := descriptorArg(args, 3)
	if err != nil {
		return nil, err
	}
	length, lengthOK := args[1].(uint64)
	offset, offsetOK := args[2].(uint64)
	if !lengthOK || !offsetOK {
		return nil, fmt.Errorf("descriptor read requires a u64 length and offset")
	}
	if !desc.read {
		return wasiErr("bad-descriptor"), nil
	}
	if length > maxWASIBytes || offset > math.MaxInt64 {
		return wasiErr("overflow"), nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f, err := desc.fsys.Open(desc.name)
	if err != nil {
		return wasiFSError(err), nil
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return wasiFSError(err), nil
	}
	if info.IsDir() {
		return wasiErr("is-directory"), nil
	}
	if offset >= uint64(max(info.Size(), 0)) {
		return wasiOK([2]any{[]byte{}, true}), nil
	}
	payload := make([]byte, int(length))
	var n int
	if reader, ok := f.(io.ReaderAt); ok {
		n, err = reader.ReadAt(payload, int64(offset))
	} else {
		if seeker, ok := f.(io.Seeker); ok {
			_, err = seeker.Seek(int64(offset), io.SeekStart)
		} else if offset > 0 {
			_, err = io.CopyN(io.Discard, f, int64(offset))
		}
		if err == nil {
			n, err = io.ReadFull(f, payload)
		}
	}
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return wasiFSError(err), nil
	}
	eof := errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || offset+uint64(n) >= uint64(info.Size())
	return wasiOK([2]any{payload[:n], eof}), nil
}

func wasiOK(value any) types.Variant    { return types.Variant{Case: "ok", Value: value} }
func wasiErr(code string) types.Variant { return types.Variant{Case: "err", Value: code} }

func wasiFSError(err error) types.Variant {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return wasiErr("no-entry")
	case errors.Is(err, fs.ErrPermission):
		return wasiErr("access")
	case errors.Is(err, fs.ErrInvalid):
		return wasiErr("invalid")
	default:
		return wasiErr("io")
	}
}
