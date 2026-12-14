package link_test

import (
	"context"
	"fmt"
	"os"

	"github.com/amritraj7237/wazero-components/binary"
	"github.com/amritraj7237/wazero-components/link"
)

func ExampleInstantiate() {
	ctx := context.Background()
	data, err := os.ReadFile("../testdata/add.wasm")
	if err != nil {
		panic(err)
	}
	component, err := binary.Decode(data)
	if err != nil {
		panic(err)
	}
	instance, err := link.Instantiate(ctx, component, nil)
	if err != nil {
		panic(err)
	}
	defer instance.Close(ctx)
	sum, err := instance.Call(ctx, "add", uint32(20), uint32(22))
	if err != nil {
		panic(err)
	}
	fmt.Println(sum)
	// Output: 42
}
