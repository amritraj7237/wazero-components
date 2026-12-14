package types_test

import (
	"fmt"

	"github.com/amritraj7237/wazero-components/types"
)

func ExampleType_Check() {
	tags := types.New(types.List, types.Field{Type: types.New(types.String)})
	fmt.Println(tags)
	fmt.Println(tags.Check([]string{"go", "wasm"}) == nil)
	fmt.Println(tags.Check([]uint32{5, 9}) == nil)
	// Output:
	// list<string>
	// true
	// false
}
