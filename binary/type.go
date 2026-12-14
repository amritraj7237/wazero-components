package binary

type ValType struct {
	Primitive byte
	Index     uint32
}

type Label struct {
	Name string
	Type *ValType
}

type Definition struct {
	Kind   byte
	Fields []Label
	Args   []Label
	Result *ValType
	Index  uint32
	Dtor   *uint32
	Decls  []Declaration
}

type Declaration struct {
	Kind     byte
	Type     *Definition
	Alias    Alias
	Name     string
	External External
}

func readValType(r *Reader) ValType {
	start := r.Pos
	b := r.Byte()
	if b >= 0x73 && b <= 0x7f {
		return ValType{Primitive: b}
	}
	if r.Err != nil {
		return ValType{}
	}
	r.Pos = start
	var idx uint32
	for i := uint(0); i < 5; i++ {
		b = r.Byte()
		if i == 4 && b > 0x0f {
			break
		}
		idx |= uint32(b&0x7f) << (7 * i)
		if b&0x80 == 0 {
			if i < 4 && b&0x40 != 0 {
				break
			}
			return ValType{Index: idx}
		}
	}
	r.Fail("invalid component value type")
	return ValType{}
}

func optionalType(r *Reader) *ValType {
	switch r.Byte() {
	case 0:
		return nil
	case 1:
		t := readValType(r)
		return &t
	default:
		r.Fail("invalid optional value type")
		return nil
	}
}

func namedType(r *Reader) Label {
	name := r.Name()
	t := readValType(r)
	return Label{Name: name, Type: &t}
}

func readType(r *Reader, depth int) Definition {
	d := Definition{Kind: r.Byte()}
	if depth > 64 {
		r.Fail("type nesting exceeds 64 levels")
		return d
	}
	switch d.Kind {
	case 0x7f, 0x7e, 0x7d, 0x7c, 0x7b, 0x7a, 0x79, 0x78, 0x77, 0x76, 0x75, 0x74, 0x73:
	case 0x72:
		d.Fields = readVector(r, namedType)
	case 0x71:
		d.Fields = readVector(r, func(r *Reader) Label {
			field := Label{Name: r.Name(), Type: optionalType(r)}
			r.Expect(0)
			return field
		})
	case 0x70, 0x6b:
		t := readValType(r)
		d.Fields = []Label{{Type: &t}}
	case 0x6f:
		d.Fields = readVector(r, func(r *Reader) Label {
			t := readValType(r)
			return Label{Type: &t}
		})
	case 0x6e, 0x6d:
		d.Fields = readVector(r, func(r *Reader) Label { return Label{Name: r.Name()} })
	case 0x6a:
		d.Fields = []Label{{Name: "ok", Type: optionalType(r)}, {Name: "err", Type: optionalType(r)}}
	case 0x69, 0x68:
		d.Index = r.U32()
	case 0x3f:
		r.Expect(0x7f)
		switch r.Byte() {
		case 0:
		case 1:
			index := r.U32()
			d.Dtor = &index
		default:
			r.Fail("invalid resource destructor option")
		}
	case 0x40:
		d.Args = readVector(r, namedType)
		switch r.Byte() {
		case 0:
			t := readValType(r)
			d.Result = &t
		case 1:
			r.Expect(0)
		default:
			r.Fail("invalid function result form")
		}
	case 0x41, 0x42:
		d.Decls = readVector(r, func(r *Reader) Declaration {
			decl := Declaration{Kind: r.Byte()}
			switch decl.Kind {
			case 0:
				readCoreType(r)
			case 1:
				t := readType(r, depth+1)
				decl.Type = &t
			case 2:
				decl.Alias = readAlias(r)
			case 3, 4:
				if decl.Kind == 3 && d.Kind == 0x42 {
					r.Fail("import declaration is invalid inside an instance type")
				}
				decl.Name, decl.External = readName(r), readExternal(r)
			default:
				r.Fail("unknown type declaration 0x%02x", decl.Kind)
			}
			return decl
		})
	default:
		r.Fail("unsupported component type 0x%02x", d.Kind)
	}
	return d
}

func coreValue(r *Reader) byte {
	b := r.Byte()
	switch b {
	case 0x7f, 0x7e, 0x7d, 0x7c, 0x7b, 0x70, 0x6f:
	default:
		r.Fail("unsupported core value type 0x%02x", b)
	}
	return b
}

func coreExtern(r *Reader) {
	coreExternKind(r, r.Byte())
}

func coreExternKind(r *Reader, code byte) {
	switch code {
	case 0:
		r.U32()
	case 1:
		coreValue(r)
		coreLimits(r)
	case 2:
		coreLimits(r)
	case 3:
		coreValue(r)
		if r.Byte() > 1 {
			r.Fail("invalid global mutability")
		}
	case 4:
		r.Expect(0)
		r.U32()
	default:
		r.Fail("unsupported core external type")
	}
}

func coreLimits(r *Reader) {
	flags := r.Byte()
	if flags > 3 {
		r.Fail("unsupported core limits flags")
		return
	}
	r.U32()
	if flags&1 != 0 {
		r.U32()
	}
}

func coreFuncType(r *Reader) {
	r.Expect(0x60)
	readVector(r, coreValue)
	readVector(r, coreValue)
}

func readCoreType(r *Reader) byte {
	if r.Pos == len(r.Data) || r.Err != nil {
		r.Fail("missing core type")
		return 0
	}
	kind := r.Data[r.Pos]
	switch kind {
	case 0x60:
		coreFuncType(r)
	case 0x50:
		r.Byte()
		readVector(r, func(r *Reader) byte {
			k := r.Byte()
			switch k {
			case 0:
				r.Name()
				r.Name()
				coreExtern(r)
			case 1:
				coreFuncType(r)
			case 2:
				r.Expect(0x10)
				r.Expect(1)
				r.U32()
				r.U32()
			case 3:
				r.Name()
				coreExtern(r)
			default:
				r.Fail("unsupported core module declaration")
			}
			return k
		})
	default:
		r.Fail("unsupported core type 0x%02x", kind)
	}
	return kind
}
