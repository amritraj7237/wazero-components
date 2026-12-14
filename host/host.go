// Package host is the public API for loading and calling Wasm components.
package host

import (
	"context"
	"errors"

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
	return LoadWithOptions(data, LoadOptions{})
}

// LoadOptions controls checks made after decoding the component binary.
type LoadOptions struct {
	// SkipValidation avoids static checks for components already validated by the caller.
	SkipValidation bool
}

func LoadWithOptions(data []byte, options LoadOptions) (*Component, error) {
	c, err := binary.Decode(data)
	if err != nil {
		return nil, err
	}
	if !options.SkipValidation {
		var unsupported *binary.UnsupportedError
		if err := binary.Validate(c); err != nil && !errors.As(err, &unsupported) {
			return nil, err
		}
	}
	return &Component{decoded: c}, nil
}

func (c *Component) Instantiate(ctx context.Context, imports Imports) (*Instance, error) {
	return link.Instantiate(ctx, c.decoded, imports)
}

// Linker shares a runtime among components and resolves named instance imports.
type Linker struct{ inner *link.Linker }

func NewLinker(ctx context.Context) *Linker {
	return &Linker{inner: link.NewLinker(ctx)}
}

func (l *Linker) Instantiate(ctx context.Context, component *Component, imports Imports) (*Instance, error) {
	return l.inner.Instantiate(ctx, component.decoded, imports)
}

func (l *Linker) Register(ctx context.Context, name string, instance *Instance) error {
	return l.inner.Register(ctx, name, instance)
}

func (l *Linker) Close(ctx context.Context) error {
	return l.inner.Close(ctx)
}

// NewResource creates a host-owned resource for use as a component value.
func NewResource(value any, drop func(context.Context, any) error) *Resource {
	return link.NewResource(value, drop)
}
