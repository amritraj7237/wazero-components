// Package host is the public API for loading and calling Wasm components.
package host

import (
	"context"

	"github.com/amritraj7237/wazero-components/binary"
	"github.com/amritraj7237/wazero-components/link"
)

// Component is a reusable decoded component. Each instantiation has an
// independent wazero runtime and independent guest state.
type Component struct {
	decoded *binary.Component
}

type Func = link.Func
type Imports = link.Imports
type Resource = link.Resource

// Instance owns the underlying runtime. Close releases its resources.
type Instance = link.Instance

func Load(data []byte) (*Component, error) {
	c, err := binary.Decode(data)
	if err != nil {
		return nil, err
	}
	return &Component{decoded: c}, nil
}

func (c *Component) Instantiate(ctx context.Context, imports Imports) (*Instance, error) {
	return link.Instantiate(ctx, c.decoded, imports)
}

// NewResource creates a host-owned resource for use as a component value.
func NewResource(value any, drop func(context.Context, any) error) *Resource {
	return link.NewResource(value, drop)
}
