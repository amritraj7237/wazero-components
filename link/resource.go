package link

import (
	"context"
	"fmt"
	"sync"

	"github.com/amritraj7237/wazero-components/abi"
	b "github.com/amritraj7237/wazero-components/binary"
	"github.com/amritraj7237/wazero-components/types"
)

type resourceType struct {
	owner *scope
	drop  coreCall
}

type resourceState struct {
	typ   *resourceType
	rep   any
	drop  func(context.Context, any) error
	lends int
	gone  bool
	mu    sync.Mutex
}

// Resource represents an opaque owned or temporarily borrowed value.
type Resource struct {
	state  *resourceState
	moved  bool
	borrow bool
}

func NewResource(value any, drop func(context.Context, any) error) *Resource {
	return &Resource{state: &resourceState{rep: value, drop: drop}}
}

// Value returns the representation of a live resource made by the Go host.
func (r *Resource) Value() (any, error) {
	if r == nil || r.state == nil {
		return nil, fmt.Errorf("invalid resource")
	}
	q := r.state
	q.mu.Lock()
	defer q.mu.Unlock()
	if r.moved || q.gone {
		return nil, fmt.Errorf("resource handle is no longer live")
	}
	if q.typ != nil && q.typ.owner != nil {
		return nil, fmt.Errorf("guest resource representation is opaque")
	}
	return q.rep, nil
}

func (r *Resource) Close(ctx context.Context) error {
	if r == nil || r.state == nil {
		return fmt.Errorf("invalid resource")
	}
	q := r.state
	q.mu.Lock()
	if r.borrow || r.moved || q.gone || q.lends != 0 {
		q.mu.Unlock()
		return fmt.Errorf("resource cannot be closed in its current state")
	}
	q.gone = true
	q.mu.Unlock()
	return q.destroy(ctx, true)
}

func (q *resourceState) destroy(ctx context.Context, host bool) error {
	if q.drop != nil {
		return q.drop(ctx, q.rep)
	}
	if q.typ != nil && q.typ.drop != nil {
		engine := q.typ.owner.engine
		active, _ := ctx.Value(activeKey{}).(*Instance)
		if host && (active == nil || active.engine != engine) {
			engine.lock.Lock()
			defer engine.lock.Unlock()
		}
		_, err := q.typ.drop(ctx, []uint64{uint64(q.rep.(uint32))})
		return err
	}
	return nil
}

type handle struct {
	state  *resourceState
	borrow bool
	lends  int
}

type handles struct {
	next  uint32
	items map[uint32]*handle
	free  []uint32
}

func (h *handles) add(v *handle) (uint32, error) {
	if len(h.free) > 0 {
		i := h.free[len(h.free)-1]
		h.free = h.free[:len(h.free)-1]
		h.items[i] = v
		return i, nil
	}
	if h.next >= 0x7ffffffe {
		return 0, fmt.Errorf("resource table index limit reached")
	}
	h.next++
	h.items[h.next] = v
	return h.next, nil
}

func (h *handles) remove(id uint32) {
	delete(h.items, id)
	h.free = append(h.free, id)
}

type transfers struct {
	scope   *scope
	cleanup []func()
}

func (a *transfers) close() {
	for i := len(a.cleanup) - 1; i >= 0; i-- {
		a.cleanup[i]()
	}
}

func (a *transfers) Lower(typ *types.Type, value any) (uint32, error) {
	rt, ok := typ.Resource.(*resourceType)
	r, resource := value.(*Resource)
	if !ok || !resource || r == nil || r.state == nil {
		return 0, fmt.Errorf("expected a resource value")
	}
	q := r.state
	q.mu.Lock()
	defer q.mu.Unlock()
	if r.moved || q.gone || (q.typ != nil && q.typ != rt) {
		return 0, fmt.Errorf("resource is stale or has the wrong nominal type")
	}
	if q.typ == nil && rt.owner != nil {
		return 0, fmt.Errorf("a host resource cannot implement a guest-owned resource")
	}
	q.typ = rt
	if typ.Kind == types.Borrow && rt.owner == a.scope {
		return q.rep.(uint32), nil
	}
	if typ.Kind == types.Own && (r.borrow || q.lends != 0) {
		return 0, fmt.Errorf("cannot transfer a borrowed resource")
	}
	h := &a.scope.handles
	item := &handle{state: q, borrow: typ.Kind == types.Borrow}
	id, err := h.add(item)
	if err != nil {
		return 0, err
	}
	if typ.Kind == types.Own {
		r.moved = true
	} else {
		q.lends++
		a.cleanup = append(a.cleanup, func() {
			q.mu.Lock()
			defer q.mu.Unlock()
			if h.items[id] == item {
				h.remove(id)
				q.lends--
			}
		})
	}
	return id, nil
}

func (a *transfers) Lift(typ *types.Type, id uint32) (any, error) {
	rt, ok := typ.Resource.(*resourceType)
	if !ok {
		return nil, fmt.Errorf("invalid resource type")
	}
	h := &a.scope.handles
	entry, ok := h.items[id]
	if !ok || entry.state.typ != rt {
		return nil, fmt.Errorf("invalid resource handle %d", id)
	}
	q := entry.state
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.gone {
		return nil, fmt.Errorf("invalid resource handle %d", id)
	}
	result := &Resource{state: q, borrow: typ.Kind == types.Borrow}
	if !result.borrow {
		if entry.borrow || q.lends != 0 {
			return nil, fmt.Errorf("cannot lift a borrowed resource as owned")
		}
		h.remove(id)
	} else {
		q.lends++
		entry.lends++
		a.cleanup = append(a.cleanup, func() {
			q.mu.Lock()
			defer q.mu.Unlock()
			result.moved = true
			entry.lends--
			q.lends--
		})
	}
	return result, nil
}

func (s *scope) resourceBuiltin(ctx context.Context, c b.Canon) error {
	rt, err := get[*resourceType](s, b.Type, c.Target)
	if err != nil {
		return err
	}
	if (c.Opcode == 2 || c.Opcode == 4) && rt.owner != s {
		return fmt.Errorf("resource.new and resource.rep require a local resource")
	}
	params, results := []byte{abi.I32}, []byte{abi.I32}
	if c.Opcode == 3 {
		results = nil
	}
	h := &s.handles
	return s.register(ctx, params, results, func(ctx context.Context, args []uint64) ([]uint64, error) {
		if s.disabled && c.Opcode != 4 {
			return nil, fmt.Errorf("resource operation during realloc or post-return")
		}
		id := uint32(args[0])
		if c.Opcode == 2 {
			handleID, err := h.add(&handle{state: &resourceState{typ: rt, rep: id}})
			return []uint64{uint64(handleID)}, err
		}
		v, ok := h.items[id]
		if !ok || v.state.typ != rt {
			return nil, fmt.Errorf("invalid resource handle %d", id)
		}
		q := v.state
		q.mu.Lock()
		if c.Opcode == 4 {
			rep := q.rep.(uint32)
			q.mu.Unlock()
			return []uint64{uint64(rep)}, nil
		}
		if v.lends != 0 || (!v.borrow && q.lends != 0) {
			q.mu.Unlock()
			return nil, fmt.Errorf("cannot drop a resource while it is lent")
		}
		h.remove(id)
		if v.borrow {
			q.lends--
			q.mu.Unlock()
			return nil, nil
		}
		q.gone = true
		q.mu.Unlock()
		return nil, q.destroy(ctx, false)
	})
}
