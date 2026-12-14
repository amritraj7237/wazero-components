package tinygoguest

import (
	"context"
	"fmt"
	"github.com/amritraj7237/wazero-components/host"
	"github.com/amritraj7237/wazero-components/witgen"
)

type Guest struct {
	instance *host.Instance
	prefix   string
}

func NewGuest(instance *host.Instance, interfaceName ...string) *Guest {
	name := ""
	if len(interfaceName) != 0 {
		name = interfaceName[0]
	}
	if name != "" {
		name += "#"
	}
	return &Guest{instance: instance, prefix: name}
}
func (c *Guest) Run(ctx context.Context, value uint32) (uint32, error) {
	return witgen.Result[uint32](c.instance.Call(ctx, c.prefix+"run", witgen.Argument(value)))
}

type HostInterface interface {
	Double(ctx context.Context, value uint32) (uint32, error)
}

func RegisterHost(linker host.Imports, impl HostInterface) error {
	if linker == nil || impl == nil {
		return fmt.Errorf("host imports and implementation are required")
	}
	linker["double"] = func(ctx context.Context, args []any) (any, error) {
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
