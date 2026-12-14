package witgen_test

import (
	"fmt"
	"strings"

	"github.com/amritraj7237/wazero-components/witgen"
)

func ExampleGenerate() {
	data := []byte(`{"worlds":[{"name":"greeting","exports":{"greet":{"function":{
		"name":"greet","kind":"freestanding","params":[{"name":"name","type":"string"}],
		"result":"string"}}}}]}`)
	source, err := witgen.Generate(data, witgen.Options{Package: "greet"})
	if err != nil {
		panic(err)
	}
	for _, line := range strings.Split(string(source), "\n") {
		if strings.HasPrefix(line, "func (c *Greeting) Greet(") {
			fmt.Println(strings.TrimSuffix(line, " {"))
		}
	}
	// Output: func (c *Greeting) Greet(ctx context.Context, name string) (string, error)
}
