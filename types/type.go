package types

import (
	"fmt"
	"reflect"
	"strings"
)

// New constructs a type with a copy of the fields in WIT declaration order.
func New(kind Kind, fields ...Field) *Type {
	return &Type{Kind: kind, Fields: append([]Field(nil), fields...)}
}

// Handle constructs an owned or borrowed resource type. The identity is a
// comparable value, normally a pointer shared by aliases of the resource.
func Handle(kind Kind, identity any) *Type {
	return &Type{Kind: kind, Resource: identity}
}

var kindNames = map[Kind]string{
	Bool: "bool", S8: "s8", U8: "u8", S16: "s16", U16: "u16",
	S32: "s32", U32: "u32", S64: "s64", U64: "u64", F32: "f32", F64: "f64",
	Char: "char", String: "string", RecordKind: "record", VariantKind: "variant",
	List: "list", Tuple: "tuple", FlagsKind: "flags", Enum: "enum", Option: "option",
	ResultKind: "result", Own: "own", Borrow: "borrow",
}

func (k Kind) String() string {
	if name, ok := kindNames[k]; ok {
		return name
	}
	return fmt.Sprintf("type(0x%x)", byte(k))
}

func (t *Type) String() string {
	var out strings.Builder
	t.format(&out, make(map[*Type]bool), 0)
	return out.String()
}

func (t *Type) format(out *strings.Builder, path map[*Type]bool, depth int) {
	if t == nil {
		out.WriteByte('_')
		return
	}
	if path[t] || depth >= 64 {
		out.WriteString("...")
		return
	}
	out.WriteString(t.Kind.String())
	if len(t.Fields) == 0 {
		return
	}
	path[t] = true
	defer delete(path, t)
	named := t.Kind == RecordKind || t.Kind == VariantKind || t.Kind == FlagsKind || t.Kind == Enum
	open, close := byte('<'), byte('>')
	if named {
		open, close = '{', '}'
	}
	out.WriteByte(open)
	for i, field := range t.Fields {
		if i > 0 {
			out.WriteString(", ")
		}
		if named {
			out.WriteString(field.Name)
			if field.Type == nil {
				continue
			}
			out.WriteString(": ")
		}
		field.Type.format(out, path, depth+1)
	}
	out.WriteByte(close)
}

// Equal compares field order, labels and nominal resource identities.
func (t *Type) Equal(other *Type) bool {
	return equal(t, other, make(map[[2]*Type]bool))
}

// Equal compares two function signatures, including parameter names.
func (f Func) Equal(other Func) bool {
	if len(f.Params) != len(other.Params) {
		return false
	}
	seen := make(map[[2]*Type]bool)
	for i, p := range f.Params {
		if p.Name != other.Params[i].Name || !equal(p.Type, other.Params[i].Type, seen) {
			return false
		}
	}
	return equal(f.Result, other.Result, seen)
}

func equal(a, b *Type, seen map[[2]*Type]bool) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil || a.Kind != b.Kind || len(a.Fields) != len(b.Fields) {
		return false
	}
	if (a.Kind == Own || a.Kind == Borrow) && !sameResource(a.Resource, b.Resource) {
		return false
	}
	pair := [2]*Type{a, b}
	if seen[pair] {
		return true
	}
	seen[pair] = true
	for i, field := range a.Fields {
		if field.Name != b.Fields[i].Name || !equal(field.Type, b.Fields[i].Type, seen) {
			return false
		}
	}
	return true
}

func sameResource(a, b any) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return reflect.TypeOf(a) == reflect.TypeOf(b) && reflect.ValueOf(a).Comparable() && reflect.ValueOf(b).Comparable() && a == b
}
