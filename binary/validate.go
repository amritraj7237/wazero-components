package binary

import (
	"context"
	"fmt"
	"slices"

	"github.com/tetratelabs/wazero"
)

// ValidationError identifies a rejected rule in the supported component profile.
type ValidationError struct {
	Rule   string
	Detail string
}

func (e *ValidationError) Error() string { return e.Detail }

func invalid(rule, detail string, args ...any) error {
	return &ValidationError{Rule: rule, Detail: fmt.Sprintf(detail, args...)}
}

// UnsupportedError identifies a feature outside the validator's profile.
type UnsupportedError struct{ Feature string }

func (e *UnsupportedError) Error() string { return "unsupported component feature: " + e.Feature }

type symbol struct {
	sort uint16
	info any
}

type interfaceShape map[string]symbol

type componentShape struct {
	imports, exports interfaceShape
	owner            *validationScope
}

type validator struct {
	ctx       context.Context
	runtime   wazero.Runtime
	remaining int
}

type validationScope struct {
	v                        *validator
	parent                   *validationScope
	indices                  map[uint16][]any
	imports, exports         interfaceShape
	importNames, exportNames map[string]bool
}

// Validate checks a decoded synchronous component without running guest code.
func Validate(c *Component) error {
	ctx := context.Background()
	r := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfigInterpreter())
	defer r.Close(ctx)
	v := &validator{ctx: ctx, runtime: r, remaining: 1 << 18}
	_, err := v.component(c, nil, 0)
	return err
}

func newValidationScope(v *validator, parent *validationScope) *validationScope {
	return &validationScope{
		v: v, parent: parent, indices: make(map[uint16][]any),
		imports: make(interfaceShape), exports: make(interfaceShape),
		importNames: make(map[string]bool), exportNames: make(map[string]bool),
	}
}

func (s *validationScope) add(sort uint16, info any) error {
	s.v.remaining--
	if s.v.remaining < 0 {
		return invalid("limit", "component exceeds the static definition limit")
	}
	s.indices[sort] = append(s.indices[sort], info)
	return nil
}

func (s *validationScope) at(sort uint16, index uint32) (any, error) {
	entries := s.indices[sort]
	if uint64(index) >= uint64(len(entries)) {
		return nil, invalid("index", "%s index %d out of bounds (%d entries)", sortName(sort), index, len(entries))
	}
	return entries[index], nil
}

func lookup[T any](s *validationScope, sort uint16, index uint32) (T, error) {
	info, err := s.at(sort, index)
	value, ok := info.(T)
	if err == nil && !ok {
		err = invalid("type", "%s index %d refers to %T, expected %T", sortName(sort), index, info, value)
	}
	return value, err
}

var sortNames = map[uint16]string{
	CoreFunc: "core func", CoreTable: "core table", CoreMemory: "core memory", CoreGlobal: "core global",
	CoreTag: "core tag", CoreType: "core type", CoreModule: "core module", CoreInstance: "core instance",
	Func: "function", Value: "value", Type: "type", ComponentKind: "component", InstanceKind: "instance",
}

func sortName(sort uint16) string {
	if result := sortNames[sort]; result != "" {
		return result
	}
	return fmt.Sprintf("sort 0x%x", sort)
}

func (v *validator) component(c *Component, parent *validationScope, depth int) (componentShape, error) {
	if c == nil || depth > 64 {
		return componentShape{}, invalid("limit", "invalid component nesting at depth %d", depth)
	}
	s := newValidationScope(v, parent)
	hadStart := false
	for _, section := range c.Sections {
		if section.ID == 9 && hadStart {
			return componentShape{}, invalid("start", "duplicate component start section")
		}
		hadStart = hadStart || section.ID == 9
		if err := s.section(section, depth); err != nil {
			return componentShape{}, fmt.Errorf("%s section at 0x%x: %w", section.Name, section.Offset, err)
		}
	}
	return componentShape{imports: s.imports, exports: s.exports, owner: s}, nil
}

func (s *validationScope) section(section Section, depth int) error {
	switch section.ID {
	case 0:
		return nil
	case 1:
		if code, ok := section.Data.([]byte); ok {
			info, err := s.v.core(code)
			if err != nil {
				return err
			}
			return s.add(CoreModule, info)
		}
	case 2, 5:
		if nodes, ok := section.Data.([]Instance); ok {
			for _, node := range nodes {
				if err := s.instance(node, section.ID == 2); err != nil {
					return err
				}
			}
			return nil
		}
	case 3:
		if nodes, ok := section.Data.([]byte); ok {
			for _, node := range nodes {
				if err := s.add(CoreType, node); err != nil {
					return err
				}
			}
			return nil
		}
	case 4:
		if nested, ok := section.Data.(*Component); ok {
			t, err := s.v.component(nested, s, depth+1)
			if err != nil {
				return err
			}
			return s.add(ComponentKind, t)
		}
	case 6:
		if nodes, ok := section.Data.([]Alias); ok {
			for _, node := range nodes {
				if err := s.alias(node); err != nil {
					return err
				}
			}
			return nil
		}
	case 7:
		if nodes, ok := section.Data.([]Definition); ok {
			for _, node := range nodes {
				if err := s.define(node, depth); err != nil {
					return err
				}
			}
			return nil
		}
	case 8:
		if nodes, ok := section.Data.([]Canon); ok {
			for _, node := range nodes {
				if err := s.canon(node); err != nil {
					return err
				}
			}
			return nil
		}
	case 9:
		if node, ok := section.Data.(Start); ok {
			ft, err := lookup[functionType](s, Func, node.Func)
			if err != nil {
				return err
			}
			if len(node.Args) != 0 || node.Results != 0 {
				return &UnsupportedError{"component start values"}
			}
			if len(ft.typ.Params) != 0 || ft.typ.Result != nil {
				return invalid("start", "start function index %d must have no parameters or results", node.Func)
			}
			return nil
		}
	case 10, 11:
		if nodes, ok := section.Data.([]Binding); ok {
			for _, node := range nodes {
				if err := s.boundary(node, section.ID == 10); err != nil {
					return err
				}
			}
			return nil
		}
	case 12:
		return &UnsupportedError{"component values"}
	}
	return invalid("section", "invalid section %d representation", section.ID)
}

func (s *validationScope) boundary(b Binding, importing bool) error {
	target, seen, label := s.exports, s.exportNames, "export"
	if importing {
		target, seen, label = s.imports, s.importNames, "import"
	}
	if err := checkExternName(label, b.Name, b.Sort, target); err != nil {
		return err
	}
	key := canonicalName(b.Name)
	if seen[key] {
		return invalid("duplicate", "duplicate %s name %q at index %d", label, b.Name, b.ID)
	}
	seen[key] = true
	var value any
	var err error
	if importing {
		if b.Type == nil {
			return invalid("type", "import %q has no type", b.Name)
		}
		value, err = s.external(*b.Type, b.Name)
	} else {
		value, err = s.at(b.Sort, b.ID)
		if err == nil && b.Type != nil {
			expected, e := s.external(*b.Type, b.Name)
			if e != nil {
				return e
			}
			if b.Type.Sort != b.Sort || !matches(symbol{b.Sort, value}, symbol{b.Type.Sort, expected}) {
				return invalid("type-match", "export %q %s index %d does not match its declared type", b.Name, sortName(b.Sort), b.ID)
			}
		}
	}
	if err != nil {
		return err
	}
	target[b.Name] = symbol{b.Sort, value}
	return s.add(b.Sort, value)
}

func (s *validationScope) alias(a Alias) error {
	if a.Source == 2 {
		if !slices.Contains([]uint16{CoreModule, CoreType, Type, ComponentKind}, a.Sort) {
			return invalid("alias", "outer alias cannot use %s index %d", sortName(a.Sort), a.ID)
		}
		scope := s
		for range a.Scope {
			scope = scope.parent
			if scope == nil {
				return invalid("alias", "outer alias scope index %d is out of bounds", a.Scope)
			}
		}
		value, err := scope.at(a.Sort, a.ID)
		if err != nil {
			return err
		}
		return s.add(a.Sort, value)
	}
	sort := InstanceKind
	if a.Source == 1 {
		sort = CoreInstance
	}
	shape, err := lookup[interfaceShape](s, sort, a.Scope)
	if err != nil {
		return err
	}
	member, ok := shape[a.Name]
	if !ok || member.sort != a.Sort {
		return invalid("alias", "instance index %d has no %s export %q", a.Scope, sortName(a.Sort), a.Name)
	}
	return s.add(a.Sort, member.info)
}

func (s *validationScope) instance(node Instance, core bool) error {
	sort := InstanceKind
	if core {
		sort = CoreInstance
	}
	args := make(interfaceShape)
	for _, b := range node.Bindings {
		if _, exists := args[b.Name]; exists {
			return invalid("duplicate", "duplicate instance binding name %q at index %d", b.Name, b.ID)
		}
		value, err := s.at(b.Sort, b.ID)
		if err != nil {
			return err
		}
		if node.Inline && !core {
			if err := checkExternName("export", b.Name, b.Sort, args); err != nil {
				return err
			}
		}
		args[b.Name] = symbol{b.Sort, value}
	}
	if node.Inline {
		return s.add(sort, args)
	}
	if core {
		m, err := lookup[coreModule](s, CoreModule, node.Target)
		if err != nil {
			return err
		}
		if err := m.match(args, node.Target); err != nil {
			return err
		}
		return s.add(sort, m.exports)
	}
	c, err := lookup[componentShape](s, ComponentKind, node.Target)
	if err != nil {
		return err
	}
	match := newTypeMatch()
	for _, name := range sortedNames(c.imports) {
		want := c.imports[name]
		actual, ok := args[name]
		if !ok || !match.symbol(actual, want) {
			return invalid("type-match", "component index %d argument %q does not match %s import", node.Target, name, sortName(want.sort))
		}
	}
	return s.add(sort, match.instantiate(c))
}
