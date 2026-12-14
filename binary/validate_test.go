package binary

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidate(t *testing.T) {
	emptyFunc := Definition{Kind: 0x40}
	typesSection := func(defs ...Definition) Section { return Section{ID: 7, Name: "type", Data: defs} }
	imports := func(bindings ...Binding) Section { return Section{ID: 10, Name: "import", Data: bindings} }
	f := func(name string, index uint32) Binding {
		ref := Index{Sort: Func, ID: index}
		return Binding{Name: name, Index: ref, Type: &External{Index: ref}}
	}
	for _, tc := range []struct {
		name, rule string
		sections   []Section
	}{
		{"valid import", "", []Section{typesSection(emptyFunc), imports(f("foo-bar", 0))}},
		{"bad name", "name", []Section{typesSection(emptyFunc), imports(f("Foo", 0))}},
		{"strong duplicate", "duplicate", []Section{typesSection(emptyFunc), imports(f("foo-bar", 0), f("foobar", 0))}},
		{"invalid index", "index", []Section{typesSection(emptyFunc), imports(f("foo", 1))}},
		{"wrong kind", "type", []Section{typesSection(Definition{Kind: 0x79}), imports(f("foo", 0))}},
		{"borrow result", "borrow", []Section{typesSection(Definition{Kind: 0x3f}, Definition{Kind: 0x68}, Definition{Kind: 0x40, Result: &ValType{Index: 1}})}},
		{"missing memory", "canon-option", []Section{typesSection(Definition{Kind: 0x40, Result: &ValType{Primitive: 0x73}}), imports(f("foo", 0)), {ID: 8, Name: "canon", Data: []Canon{{Opcode: 1}}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := Validate(&Component{Sections: tc.sections})
			if tc.rule == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			var rejection *ValidationError
			if !errors.As(err, &rejection) || rejection.Rule != tc.rule {
				t.Fatalf("got %v, want %q", err, tc.rule)
			}
			if tc.name == "bad name" && !strings.Contains(err.Error(), `invalid import name "Foo": must be kebab-case`) {
				t.Fatal(err)
			}
		})
	}
}

func TestValidateResourcesAndUnqualifiedCoreImports(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "testdata", "resources.wasm"))
	if err != nil {
		t.Fatal(err)
	}
	component, err := Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := Validate(component); err != nil {
		t.Fatal(err)
	}
}
