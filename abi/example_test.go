package abi_test

import (
	"fmt"

	"github.com/amritraj7237/wazero-components/abi"
	"github.com/amritraj7237/wazero-components/types"
)

func ExampleDescribe() {
	message := types.New(types.RecordKind,
		types.Field{Name: "id", Type: types.New(types.U32)},
		types.Field{Name: "text", Type: types.New(types.String)},
	)
	layout, err := abi.Describe(message)
	if err != nil {
		panic(err)
	}
	fmt.Println(layout.Size, layout.Align, len(layout.Flat))
	// Output: 12 4 3
}
