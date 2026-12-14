package binary

import (
	"bytes"
	"fmt"
)

var componentHeader = []byte{0, 'a', 's', 'm', 0x0d, 0, 1, 0}
var moduleHeader = []byte{0, 'a', 's', 'm', 1, 0, 0, 0}

const (
	CoreFunc      uint16 = 0x100
	CoreTable     uint16 = 0x101
	CoreMemory    uint16 = 0x102
	CoreGlobal    uint16 = 0x103
	CoreTag       uint16 = 0x104
	CoreType      uint16 = 0x110
	CoreModule    uint16 = 0x111
	CoreInstance  uint16 = 0x112
	Func          uint16 = 1
	Value         uint16 = 2
	Type          uint16 = 3
	ComponentKind uint16 = 4
	InstanceKind  uint16 = 5
)

var sectionNames = [...]string{
	"custom", "core-module", "core-instance", "core-type", "component",
	"instance", "alias", "type", "canon", "start", "import", "export", "value",
}

// Component keeps definitions in binary order, including repeated sections.
type Component struct {
	Sections []Section
}

type Section struct {
	ID     byte
	Offset int
	Size   int
	Name   string
	Data   any
}

type Index struct {
	Sort uint16
	ID   uint32
}

type External struct {
	Index
	Bound byte
	Value ValType
}

type Binding struct {
	Name string
	Index
	Type *External
}

type Instance struct {
	Inline   bool
	Target   uint32
	Bindings []Binding
}

type Alias struct {
	Sort   uint16
	Source byte
	Scope  uint32
	ID     uint32
	Name   string
}

type Canon struct {
	Opcode byte
	Target uint32
	Type   uint32
	Opts   []Option
}

type Option struct {
	Kind  byte
	Index uint32
}

type Start struct {
	Func    uint32
	Args    []uint32
	Results uint32
}

// Decode parses component framing and synchronous definitions. It copies data
// that is retained past the call.
func Decode(data []byte) (*Component, error) {
	return decode(data, 0)
}

func decode(data []byte, depth int) (*Component, error) {
	if depth > 64 {
		return nil, fmt.Errorf("component nesting exceeds 64 levels")
	}
	r := &Reader{Data: data}
	if !bytes.Equal(r.Take(8), componentHeader) {
		return nil, fmt.Errorf("expected WebAssembly component header (version 0x0d, layer 1)")
	}
	c := &Component{}
	for r.Pos < len(data) && r.Err == nil {
		if len(c.Sections) >= maxEntries {
			return nil, fmt.Errorf("too many component sections")
		}
		offset := r.Pos
		id := r.Byte()
		payload := r.Take(r.U32())
		if r.Err != nil {
			break
		}
		if int(id) >= len(sectionNames) {
			return nil, fmt.Errorf("offset 0x%x: unsupported component section %d", offset, id)
		}
		p := &Reader{Data: payload}
		s := Section{ID: id, Offset: offset, Size: len(payload), Name: sectionNames[id]}
		switch id {
		case 0:
			s.Data = p.Name()
			p.Pos = len(payload)
		case 1:
			readModuleFraming(p)
			s.Data = bytes.Clone(payload)
		case 2, 5:
			s.Data = readVector(p, func(r *Reader) Instance { return readInstance(r, id == 2) })
		case 3:
			s.Data = readVector(p, readCoreType)
		case 4:
			child, err := decode(payload, depth+1)
			if err != nil {
				return nil, fmt.Errorf("nested component at 0x%x: %w", offset, err)
			}
			s.Data = child
			p.Pos = len(payload)
		case 6:
			s.Data = readVector(p, readAlias)
		case 7:
			s.Data = readVector(p, func(r *Reader) Definition { return readType(r, 0) })
		case 8:
			s.Data = readVector(p, readCanon)
		case 9:
			s.Data = Start{Func: p.U32(), Args: readVector(p, (*Reader).U32), Results: p.U32()}
		case 10:
			s.Data = readVector(p, func(r *Reader) Binding {
				name := readName(r)
				t := readExternal(r)
				return Binding{Name: name, Index: t.Index, Type: &t}
			})
		case 11:
			s.Data = readVector(p, func(r *Reader) Binding {
				b := readBinding(r, false, true)
				switch r.Byte() {
				case 0:
				case 1:
					t := readExternal(r)
					b.Type = &t
				default:
					r.Fail("invalid export type annotation")
				}
				return b
			})
		case 12:
			p.Fail("component value definitions are outside the synchronous profile")
		}
		if err := p.Done(); err != nil {
			return nil, fmt.Errorf("%s section at 0x%x: %w", s.Name, offset, err)
		}
		c.Sections = append(c.Sections, s)
	}
	return c, r.Err
}

func readName(r *Reader) string {
	switch kind := r.Byte(); kind {
	case 0, 1: // 1 was the interface-name tag in version 0x0d.
		return r.Name()
	default:
		r.Fail("unsupported external name tag 0x%02x", kind)
		return ""
	}
}

func readSort(r *Reader, core bool) uint16 {
	kind := r.Byte()
	if !core && kind == 0 {
		kind, core = r.Byte(), true
	}
	if core {
		switch kind {
		case 0, 1, 2, 3, 4, 0x10, 0x11, 0x12:
			return uint16(kind) | 0x100
		}
	} else if kind <= 5 {
		return uint16(kind)
	}
	r.Fail("unknown sort 0x%02x", kind)
	return 0
}

func readBinding(r *Reader, core, externalName bool) Binding {
	var name string
	if externalName {
		name = readName(r)
	} else {
		name = r.Name()
	}
	return Binding{Name: name, Index: Index{Sort: readSort(r, core), ID: r.U32()}}
}

func readInstance(r *Reader, core bool) Instance {
	switch r.Byte() {
	case 0:
		return Instance{Target: r.U32(), Bindings: readVector(r, func(r *Reader) Binding {
			b := readBinding(r, core, false)
			if core && b.Sort != CoreInstance {
				r.Fail("core module argument must be an instance")
			}
			return b
		})}
	case 1:
		return Instance{Inline: true, Bindings: readVector(r, func(r *Reader) Binding {
			return readBinding(r, core, !core)
		})}
	default:
		r.Fail("unknown instantiation form")
		return Instance{}
	}
}

func readAlias(r *Reader) Alias {
	a := Alias{Sort: readSort(r, false), Source: r.Byte(), Scope: r.U32()}
	switch a.Source {
	case 0, 1:
		a.Name = r.Name()
	case 2:
		a.ID = r.U32()
		switch a.Sort {
		case CoreType, CoreModule, Type, ComponentKind:
		default:
			r.Fail("invalid outer alias sort 0x%x", a.Sort)
		}
	default:
		r.Fail("invalid alias source %d", a.Source)
	}
	return a
}

func readModuleFraming(r *Reader) {
	if !bytes.Equal(r.Take(8), moduleHeader) {
		r.Fail("invalid embedded core module header")
		return
	}
	var previous byte
	for r.Pos < len(r.Data) && r.Err == nil {
		id := r.Byte()
		r.Take(r.U32())
		if id == 0 {
			continue
		}
		rank := id
		switch id {
		case 13:
			rank = 6 // tags precede globals
		case 6, 7, 8, 9:
			rank = id + 1
		case 12:
			rank = 11 // data count precedes code
		case 10, 11:
			rank = id + 2
		}
		if id > 13 || rank <= previous {
			r.Fail("unknown or out-of-order core module section %d", id)
		}
		previous = rank
	}
}

func readExternal(r *Reader) External {
	t := External{Index: Index{Sort: readSort(r, false)}}
	switch t.Sort {
	case CoreModule, Func, ComponentKind, InstanceKind:
		t.ID = r.U32()
	case Type:
		t.Bound = r.Byte()
		switch t.Bound {
		case 0:
			t.ID = r.U32()
		case 1:
		default:
			r.Fail("unknown type bound %d", t.Bound)
		}
	case Value:
		t.Bound = r.Byte()
		switch t.Bound {
		case 0:
			t.ID = r.U32()
		case 1:
			t.Value = readValType(r)
		default:
			r.Fail("unknown value bound %d", t.Bound)
		}
	default:
		r.Fail("unsupported external sort 0x%x", t.Sort)
	}
	return t
}

func readCanon(r *Reader) Canon {
	c := Canon{Opcode: r.Byte()}
	switch c.Opcode {
	case 0, 1:
		r.Expect(0)
		c.Target = r.U32()
		c.Opts = readVector(r, func(r *Reader) Option {
			o := Option{Kind: r.Byte()}
			switch o.Kind {
			case 0, 1, 2:
			case 3, 4, 5:
				o.Index = r.U32()
			default:
				r.Fail("unsupported canonical option 0x%02x", o.Kind)
			}
			return o
		})
		if c.Opcode == 0 {
			c.Type = r.U32()
		}
	case 2, 3, 4:
		c.Target = r.U32()
	default:
		r.Fail("unsupported canonical operation 0x%02x", c.Opcode)
	}
	return c
}
