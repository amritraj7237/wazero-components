package witgen

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"strings"
	"unicode"
)

// Options selects the WIT world and the Go package of the wrappers.
type Options struct {
	Package string
	World   string
}

// Generate converts the JSON from wasm-tools component wit -j to formatted Go.
func Generate(data []byte, options Options) ([]byte, error) {
	if options.Package == "" {
		options.Package = "bindings"
	}
	if !token.IsIdentifier(options.Package) || options.Package == "_" {
		return nil, fmt.Errorf("invalid Go package %q", options.Package)
	}
	var doc document
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("read WIT JSON: %w", err)
	}
	chosen, err := selectWorld(doc.Worlds, options.World)
	if err != nil {
		return nil, err
	}
	e := emitter{doc: &doc, names: make([]string, len(doc.Types)), used: map[string]bool{}}
	for i, t := range doc.Types {
		tag, _, err := tagged(t.Kind)
		if err != nil {
			return nil, fmt.Errorf("type %d: %w", i, err)
		}
		if t.Name != "" {
			e.names[i] = e.unique(ident(t.Name))
		} else {
			switch tag {
			case "record", "variant", "enum", "flags", "tuple", "option", "result":
				e.names[i] = e.unique(fmt.Sprintf("%s%d", ident(tag), i))
			}
		}
	}
	for i, t := range doc.Types {
		if e.names[i] != "" {
			if err := e.emitType(e.names[i], t.Kind); err != nil {
				return nil, fmt.Errorf("type %d (%s): %w", i, e.names[i], err)
			}
		}
	}
	rootExports, exports, err := doc.split(chosen, false)
	if err != nil {
		return nil, err
	}
	rootImports, imports, err := doc.split(chosen, true)
	if err != nil {
		return nil, err
	}
	if len(rootExports) != 0 {
		exports = append([]interfaceBinding{{name: chosen.Name, funcs: rootExports}}, exports...)
	}
	for _, exp := range exports {
		if err := e.emitClient(exp); err != nil {
			return nil, err
		}
	}
	if len(rootImports) != 0 {
		imports = append([]interfaceBinding{{name: chosen.Name, funcs: rootImports}}, imports...)
	}
	for _, imp := range imports {
		if err := e.emitRegistrar(imp, len(imports) == 1); err != nil {
			return nil, err
		}
	}
	return sourceFile(options.Package, e.body.String())
}

func selectWorld(worlds []world, wanted string) (world, error) {
	if wanted == "" && len(worlds) == 1 {
		return worlds[0], nil
	}
	for _, w := range worlds {
		if w.Name == wanted && wanted != "" {
			return w, nil
		}
	}
	if wanted == "" {
		return world{}, fmt.Errorf("select a WIT world with -world")
	}
	return world{}, fmt.Errorf("WIT world %q was not found", wanted)
}

func sourceFile(pkg, body string) ([]byte, error) {
	header := "package " + pkg + "\n"
	file, err := parser.ParseFile(token.NewFileSet(), "", header+body, parser.SkipObjectResolution)
	if err != nil {
		return nil, fmt.Errorf("format wrappers: %w", err)
	}
	used := make(map[string]bool)
	ast.Inspect(file, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok {
			if name, ok := sel.X.(*ast.Ident); ok {
				used[name.Name] = true
			}
		}
		return true
	})
	paths := map[string]string{
		"context": "context", "fmt": "fmt",
		"host":   "github.com/amritraj7237/wazero-components/host",
		"types":  "github.com/amritraj7237/wazero-components/types",
		"witgen": "github.com/amritraj7237/wazero-components/witgen",
	}
	var imports strings.Builder
	for _, name := range keys(paths) {
		if used[name] {
			fmt.Fprintf(&imports, "%q\n", paths[name])
		}
	}
	if imports.Len() != 0 {
		header += "\nimport (\n" + imports.String() + ")\n"
	}
	return format.Source([]byte(header + body))
}

type emitter struct {
	doc   *document
	body  bytes.Buffer
	names []string
	used  map[string]bool
}

func (e *emitter) write(pattern string, args ...any) {
	fmt.Fprintf(&e.body, pattern, args...)
}

func (e *emitter) unique(base string) string {
	name := base
	for suffix := 2; e.used[name]; suffix++ {
		name = fmt.Sprintf("%s%d", base, suffix)
	}
	e.used[name] = true
	return name
}

func ident(name string) string {
	parts := strings.FieldsFunc(name, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	for i, part := range parts {
		runes := []rune(part)
		runes[0] = unicode.ToUpper(runes[0])
		parts[i] = string(runes)
	}
	result := strings.Join(parts, "")
	if result == "" || !token.IsIdentifier(result) {
		return "Wit" + result
	}
	return result
}

func isLocalName(name string) bool {
	return token.IsIdentifier(name) && name != "_"
}

var primitives = map[string]string{
	"bool": "bool", "u8": "uint8", "s8": "int8", "u16": "uint16", "s16": "int16",
	"u32": "uint32", "s32": "int32", "u64": "uint64", "s64": "int64",
	"f32": "float32", "f64": "float64", "char": "rune", "string": "string",
}

func (e *emitter) goType(ref reference) (string, error) {
	return e.resolve(ref, 0)
}

func (e *emitter) resolve(ref reference, depth int) (string, error) {
	if depth > 64 {
		return "", fmt.Errorf("WIT alias nesting exceeds 64 levels")
	}
	if absent(ref) {
		return "struct{}", nil
	}
	var primitive string
	if json.Unmarshal(ref, &primitive) == nil {
		if name, ok := primitives[primitive]; ok {
			return name, nil
		}
		return "", fmt.Errorf("unsupported WIT primitive %q", primitive)
	}
	var index int
	if err := json.Unmarshal(ref, &index); err != nil || index < 0 || index >= len(e.doc.Types) {
		return "", fmt.Errorf("invalid WIT type reference %s", ref)
	}
	tag, data, err := tagged(e.doc.Types[index].Kind)
	if err != nil {
		return "", err
	}
	if tag == "resource" {
		return "*" + e.names[index], nil
	}
	if names := e.names[index]; names != "" {
		return names, nil
	}
	if tag == "type" {
		return e.resolve(data, depth+1)
	}
	if tag == "list" {
		goName, err := e.resolve(data, depth+1)
		return "[]" + goName, err
	}
	if tag == "handle" {
		_, target, err := tagged(data)
		if err != nil {
			return "", err
		}
		return e.resolve(target, depth+1)
	}
	return "", fmt.Errorf("unsupported anonymous WIT type %q", tag)
}

func (e *emitter) emitType(name string, raw json.RawMessage) error {
	tag, data, err := tagged(raw)
	if err != nil {
		return err
	}
	switch tag {
	case "record", "tuple", "enum", "flags", "variant":
		var model struct {
			Fields, Cases, Flags []field
			Types                []reference
		}
		if err := json.Unmarshal(data, &model); err != nil {
			return err
		}
		switch tag {
		case "record":
			return e.emitRecord(name, model.Fields, false)
		case "tuple":
			for i, ref := range model.Types {
				model.Fields = append(model.Fields, field{Name: fmt.Sprint(i), Type: ref})
			}
			return e.emitRecord(name, model.Fields, true)
		case "enum":
			e.write("\ntype %s string\n", name)
			e.emitConstants(name, model.Cases)
		case "flags":
			flag := e.unique(name + "Flag")
			e.write("\ntype %s string\ntype %s []%s\n", flag, name, flag)
			e.emitConstants(flag, model.Flags)
		case "variant":
			return e.emitVariant(name, model.Cases)
		}
	case "option":
		value, err := e.goType(data)
		if err != nil {
			return err
		}
		e.write("\ntype %s struct { Value *%s }\n", name, value)
		e.write("func (v %s) ComponentValue() any { if v.Value == nil { return types.Variant{Case:\"none\"} }; return types.Variant{Case:\"some\", Value:witgen.Argument(*v.Value)} }\n", name)
		e.write("func (v *%s) SetComponentValue(x any) error { tag := types.AsVariant(x, false); switch tag.Case { case \"none\": v.Value = nil; return nil; case \"some\": value, err := witgen.Result[%s](tag.Value, nil); if err == nil { v.Value = &value }; return err; default: return fmt.Errorf(\"invalid %s case %%q\", tag.Case) } }\n", name, value, name)
	case "result":
		var result struct{ Ok, Err reference }
		if err := json.Unmarshal(data, &result); err != nil {
			return err
		}
		return e.emitResult(name, result.Ok, result.Err)
	case "resource":
		e.write("\ntype %s struct { *host.Resource }\n", name)
		e.write("func (v *%s) ComponentValue() any { return v.Resource }\n", name)
	case "type", "list", "handle":
		if tag == "handle" {
			_, data, err = tagged(data)
			if err != nil {
				return err
			}
		}
		target, err := e.goType(data)
		if err != nil {
			return err
		}
		if tag == "list" {
			e.write("\ntype %s []%s\n", name, target)
		} else {
			e.write("\ntype %s = %s\n", name, target)
		}
	default:
		return fmt.Errorf("unsupported WIT type kind %q", tag)
	}
	return nil
}

func (e *emitter) emitRecord(name string, fields []field, tuple bool) error {
	e.write("\ntype %s struct {\n", name)
	for i, f := range fields {
		value, err := e.goType(f.Type)
		if err != nil {
			return err
		}
		goName := ident(f.Name)
		if tuple {
			goName = fmt.Sprintf("Item%d", i)
		}
		e.write("%s %s `wit:%q`\n", goName, value, f.Name)
	}
	e.write("}\n")
	return nil
}

func (e *emitter) emitConstants(name string, cases []field) {
	for _, f := range cases {
		e.write("const %s %s = %q\n", e.unique(name+ident(f.Name)), name, f.Name)
	}
}

func (e *emitter) emitVariant(name string, cases []field) error {
	e.write("\ntype %s struct { Case string\n", name)
	for _, f := range cases {
		if !absent(f.Type) {
			value, err := e.goType(f.Type)
			if err != nil {
				return err
			}
			e.write("Payload%s %s\n", ident(f.Name), value)
		}
	}
	e.write("}\nfunc (v %s) ComponentValue() any { tag := types.Variant{Case:v.Case}; switch v.Case {\n", name)
	for _, f := range cases {
		if !absent(f.Type) {
			e.write("case %q: tag.Value = witgen.Argument(v.Payload%s)\n", f.Name, ident(f.Name))
		}
	}
	e.write("}; return tag }\nfunc (v *%s) SetComponentValue(x any) error { tag := types.AsVariant(x, false); switch tag.Case {\n", name)
	for _, f := range cases {
		e.write("case %q:\n", f.Name)
		if absent(f.Type) {
			e.write("*v = %s{Case:tag.Case}; return nil\n", name)
		} else {
			value, err := e.goType(f.Type)
			if err != nil {
				return err
			}
			e.write("payload, err := witgen.Result[%s](tag.Value,nil); if err == nil { *v = %s{Case:tag.Case, Payload%s:payload} }; return err\n", value, name, ident(f.Name))
		}
	}
	e.write("default: return fmt.Errorf(\"invalid %s case %%q\",tag.Case) } }\n", name)
	return nil
}

func (e *emitter) emitResult(name string, ok, fail reference) error {
	okType, err := e.goType(ok)
	if err != nil {
		return err
	}
	errType, err := e.goType(fail)
	if err != nil {
		return err
	}
	e.write("\ntype %s struct { OK bool; Value %s; Error %s }\n", name, okType, errType)
	e.write("func (v %s) ComponentValue() any { if v.OK { return types.Variant{Case:\"ok\", Value:%s} }; return types.Variant{Case:\"err\", Value:%s} }\n", name, payload(ok, "v.Value"), payload(fail, "v.Error"))
	e.write("func (v *%s) SetComponentValue(x any) error { tag := types.AsVariant(x,false); switch tag.Case {\n", name)
	for _, arm := range []struct {
		tag, field, init, goType string
		ref                      reference
	}{
		{"ok", "Value", "OK:true,", okType, ok}, {"err", "Error", "", errType, fail},
	} {
		e.write("case %q:\n", arm.tag)
		if absent(arm.ref) {
			e.write("*v = %s{%s}; return nil\n", name, arm.init)
		} else {
			e.write("value, err := witgen.Result[%s](tag.Value,nil); if err == nil { *v = %s{%s %s:value} }; return err\n", arm.goType, name, arm.init, arm.field)
		}
	}
	e.write("default: return fmt.Errorf(\"invalid %s case %%q\", tag.Case) } }\n", name)
	return nil
}

func payload(ref reference, expr string) string {
	if absent(ref) {
		return "nil"
	}
	return "witgen.Argument(" + expr + ")"
}
