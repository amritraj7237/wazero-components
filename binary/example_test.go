package binary_test

import (
	"fmt"

	"github.com/amritraj7237/wazero-components/binary"
)

func ExampleValidate() {
	data := []byte{0, 'a', 's', 'm', 0x0d, 0, 1, 0}
	component, err := binary.Decode(data)
	if err != nil {
		panic(err)
	}
	fmt.Println(binary.Validate(component) == nil)
	// Output: true
}
