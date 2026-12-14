package interfaces

import (
	"context"
	"fmt"
	"github.com/amritraj7237/wazero-components/host"
	"github.com/amritraj7237/wazero-components/witgen"
)

type Greeter struct {
	instance *host.Instance
	prefix   string
}

func NewGreeter(instance *host.Instance, interfaceName ...string) *Greeter {
	name := "examples:interfaces/greeter@1.0.0"
	if len(interfaceName) != 0 {
		name = interfaceName[0]
	}
	if name != "" {
		name += "#"
	}
	return &Greeter{instance: instance, prefix: name}
}
func (c *Greeter) Greet(ctx context.Context, name string) (string, error) {
	return witgen.Result[string](c.instance.Call(ctx, c.prefix+"greet", witgen.Argument(name)))
}

type HostInterface interface {
	Double(ctx context.Context, value uint32) (uint32, error)
}

func RegisterHost(linker host.Imports, impl HostInterface) error {
	if linker == nil || impl == nil {
		return fmt.Errorf("host imports and implementation are required")
	}
	linker["calls#double"] = func(ctx context.Context, args []any) (any, error) {
		if len(args) != 1 {
			return nil, fmt.Errorf("Double expects 1 arguments")
		}
		arg0, err := witgen.Result[uint32](args[0], nil)
		if err != nil {
			return nil, fmt.Errorf("argument 0: %w", err)
		}
		result, err := impl.Double(ctx, arg0)
		if err != nil {
			return nil, err
		}
		return witgen.Argument(result), nil
	}
	return nil
}
