package binary

import (
	"regexp"
	"slices"
	"strings"

	"github.com/amritraj7237/wazero-components/abi"
	"github.com/amritraj7237/wazero-components/types"
)

type functionType struct{ typ types.Func }
type resourceLabel struct {
	name  string
	owner *validationScope
}

var (
	labelPattern   = regexp.MustCompile(`^(?:[a-z][a-z0-9]*|[A-Z][A-Z0-9]*)(?:-(?:[a-z0-9]+|[A-Z0-9]+))*$`)
	wordsPattern   = regexp.MustCompile(`^[a-z][a-z0-9]*(?:-[a-z0-9]+)*$`)
	versionPattern = regexp.MustCompile(`^(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)(?:-[a-zA-Z0-9-]+(?:\.[a-zA-Z0-9-]+)*)?(?:\+[a-zA-Z0-9-]+(?:\.[a-zA-Z0-9-]+)*)?$`)
)

func canonicalName(name string) string {
	key := strings.ReplaceAll(strings.ToLower(name), "-", "")
	for _, prefix := range []string{"[method]", "[static]", "[get]"} {
		key = strings.TrimPrefix(key, prefix)
	}
	if resource, method, ok := strings.Cut(key, "."); ok && resource == method {
		return resource
	}
	return key
}

func checkExternName(label, name string, sort uint16, preceding interfaceShape) error {
	if strings.Contains(name, ":") || strings.Contains(name, "/") || strings.Contains(name, "@") {
		path, version, versioned := strings.Cut(name, "@")
		prefix, projection, named := strings.Cut(path, "/")
		namespace, pkg, qualified := strings.Cut(prefix, ":")
		if !named || !qualified || !wordsPattern.MatchString(namespace) || !wordsPattern.MatchString(pkg) ||
			!labelPattern.MatchString(projection) || (versioned && !versionPattern.MatchString(version)) {
			return invalid("name", "invalid %s interface name %q", label, name)
		}
		return nil
	}
	if !strings.HasPrefix(name, "[") {
		if !labelPattern.MatchString(name) {
			return invalid("name", "invalid %s name %q: must be kebab-case", label, name)
		}
		return nil
	}
	kind, body, _ := strings.Cut(name, "]")
	if kind == "[get" || kind == "[set" {
		return &UnsupportedError{"component property accessor names"}
	}
	resource, method, hasMethod := strings.Cut(body, ".")
	if sort != Func || !labelPattern.MatchString(resource) ||
		(kind != "[constructor" && kind != "[method" && kind != "[static") ||
		(kind == "[constructor" && hasMethod) ||
		(kind != "[constructor" && (!hasMethod || !labelPattern.MatchString(method))) {
		return invalid("name", "invalid annotated %s name %q", label, name)
	}
	if parent, ok := preceding[resource]; !ok || parent.sort != Type {
		return invalid("resource", "annotated %s %q needs a preceding resource type %q", label, name, resource)
	} else if _, ok := parent.info.(*resourceLabel); !ok {
		return invalid("resource", "annotated %s %q references a non-resource type %q", label, name, resource)
	}
	return nil
}

func sortedNames(values interfaceShape) []string {
	names := make([]string, 0, len(values))
	for name := range values {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func (s *validationScope) value(ref *ValType) (*types.Type, error) {
	if ref == nil {
		return nil, nil
	}
	if ref.Primitive != 0 {
		if ref.Primitive < 0x73 || ref.Primitive > 0x7f {
			return invalidValueType(ref.Primitive)
		}
		return types.New(types.Kind(ref.Primitive)), nil
	}
	return lookup[*types.Type](s, Type, ref.Index)
}

func invalidValueType(tag byte) (*types.Type, error) {
	return nil, invalid("type", "invalid component value type opcode 0x%x", tag)
}

func (s *validationScope) fields(labels []Label, named bool) ([]types.Field, error) {
	fields := make([]types.Field, len(labels))
	seen := make(map[string]bool)
	for i, field := range labels {
		if named {
			if !labelPattern.MatchString(field.Name) {
				return nil, invalid("label", "invalid type field %q at index %d: must be kebab-case", field.Name, i)
			}
			key := canonicalName(field.Name)
			if seen[key] {
				return nil, invalid("duplicate", "duplicate type field %q at index %d", field.Name, i)
			}
			seen[key] = true
		}
		t, err := s.value(field.Type)
		if err != nil {
			return nil, err
		}
		fields[i] = types.Field{Name: field.Name, Type: t}
	}
	return fields, nil
}

func (s *validationScope) define(d Definition, depth int) error {
	switch d.Kind {
	case 0x40:
		args, err := s.fields(d.Args, true)
		if err != nil {
			return err
		}
		result, err := s.value(d.Result)
		if err != nil {
			return err
		}
		if hasBorrow(result, make(map[*types.Type]bool)) {
			return invalid("borrow", "function type index %d contains a borrow in its result", len(s.indices[Type]))
		}
		return s.add(Type, functionType{typ: types.Func{Params: args, Result: result}})
	case 0x41, 0x42:
		if depth >= 64 {
			return invalid("limit", "component type nesting exceeds 64 levels")
		}
		local := newValidationScope(s.v, s)
		for _, decl := range d.Decls {
			var err error
			switch decl.Kind {
			case 0:
				err = local.add(CoreType, nil)
			case 1:
				if decl.Type == nil {
					return invalid("type", "missing nested type definition")
				}
				if decl.Type.Kind == 0x3f {
					return invalid("resource", "resource definitions are invalid inside an interface or component type")
				}
				err = local.define(*decl.Type, depth+1)
			case 2:
				err = local.alias(decl.Alias)
			case 3, 4:
				err = local.declare(decl.Name, decl.External, decl.Kind == 3)
			}
			if err != nil {
				return err
			}
		}
		if d.Kind == 0x41 {
			return s.add(Type, componentShape{imports: local.imports, exports: local.exports})
		}
		return s.add(Type, local.exports)
	case 0x3f:
		if d.Dtor != nil {
			fn, err := lookup[coreSignature](s, CoreFunc, *d.Dtor)
			if err != nil {
				return err
			}
			if err := fn.check([]byte{abi.I32}, nil, "destructor", *d.Dtor); err != nil {
				return err
			}
		}
		return s.add(Type, &resourceLabel{owner: s})
	case 0x69, 0x68:
		resource, err := lookup[*resourceLabel](s, Type, d.Index)
		if err != nil {
			return err
		}
		return s.add(Type, types.Handle(types.Kind(d.Kind), resource))
	default:
		kind := types.Kind(d.Kind)
		named := kind == types.RecordKind || kind == types.VariantKind || kind == types.Enum || kind == types.FlagsKind
		if (named || kind == types.Tuple) && len(d.Fields) == 0 {
			return invalid("type", "%s type index %d requires at least one field", kind, len(s.indices[Type]))
		}
		fields, err := s.fields(d.Fields, named)
		if err != nil {
			return err
		}
		value := types.New(kind, fields...)
		if _, err := abi.Describe(value); err != nil {
			return invalid("layout", "%s type index %d: %v", kind, len(s.indices[Type]), err)
		}
		return s.add(Type, value)
	}
}

func (s *validationScope) declare(name string, typ External, importing bool) error {
	dst, seen, label := s.exports, s.exportNames, "export"
	if importing {
		dst, seen, label = s.imports, s.importNames, "import"
	}
	if err := checkExternName(label, name, typ.Sort, dst); err != nil {
		return err
	}
	key := canonicalName(name)
	if seen[key] {
		return invalid("duplicate", "duplicate %s declaration %q", label, name)
	}
	seen[key] = true
	info, err := s.external(typ, name)
	if err != nil {
		return err
	}
	dst[name] = symbol{typ.Sort, info}
	if importing || typ.Sort == Type {
		return s.add(typ.Sort, info)
	}
	return nil
}

func (s *validationScope) external(ext External, name string) (any, error) {
	switch ext.Sort {
	case Type:
		if ext.Bound == 1 {
			return &resourceLabel{name: name}, nil
		}
		return s.at(Type, ext.ID)
	case Func:
		return lookup[functionType](s, Type, ext.ID)
	case InstanceKind:
		return lookup[interfaceShape](s, Type, ext.ID)
	case ComponentKind:
		return lookup[componentShape](s, Type, ext.ID)
	case CoreModule:
		if _, err := s.at(CoreType, ext.ID); err != nil {
			return nil, err
		}
		return coreModule{}, nil
	case Value:
		return nil, &UnsupportedError{"component values"}
	default:
		return nil, invalid("type", "invalid external %s index %d", sortName(ext.Sort), ext.ID)
	}
}

func hasBorrow(t *types.Type, seen map[*types.Type]bool) bool {
	if t == nil || seen[t] {
		return false
	}
	if t.Kind == types.Borrow {
		return true
	}
	seen[t] = true
	for _, field := range t.Fields {
		if hasBorrow(field.Type, seen) {
			return true
		}
	}
	return false
}

func matches(got, want symbol) bool {
	return (newTypeMatch()).symbol(got, want)
}

type typeMatch struct {
	seen       map[[2]*types.Type]bool
	substitute map[*resourceLabel]*resourceLabel
}

type specialize struct {
	owner     *validationScope
	resources map[*resourceLabel]*resourceLabel
	values    map[*types.Type]*types.Type
}

func (m *typeMatch) instantiate(c componentShape) interfaceShape {
	s := specialize{owner: c.owner, resources: m.substitute, values: make(map[*types.Type]*types.Type)}
	return s.exports(c.exports)
}

func (s *specialize) resource(r *resourceLabel) *resourceLabel {
	if replacement := s.resources[r]; replacement != nil {
		return replacement
	}
	for owner := r.owner; owner != nil; owner = owner.parent {
		if owner == s.owner {
			copy := *r
			s.resources[r] = &copy
			return &copy
		}
	}
	return r
}

func (s *specialize) value(t *types.Type) *types.Type {
	if t == nil {
		return nil
	}
	if v := s.values[t]; v != nil {
		return v
	}
	if r, ok := t.Resource.(*resourceLabel); ok {
		v := types.Handle(t.Kind, s.resource(r))
		s.values[t] = v
		return v
	}
	if len(t.Fields) == 0 {
		return t
	}
	fields := make([]types.Field, len(t.Fields))
	v := &types.Type{Kind: t.Kind, Fields: fields}
	s.values[t] = v
	for i, p := range t.Fields {
		fields[i] = types.Field{Name: p.Name, Type: s.value(p.Type)}
	}
	return v
}

func (s *specialize) exports(shape interfaceShape) interfaceShape {
	result := make(interfaceShape, len(shape))
	for name, item := range shape {
		switch old := item.info.(type) {
		case *resourceLabel:
			item.info = s.resource(old)
		case *types.Type:
			item.info = s.value(old)
		case functionType:
			ft := types.Func{Result: s.value(old.typ.Result), Params: make([]types.Field, len(old.typ.Params))}
			for i, p := range old.typ.Params {
				ft.Params[i] = types.Field{Name: p.Name, Type: s.value(p.Type)}
			}
			item.info = functionType{typ: ft}
		case interfaceShape:
			item.info = s.exports(old)
		}
		result[name] = item
	}
	return result
}

func newTypeMatch() *typeMatch {
	return &typeMatch{seen: make(map[[2]*types.Type]bool), substitute: make(map[*resourceLabel]*resourceLabel)}
}

func (m *typeMatch) resource(actual, expected *resourceLabel) bool {
	if actual == expected {
		return true
	}
	if expected.owner != nil {
		return false
	}
	if existing := m.substitute[expected]; existing != nil {
		return existing == actual
	}
	m.substitute[expected] = actual
	return true
}

func (m *typeMatch) symbol(got, want symbol) bool {
	if got.sort != want.sort {
		return false
	}
	switch expected := want.info.(type) {
	case functionType:
		actual, ok := got.info.(functionType)
		if !ok || len(actual.typ.Params) != len(expected.typ.Params) {
			return false
		}
		for i, p := range expected.typ.Params {
			a := actual.typ.Params[i]
			if a.Name != p.Name || !m.value(a.Type, p.Type) {
				return false
			}
		}
		return m.value(actual.typ.Result, expected.typ.Result)
	case *types.Type:
		actual, ok := got.info.(*types.Type)
		return ok && m.value(actual, expected)
	case *resourceLabel:
		actual, ok := got.info.(*resourceLabel)
		return ok && m.resource(actual, expected)
	case interfaceShape:
		actual, ok := got.info.(interfaceShape)
		if !ok {
			return false
		}
		for _, n := range sortedNames(expected) {
			item := expected[n]
			member, exists := actual[n]
			if !exists || !m.symbol(member, item) {
				return false
			}
		}
		return true
	default:
		return true
	}
}

func (m *typeMatch) value(a, b *types.Type) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil || a.Kind != b.Kind || len(a.Fields) != len(b.Fields) {
		return false
	}
	if a.Kind == types.Own || a.Kind == types.Borrow {
		left, leftOK := a.Resource.(*resourceLabel)
		right, rightOK := b.Resource.(*resourceLabel)
		return leftOK && rightOK && m.resource(left, right)
	}
	key := [2]*types.Type{a, b}
	if m.seen[key] {
		return true
	}
	m.seen[key] = true
	for i, p := range a.Fields {
		q := b.Fields[i]
		if p.Name != q.Name || !m.value(p.Type, q.Type) {
			return false
		}
	}
	return true
}
