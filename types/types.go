// Package types defines WebAssembly Component Model value types and their Go values.
package types

// Kind is the binary tag of a component value type.
type Kind byte

const (
	Bool Kind = 0x7f - iota
	S8
	U8
	S16
	U16
	S32
	U32
	S64
	U64
	F32
	F64
	Char
	String
	RecordKind
	VariantKind
	List
	Tuple
	FlagsKind
	Enum
	_
	Option
	ResultKind
	Own
	Borrow
)

// Type describes a resolved component type. Fields are in declaration order.
// List and Option have one Field. A nil field Type denotes a payloadless case.
type Type struct {
	Kind     Kind
	Fields   []Field
	Resource any
}

type Field struct {
	Name string
	Type *Type
}

type Func struct {
	Params []Field
	Result *Type
}

// Record is a named collection of field values.
type Record map[string]any

// Variant is a named case with an optional payload. Options use none/some and
// results use ok/err. A string is sufficient for an enum or payloadless case.
type Variant struct {
	Case  string `json:"case"`
	Value any    `json:"value"`
}

type Result[T, E any] struct {
	OK    bool
	Value T
	Error E
}

func (r Result[T, E]) Variant() Variant {
	if r.OK {
		return Variant{Case: "ok", Value: r.Value}
	}
	return Variant{Case: "err", Value: r.Error}
}

// Flags is a collection of enabled flag names.
type Flags []string
