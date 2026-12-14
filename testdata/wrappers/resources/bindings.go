package resources

import (
	"context"
	"github.com/amritraj7237/wazero-components/host"
	"github.com/amritraj7237/wazero-components/witgen"
)

type Counter struct{ *host.Resource }

func (v *Counter) ComponentValue() any { return v.Resource }

type Counters struct {
	instance *host.Instance
	prefix   string
}

func NewCounters(instance *host.Instance, interfaceName ...string) *Counters {
	name := "examples:resources/counters"
	if len(interfaceName) != 0 {
		name = interfaceName[0]
	}
	if name != "" {
		name += "#"
	}
	return &Counters{instance: instance, prefix: name}
}
func (c *Counters) NewCounter(ctx context.Context, value uint32) (*Counter, error) {
	return witgen.Result[*Counter](c.instance.Call(ctx, c.prefix+"[constructor]counter", witgen.Argument(value)))
}
func (c *Counters) CounterRead(ctx context.Context, self *Counter) (uint32, error) {
	return witgen.Result[uint32](c.instance.Call(ctx, c.prefix+"[method]counter.read", witgen.Argument(self)))
}
func (c *Counters) Dispose(ctx context.Context, value *Counter) error {
	_, err := c.instance.Call(ctx, c.prefix+"dispose", witgen.Argument(value))
	return err
}
func (c *Counters) Drops(ctx context.Context) (uint32, error) {
	return witgen.Result[uint32](c.instance.Call(ctx, c.prefix+"drops"))
}
