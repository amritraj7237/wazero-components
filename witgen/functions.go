package witgen

import (
	"fmt"
	"strings"
)

type method struct {
	goName, witName, result, returns string
	params                           []parameter
}

type parameter struct{ name, typ string }

func (e *emitter) methods(binding interfaceBinding) ([]method, error) {
	used := map[string]bool{}
	methods := make([]method, 0, len(binding.funcs))
	for _, f := range binding.funcs {
		kind, _, err := tagged(f.Kind)
		if err != nil {
			return nil, fmt.Errorf("invalid function kind for %q: %w", f.Name, err)
		}
		m := method{witName: f.Name, returns: "error"}
		short := f.Name
		switch kind {
		case "freestanding":
		case "constructor":
			short = "new-" + strings.TrimPrefix(short, "[constructor]")
		case "method", "static":
			short = strings.TrimPrefix(short, "["+kind+"]")
		default:
			return nil, fmt.Errorf("unsupported function kind %q", kind)
		}
		m.goName = ident(short)
		if used[m.goName] {
			return nil, fmt.Errorf("functions in %q map to the same Go name %q", binding.name, m.goName)
		}
		used[m.goName] = true
		usedParams := map[string]bool{"ctx": true, "c": true, "err": true, "witgen": true, "context": true, "nil": true, "host": true}
		for n, p := range f.Params {
			goType, err := e.goType(p.Type)
			if err != nil {
				return nil, fmt.Errorf("%s parameter %q: %w", f.Name, p.Name, err)
			}
			name := ident(p.Name)
			name = strings.ToLower(name[:1]) + name[1:]
			if usedParams[name] || !isLocalName(name) {
				name = fmt.Sprintf("arg%d", n)
				for usedParams[name] {
					name += "_"
				}
			}
			usedParams[name] = true
			m.params = append(m.params, parameter{name, goType})
		}
		if !absent(f.Result) {
			m.result, err = e.goType(f.Result)
			if err != nil {
				return nil, fmt.Errorf("%s result: %w", f.Name, err)
			}
			m.returns = "(" + m.result + ", error)"
		}
		methods = append(methods, m)
	}
	return methods, nil
}

func (m method) signature() string {
	var params strings.Builder
	params.WriteString("ctx context.Context")
	for _, p := range m.params {
		fmt.Fprintf(&params, ", %s %s", p.name, p.typ)
	}
	return params.String()
}

func (e *emitter) emitClient(binding interfaceBinding) error {
	methods, err := e.methods(binding)
	if err != nil {
		return err
	}
	name := e.unique(ident(binding.name))
	constructor := e.unique("New" + name)
	e.write("\ntype %s struct { instance *host.Instance; prefix string }\n", name)
	e.write("func %s(instance *host.Instance, interfaceName ...string) *%s { name := %q; if len(interfaceName) != 0 { name = interfaceName[0] }; if name != \"\" { name += \"#\" }; return &%s{instance:instance,prefix:name} }\n", constructor, name, binding.path, name)
	for _, m := range methods {
		e.write("func (c *%s) %s(%s) %s {\n", name, m.goName, m.signature(), m.returns)
		if m.result != "" {
			e.write("return witgen.Result[%s](", m.result)
		} else {
			e.write("_, err := ")
		}
		e.write("c.instance.Call(ctx, c.prefix+%q", m.witName)
		for _, p := range m.params {
			e.write(", witgen.Argument(%s)", p.name)
		}
		if m.result != "" {
			e.write("))\n}\n")
		} else {
			e.write(")\nreturn err\n}\n")
		}
	}
	return nil
}

func (e *emitter) emitRegistrar(binding interfaceBinding, single bool) error {
	methods, err := e.methods(binding)
	if err != nil {
		return err
	}
	if len(methods) == 0 {
		return nil
	}
	name, register := "Host"+ident(binding.name), "Register"+ident(binding.name)
	if single {
		name, register = "HostInterface", "RegisterHost"
	}
	name, register = e.unique(name), e.unique(register)
	e.write("\ntype %s interface {\n", name)
	for _, m := range methods {
		e.write("%s(%s) %s\n", m.goName, m.signature(), m.returns)
	}
	e.write("}\nfunc %s(linker host.Imports, impl %s) error {\n", register, name)
	e.write("if linker == nil || impl == nil { return fmt.Errorf(\"host imports and implementation are required\") }\n")
	prefix := binding.path
	if prefix != "" {
		prefix += "#"
	}
	for _, m := range methods {
		e.write("linker[%q] = func(ctx context.Context, args []any) (any, error) {\n", prefix+m.witName)
		e.write("if len(args) != %d { return nil, fmt.Errorf(\"%s expects %d arguments\") }\n", len(m.params), m.goName, len(m.params))
		var args strings.Builder
		for i, p := range m.params {
			e.write("arg%d, err := witgen.Result[%s](args[%d],nil); if err != nil { return nil, fmt.Errorf(\"argument %d: %%w\",err) }\n", i, p.typ, i, i)
			fmt.Fprintf(&args, ", arg%d", i)
		}
		if m.result == "" {
			e.write("return nil, impl.%s(ctx%s)\n", m.goName, args.String())
		} else {
			e.write("result, err := impl.%s(ctx%s); if err != nil { return nil, err }; return witgen.Argument(result), nil\n", m.goName, args.String())
		}
		e.write("}\n")
	}
	e.write("return nil\n}\n")
	return nil
}
