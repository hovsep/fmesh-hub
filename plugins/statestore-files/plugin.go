package files

import "github.com/hovsep/fmesh/component"

// PluginName is the name of the component plugin that [WithStore] adds.
const PluginName = "statestore-files"

// WithStore is a component option that keeps the component's State in files
// under dir, in a [Store]. opts are passed to component.SetStateStore.
//
// It adds the component plugin named [PluginName], so a component holds one
// file store, and component.Component.HasPlugin(files.PluginName) tells a
// file-backed component. The plugin's Init creates the directory and sets the
// store, so a directory that cannot be created fails component.New. Init runs
// after every option, so it replaces a store set with component.WithStateStore
// on the same component.
//
//	component.New("counter", files.WithStore("/var/lib/myapp/state"))
func WithStore(dir string, opts ...component.StateOption) component.Option {
	return component.WithPlugins(&plugin{dir: dir, opts: opts})
}

// plugin is the component plugin WithStore adds.
type plugin struct {
	dir  string
	opts []component.StateOption
}

var _ component.Plugin = (*plugin)(nil)

func (*plugin) Name() string { return PluginName }

// Init opens the store and hands it to the component.
func (p *plugin) Init(c *component.Component) error {
	store, err := New(p.dir)
	if err != nil {
		return err
	}
	return c.SetStateStore(store, p.opts...)
}
