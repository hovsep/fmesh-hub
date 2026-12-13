package autowire

import (
	"context"
	"fmt"

	"github.com/hovsep/fmesh"
	"github.com/hovsep/fmesh/component"
	"github.com/hovsep/fmesh/port"
)

// WithPrefixed is a mesh option that wires an output to any input named
// "<prefix><component>_<port>".
//
// For example, WithPrefixed("metric_") wires component cpu's load output to an
// input named "metric_cpu_load".
func WithPrefixed(prefix string) fmesh.Option {
	return with("prefixed:"+prefix, func(source *component.Component, output *port.Port) string {
		return fmt.Sprintf("%s%s_%s", prefix, source.Name(), output.Name())
	})
}

// WithBroadcast is a mesh option that wires every output named portName to
// every input of the same name.
func WithBroadcast(portName string) fmesh.Option {
	return WithBroadcastAs(portName, portName)
}

// WithBroadcastAs is a mesh option that wires every output named outputName to
// every input named inputName.
//
// This is the clock case, where the two differ: a component emitting "tick"
// feeds everything that declared an input called "time", including the
// components added after it.
func WithBroadcastAs(outputName, inputName string) fmesh.Option {
	return with("broadcast:"+outputName+"->"+inputName, func(_ *component.Component, output *port.Port) string {
		if output.Name() != outputName {
			return ""
		}
		return inputName
	})
}

// WithRule is a mesh option that wires by a rule of your own: inputNameFor maps
// a source component and one of its output ports to the input port name that
// should receive it, and returns "" to decline. name tells rules apart on one
// mesh; the plugin registers as "autowire:<name>".
func WithRule(name string, inputNameFor func(source *component.Component, output *port.Port) string) fmesh.Option {
	return with(name, inputNameFor)
}

func with(name string, inputNameFor func(*component.Component, *port.Port) string) fmesh.Option {
	return fmesh.WithPlugins(&autowire{name: PluginPrefix + name, inputNameFor: inputNameFor})
}

// PluginPrefix starts the name of every autowire plugin, so
// fm.HasPlugin(autowire.PluginPrefix + "broadcast:time->time") finds one.
const PluginPrefix = "autowire:"

// autowire is the mesh plugin every option adds. It pipes components together
// by naming convention: an input named by inputNameFor(source, output) is wired
// to that output.
//
// Wiring happens in both directions as components are added, so the order of
// AddComponents does not matter. A component must carry its ports when it is
// added, though: arrival is the only moment it is looked at, so ports added
// later with AddInputs/AddOutputs are never wired, and nothing reports it.
type autowire struct {
	name         string
	inputNameFor func(source *component.Component, output *port.Port) string
}

// autowire is a mesh plugin: the compiler rejects it anywhere else.
var _ fmesh.Plugin = (*autowire)(nil)

func (a *autowire) Name() string { return a.name }

func (a *autowire) Init(fm *fmesh.FMesh) error {
	if a.inputNameFor == nil {
		return fmt.Errorf("%s: the rule must not be nil", a.name)
	}

	return fm.SetupHooks(func(hooks *fmesh.Hooks) {
		hooks.OnComponentAdded(func(_ context.Context, added *fmesh.ComponentAddedContext) error {
			arrived := added.Component

			for existing := range added.FMesh.Components().All() {
				if existing == arrived {
					// Wiring a component to itself would be a loopback, which is
					// never what a convention meant to express.
					continue
				}
				if err := a.connect(existing, arrived); err != nil {
					return err
				}
				if err := a.connect(arrived, existing); err != nil {
					return err
				}
			}
			return nil
		})
	})
}

// connect pipes every output of source to the matching input of destination.
func (a *autowire) connect(source, destination *component.Component) error {
	for out := range source.Outputs().All() {
		name := a.inputNameFor(source, out)
		if name == "" {
			continue
		}
		in := destination.InputByName(name)
		if in == nil {
			continue
		}
		if isPipedTo(out, in) {
			// Pipes are not deduplicated, and a port flushes once per pipe, so a
			// second identical pipe would deliver every signal twice. Two
			// conventions on the same mesh can easily agree on one pair.
			continue
		}
		if err := out.PipeTo(in); err != nil {
			return err
		}
	}
	return nil
}

// isPipedTo reports whether out already pipes to in.
func isPipedTo(out, in *port.Port) bool {
	return out.Pipes().Find(func(p *port.Port) bool { return p == in }) != nil
}
