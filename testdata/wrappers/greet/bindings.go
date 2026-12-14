package greet

import (
	"context"
	"github.com/amritraj7237/wazero-components/host"
	"github.com/amritraj7237/wazero-components/witgen"
)

type Greeting struct {
	instance *host.Instance
	prefix   string
}

func NewGreeting(instance *host.Instance, interfaceName ...string) *Greeting {
	name := ""
	if len(interfaceName) != 0 {
		name = interfaceName[0]
	}
	if name != "" {
		name += "#"
	}
	return &Greeting{instance: instance, prefix: name}
}
func (c *Greeting) Greet(ctx context.Context, name string) (string, error) {
	return witgen.Result[string](c.instance.Call(ctx, c.prefix+"greet", witgen.Argument(name)))
}
