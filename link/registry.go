package link

import (
	"context"
	"fmt"
	"strconv"

	b "github.com/amritraj7237/wazero-components/binary"
)

// Linker lets components import the exports of previously registered instances.
// It owns their shared runtime and closes all linked modules together.
type Linker struct {
	engine     *engine
	registered map[string]entry
}

func NewLinker(ctx context.Context) *Linker {
	return &Linker{engine: newEngine(ctx), registered: make(map[string]entry)}
}

// Register publishes an instance's exports under its component import name.
func (l *Linker) Register(ctx context.Context, name string, instance *Instance) error {
	if name == "" || instance == nil || instance.engine != l.engine {
		return fmt.Errorf("registration requires a name and an instance from the same linker")
	}
	if l.engine.active(ctx) {
		return fmt.Errorf("cannot register from a callback in the same linker")
	}
	l.engine.lock.Lock()
	defer l.engine.lock.Unlock()
	if l.engine.closed || instance.closed {
		return fmt.Errorf("cannot register a closed instance")
	}
	l.registered[name] = entry{sort: b.InstanceKind, value: instance.exports}
	return nil
}

// Instantiate resolves registered instances before using the supplied Go imports.
func (l *Linker) Instantiate(ctx context.Context, component *b.Component, imports Imports) (*Instance, error) {
	e := l.engine
	if e.active(ctx) {
		return nil, fmt.Errorf("cannot instantiate from a callback in the same linker")
	}
	e.lock.Lock()
	defer e.lock.Unlock()
	if e.closed {
		return nil, fmt.Errorf("component linker is closed")
	}
	first := e.next + 1
	values, err := e.start(ctx, component, imports, l.registered)
	if err != nil {
		for id := e.next; id >= first; id-- {
			if module := e.runtime.Module("component-core-" + strconv.Itoa(id)); module != nil {
				_ = module.Close(context.WithoutCancel(ctx))
			}
		}
		return nil, err
	}
	return &Instance{engine: e, exports: values}, nil
}

func (l *Linker) Close(ctx context.Context) error {
	if l.engine.active(ctx) {
		return fmt.Errorf("cannot close a linker from its callback")
	}
	l.engine.lock.Lock()
	defer l.engine.lock.Unlock()
	l.engine.closed = true
	return l.engine.runtime.Close(ctx)
}
