// Package link instantiates decoded components on top of wazero.
package link

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"

	b "github.com/amritraj7237/wazero-components/binary"
	"github.com/tetratelabs/wazero"
)

// Func is a typed component function supplied by a Go host.
type Func func(context.Context, []any) (any, error)

// Imports addresses interface members as "interface#member".
type Imports map[string]Func

type componentFunc struct {
	typ  *funcType
	call Func
}

type definition struct {
	component *b.Component
	outer     *scope
}

type engine struct {
	runtime wazero.Runtime
	imports Imports
	next    int
	budget  int
	lock    sync.Mutex
	closed  bool
}

func (e *engine) name() string {
	e.next++
	return "component-core-" + strconv.Itoa(e.next)
}

type scope struct {
	engine   *engine
	outer    *scope
	index    map[uint16][]any
	handles  handles
	disabled bool
	entered  bool
}

func newScope(e *engine, outer *scope) *scope {
	return &scope{engine: e, outer: outer, index: make(map[uint16][]any), handles: handles{items: make(map[uint32]*handle)}}
}

func (s *scope) add(sort uint16, value any) {
	s.index[sort] = append(s.index[sort], value)
}

func (s *scope) value(sort uint16, id uint32) (any, error) {
	items := s.index[sort]
	if uint64(id) >= uint64(len(items)) {
		return nil, fmt.Errorf("sort 0x%x index %d out of bounds (%d entries)", sort, id, len(items))
	}
	return items[id], nil
}

func get[T any](s *scope, sort uint16, id uint32) (T, error) {
	value, err := s.value(sort, id)
	item, ok := value.(T)
	if err != nil {
		return item, err
	}
	if !ok {
		return item, fmt.Errorf("sort 0x%x index %d is %T, expected %T", sort, id, value, item)
	}
	return item, nil
}

// Instance is a running component. Top-level calls share one execution lock.
type Instance struct {
	engine      *engine
	exports     exports
	closed      bool
	ownsRuntime bool
}

type activeKey struct{}

func Instantiate(ctx context.Context, c *b.Component, imports Imports) (*Instance, error) {
	e := newEngine(ctx)
	values, err := e.start(ctx, c, imports, nil)
	if err != nil {
		_ = e.runtime.Close(context.WithoutCancel(ctx))
		return nil, err
	}
	return &Instance{engine: e, exports: values, ownsRuntime: true}, nil
}

func newEngine(ctx context.Context) *engine {
	// The interpreter correctly resolves imported core start functions in
	// wazero v1.9. These are emitted by the TinyGo component fixup module.
	config := wazero.NewRuntimeConfigInterpreter().WithCloseOnContextDone(true).WithMemoryLimitPages(4096)
	return &engine{runtime: wazero.NewRuntimeWithConfig(ctx, config)}
}

func (e *engine) start(ctx context.Context, c *b.Component, imports Imports, registered map[string]entry) (exports, error) {
	e.imports, e.budget = imports, 1<<16
	defer func() { e.imports = nil }()
	return e.instantiate(ctx, definition{component: c}, registered, 0)
}

func (e *engine) active(ctx context.Context) bool {
	active, _ := ctx.Value(activeKey{}).(*Instance)
	return active != nil && active.engine == e
}

func (i *Instance) Call(ctx context.Context, name string, args ...any) (any, error) {
	if i.engine.active(ctx) {
		return nil, fmt.Errorf("cannot re-enter this instance from a host callback")
	}
	i.engine.lock.Lock()
	defer i.engine.lock.Unlock()
	if i.closed || i.engine.closed {
		return nil, fmt.Errorf("component instance is closed")
	}
	e := i.exports
	path := strings.Split(name, "#")
	for _, segment := range path[:len(path)-1] {
		entry, err := e.get(segment, b.InstanceKind)
		if err != nil {
			return nil, err
		}
		e = entry.value.(exports)
	}
	entry, err := e.get(path[len(path)-1], b.Func)
	if err != nil {
		return nil, err
	}
	return entry.value.(componentFunc).call(context.WithValue(ctx, activeKey{}, i), args)
}

func (i *Instance) Close(ctx context.Context) error {
	if i.engine.active(ctx) {
		return fmt.Errorf("cannot close an instance from its host callback")
	}
	i.engine.lock.Lock()
	defer i.engine.lock.Unlock()
	i.closed = true
	if !i.ownsRuntime {
		return nil
	}
	i.engine.closed = true
	return i.engine.runtime.Close(ctx)
}

func (e *engine) instantiate(ctx context.Context, d definition, inputs map[string]entry, depth int) (exports, error) {
	if depth > 64 || e.budget <= 0 {
		return exports{}, fmt.Errorf("component instantiation complexity limit exceeded")
	}
	s := newScope(e, d.outer)
	output := exports{fields: make(map[string]entry)}
	for _, section := range d.component.Sections {
		e.budget--
		if e.budget < 0 {
			return exports{}, fmt.Errorf("component instantiation complexity limit exceeded")
		}
		if err := ctx.Err(); err != nil {
			return exports{}, err
		}
		err := s.apply(ctx, section, inputs, &output, depth)
		if err != nil {
			return exports{}, fmt.Errorf("%s section at 0x%x: %w", section.Name, section.Offset, err)
		}
	}
	return output, nil
}

func (s *scope) apply(ctx context.Context, section b.Section, inputs map[string]entry, output *exports, depth int) error {
	switch section.ID {
	case 1:
		s.add(b.CoreModule, section.Data)
	case 2, 5:
		for _, instance := range section.Data.([]b.Instance) {
			sort := b.CoreInstance
			var values exports
			var err error
			if section.ID == 2 {
				values, err = s.instantiateCore(ctx, instance)
			} else {
				sort = b.InstanceKind
				values, err = s.instantiateChild(ctx, instance, depth)
			}
			if err != nil {
				return err
			}
			s.add(sort, values)
		}
	case 3:
		for _, typ := range section.Data.([]byte) {
			s.add(b.CoreType, typ)
		}
	case 4:
		s.add(b.ComponentKind, definition{component: section.Data.(*b.Component), outer: s})
	case 6:
		for _, alias := range section.Data.([]b.Alias) {
			if err := s.applyAlias(alias); err != nil {
				return err
			}
		}
	case 7:
		for _, def := range section.Data.([]b.Definition) {
			value, err := s.resolveType(def)
			if err != nil {
				return err
			}
			s.add(b.Type, value)
		}
	case 8:
		for _, c := range section.Data.([]b.Canon) {
			if err := s.canonical(ctx, c); err != nil {
				return err
			}
		}
	case 9:
		start := section.Data.(b.Start)
		if len(start.Args) > 0 || start.Results != 0 {
			return fmt.Errorf("component start values are unsupported")
		}
		f, err := get[componentFunc](s, b.Func, start.Func)
		if err != nil {
			return err
		}
		_, err = f.call(ctx, nil)
		return err
	case 10:
		for _, binding := range section.Data.([]b.Binding) {
			var value any
			item, ok := inputs[binding.Name]
			if inputs == nil || depth == 0 && !ok {
				lookup, err := s.hostValue(binding.Name, *binding.Type)
				if err != nil {
					return err
				}
				value = lookup
			} else {
				if !ok || item.sort != binding.Sort {
					return fmt.Errorf("missing component import %q", binding.Name)
				}
				if err := s.checkInput(*binding.Type, item.value); err != nil {
					return fmt.Errorf("import %q: %w", binding.Name, err)
				}
				value = item.value
			}
			s.add(binding.Sort, value)
		}
	case 11:
		bindings := section.Data.([]b.Binding)
		for _, binding := range bindings {
			if _, ok := output.fields[binding.Name]; ok {
				return fmt.Errorf("duplicate component export %q", binding.Name)
			}
			value, err := s.value(binding.Sort, binding.ID)
			if err != nil {
				return err
			}
			if binding.Type != nil {
				if binding.Type.Sort != binding.Sort {
					return fmt.Errorf("export %q type annotation has the wrong sort", binding.Name)
				}
				if err := s.checkInput(*binding.Type, value); err != nil {
					return fmt.Errorf("export %q: %w", binding.Name, err)
				}
			}
			output.fields[binding.Name] = entry{binding.Sort, value}
			s.add(binding.Sort, value)
		}
	}
	return nil
}

func (s *scope) checkInput(t b.External, value any) error {
	switch t.Sort {
	case b.Func:
		actual, ok := value.(componentFunc)
		if !ok {
			return fmt.Errorf("expected component function")
		}
		expected, err := get[*funcType](s, b.Type, t.ID)
		if err != nil {
			return err
		}
		if !equalFunc(actual.typ, expected) {
			return fmt.Errorf("component function type mismatch")
		}
	case b.InstanceKind:
		actual, ok := value.(exports)
		if !ok {
			return fmt.Errorf("expected component instance")
		}
		expected, err := get[shapeType](s, b.Type, t.ID)
		if err != nil {
			return err
		}
		return s.checkInterface(expected, actual)
	case b.Type:
		if t.Bound == 1 {
			if _, ok := value.(*resourceType); !ok {
				return fmt.Errorf("resource type required")
			}
		} else {
			expected, err := s.value(b.Type, t.ID)
			if err != nil {
				return err
			}
			if !equivalentType(expected, value) {
				return fmt.Errorf("component type mismatch at index %d", t.ID)
			}
		}
	}
	return nil
}

func (s *scope) checkInterface(expected shapeType, actual exports) error {
	if expected.node.Kind != 0x42 {
		return fmt.Errorf("expected an interface type")
	}
	local := newScope(s.engine, expected.outer)
	for _, d := range expected.node.Decls {
		switch d.Kind {
		case 0:
			local.add(b.CoreType, nil)
		case 1:
			t, err := local.resolveType(*d.Type)
			if err != nil {
				return err
			}
			local.add(b.Type, t)
		case 2:
			if err := local.applyAlias(d.Alias); err != nil {
				return err
			}
		case 4:
			member, err := actual.get(d.Name, d.External.Sort)
			if err != nil {
				return err
			}
			if err := local.checkInput(d.External, member.value); err != nil {
				return fmt.Errorf("%q: %w", d.Name, err)
			}
			if d.External.Sort == b.Type {
				local.add(b.Type, member.value)
			}
		}
	}
	return nil
}

func (s *scope) applyAlias(a b.Alias) error {
	switch a.Source {
	case 0, 1:
		sort := b.InstanceKind
		if a.Source == 1 {
			sort = b.CoreInstance
		}
		e, err := get[exports](s, sort, a.Scope)
		if err != nil {
			return err
		}
		value, err := e.get(a.Name, a.Sort)
		if err != nil {
			return err
		}
		s.add(a.Sort, value.value)
	case 2:
		if a.Sort != b.CoreModule && a.Sort != b.CoreType && a.Sort != b.Type && a.Sort != b.ComponentKind {
			return fmt.Errorf("unsupported outer alias sort 0x%x", a.Sort)
		}
		target := s
		for i := uint32(0); i < a.Scope && target != nil; i++ {
			target = target.outer
		}
		if target == nil {
			return fmt.Errorf("outer alias scope %d is missing", a.Scope)
		}
		value, err := target.value(a.Sort, a.ID)
		if err != nil {
			return err
		}
		s.add(a.Sort, value)
	}
	return nil
}

func (s *scope) inline(bindings []b.Binding) (exports, error) {
	e := exports{fields: make(map[string]entry)}
	for _, bind := range bindings {
		if _, exists := e.fields[bind.Name]; exists {
			return exports{}, fmt.Errorf("duplicate binding %q", bind.Name)
		}
		v, err := s.value(bind.Sort, bind.ID)
		if err != nil {
			return exports{}, err
		}
		e.fields[bind.Name] = entry{bind.Sort, v}
	}
	return e, nil
}

func (s *scope) instantiateChild(ctx context.Context, inst b.Instance, depth int) (exports, error) {
	if inst.Inline {
		return s.inline(inst.Bindings)
	}
	child, err := get[definition](s, b.ComponentKind, inst.Target)
	if err != nil {
		return exports{}, err
	}
	args, err := s.inline(inst.Bindings)
	if err != nil {
		return exports{}, err
	}
	return s.engine.instantiate(ctx, child, args.fields, depth+1)
}

func (s *scope) hostValue(name string, t b.External) (any, error) {
	value, err := s.externalType(t)
	if err != nil {
		return nil, fmt.Errorf("import %q: %w", name, err)
	}
	switch t.Sort {
	case b.Func:
		f := s.engine.imports[name]
		if f == nil {
			return nil, fmt.Errorf("missing host function %q", name)
		}
		ft, ok := value.(*funcType)
		if !ok {
			return nil, fmt.Errorf("import %q has a non-function type", name)
		}
		return componentFunc{typ: ft, call: f}, nil
	case b.InstanceKind:
		shape, ok := value.(shapeType)
		if !ok || shape.node.Kind != 0x42 {
			return nil, fmt.Errorf("expected instance type for import %q", name)
		}
		return s.hostInterface(name, shape)
	case b.Type:
		return value, nil
	default:
		return nil, fmt.Errorf("no host implementation for import %q", name)
	}
}

func (s *scope) hostInterface(prefix string, shape shapeType) (exports, error) {
	local := newScope(s.engine, shape.outer)
	values := exports{fields: make(map[string]entry)}
	for _, d := range shape.node.Decls {
		switch d.Kind {
		case 0:
			local.add(b.CoreType, nil)
		case 1:
			v, err := local.resolveType(*d.Type)
			if err != nil {
				return exports{}, err
			}
			local.add(b.Type, v)
		case 2:
			if err := local.applyAlias(d.Alias); err != nil {
				return exports{}, err
			}
		case 4:
			if _, ok := values.fields[d.Name]; ok {
				return exports{}, fmt.Errorf("duplicate interface export %q", d.Name)
			}
			v, err := local.hostValue(prefix+"#"+d.Name, d.External)
			if err != nil {
				return exports{}, err
			}
			values.fields[d.Name] = entry{d.External.Sort, v}
			if d.External.Sort == b.Type {
				local.add(b.Type, v)
			}
		default:
			return exports{}, fmt.Errorf("unsupported imported interface declaration %d", d.Kind)
		}
	}
	return values, nil
}
