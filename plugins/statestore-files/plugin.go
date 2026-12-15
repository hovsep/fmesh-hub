package files

import (
	"github.com/hovsep/fmesh-hub/plugins/statestore"
	"github.com/hovsep/fmesh/component"
)

// WithStore is a component option that keeps the component's State in files
// under dir: statestore.WithStore over a [Store] from [New]. opts are the
// statestore options (codec, scope prefix).
//
// It adds the component plugin statestore.PluginName, so a component holds one
// store, and HasPlugin(statestore.PluginName) tells a component with a store.
// A directory that cannot be created fails component.New.
//
//	component.New("counter", files.WithStore("/var/lib/myapp/state"))
func WithStore(dir string, opts ...statestore.Option) component.Option {
	return func(c *component.Component) error {
		store, err := New(dir)
		if err != nil {
			return err
		}
		return statestore.WithStore(store, opts...)(c)
	}
}
