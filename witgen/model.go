// Package witgen emits typed Go clients and import registrars for WIT worlds.
package witgen

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"sort"
	"strconv"
	"strings"
)

type reference = json.RawMessage

type definition struct {
	Name string
	Kind json.RawMessage
}

type field struct {
	Name string
	Type reference
}

type function struct {
	Name   string
	Kind   json.RawMessage
	Params []field
	Result reference
}

type item struct {
	Function  *function
	Interface *struct{ ID int }
	Type      *int
}

type world struct {
	Name             string
	Imports, Exports map[string]item
}

type witInterface struct {
	Name      string
	Package   int
	Functions map[string]function
}

type packageName struct {
	Name string
}

type document struct {
	Worlds     []world
	Interfaces []witInterface
	Types      []definition
	Packages   []packageName
}

// ReadWIT asks wasm-tools to resolve a WIT source directory, WIT file, or component.
func ReadWIT(ctx context.Context, path string) ([]byte, error) {
	data, err := exec.CommandContext(ctx, "wasm-tools", "component", "wit", "-j", path).Output()
	if ee, ok := err.(*exec.ExitError); ok {
		return nil, fmt.Errorf("wasm-tools component wit: %s", bytes.TrimSpace(ee.Stderr))
	}
	return data, err
}

func absent(raw reference) bool { return len(raw) == 0 || bytes.Equal(raw, []byte("null")) }

func tagged(raw json.RawMessage) (string, json.RawMessage, error) {
	var label string
	if json.Unmarshal(raw, &label) == nil && label != "" {
		return label, nil, nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return "", nil, err
	}
	if len(obj) != 1 {
		return "", nil, fmt.Errorf("expected one kind in %s", raw)
	}
	for name, data := range obj {
		return name, data, nil
	}
	return "", nil, fmt.Errorf("empty kind")
}

func keys[V any](m map[string]V) []string {
	names := make([]string, 0, len(m))
	for name := range m {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func (d *document) split(w world, imports bool) ([]function, []interfaceBinding, error) {
	source := w.Exports
	if imports {
		source = w.Imports
	}
	var funcs []function
	var interfaces []interfaceBinding
	for _, key := range keys(source) {
		x := source[key]
		switch {
		case x.Function != nil:
			funcs = append(funcs, *x.Function)
		case x.Interface != nil:
			id := x.Interface.ID
			if id < 0 || id >= len(d.Interfaces) {
				return nil, nil, fmt.Errorf("interface index %d is invalid", id)
			}
			details := d.Interfaces[id]
			binding := interfaceBinding{name: key, path: key}
			if key == "interface-"+strconv.Itoa(id) {
				if details.Package < 0 || details.Package >= len(d.Packages) || details.Name == "" {
					return nil, nil, fmt.Errorf("interface %d needs a package and a name", id)
				}
				pkg, version, _ := strings.Cut(d.Packages[details.Package].Name, "@")
				binding.name, binding.path = details.Name, pkg+"/"+details.Name
				if version != "" {
					binding.path += "@" + version
				}
			}
			for _, name := range keys(details.Functions) {
				binding.funcs = append(binding.funcs, details.Functions[name])
			}
			interfaces = append(interfaces, binding)
		case x.Type != nil:
			continue
		default:
			return nil, nil, fmt.Errorf("unsupported world item %q", key)
		}
	}
	return funcs, interfaces, nil
}

type interfaceBinding struct {
	name, path string
	funcs      []function
}
