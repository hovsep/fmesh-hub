package autowire_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hovsep/fmesh"
	"github.com/hovsep/fmesh-hub/plugins/autowire"
	"github.com/hovsep/fmesh/component"
	"github.com/hovsep/fmesh/signal"
)

// Two conventions on one mesh: a clock drives everything that keeps time, two
// probes publish readings, and a dashboard consumes all three.
//
// The point of the test is what is absent. Four components, five connections,
// and not one PipeTo between components -- two naming conventions derive the
// whole graph as the components arrive.
// Adding a fifth component that declares an input named "time" would wire it to
// the clock with no edit anywhere.
func TestAutowire_ConventionsWireWholeMesh(t *testing.T) {
	fm, err := fmesh.New("conventions",
		// Everything that declared an input called "time" hears the clock.
		autowire.WithBroadcastAs("tick", "time"),
		// Everything that asked for a metric by name gets it:
		// cpu's "load" output reaches the input named "metric_cpu_load".
		autowire.WithPrefixed("metric_"),
	)
	require.NoError(t, err)

	assert.True(t, fm.HasPlugin(autowire.PluginPrefix+"broadcast:tick->time"))
	assert.True(t, fm.HasPlugin(autowire.PluginPrefix+"prefixed:metric_"))

	// The clock is the only component that wires anything by hand, and only to
	// itself: a loopback is not something a naming convention can express.
	clock := newComponent(t, "clock",
		component.WithInputs("i1"),
		component.WithOutputs("tick", "beat"),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			left, _ := this.State().GetOrDefault("left", 3).(int)
			this.State().Set("left", left-1)

			if putErr := this.OutputByName("tick").PutPayloads(left); putErr != nil {
				return putErr
			}
			if left-1 > 0 {
				return this.OutputByName("beat").PutPayloads(left - 1)
			}
			return nil
		}))
	require.NoError(t, clock.LoopbackPipe("beat", "i1"))

	cpu := newComponent(t, "cpu",
		component.WithInputs("time"),
		component.WithOutputs("load"),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			return this.OutputByName("load").PutPayloads(7)
		}))

	disk := newComponent(t, "disk",
		component.WithInputs("time"),
		component.WithOutputs("usage"),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			return this.OutputByName("usage").PutPayloads(21)
		}))

	dashboard := newComponent(t, "dashboard",
		component.WithInputs("time", "metric_cpu_load", "metric_disk_usage"),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			this.State().Upsert("load", func(old any) any {
				prev, _ := old.(int)
				return prev + sumInts(this, "metric_cpu_load")
			})
			this.State().Upsert("usage", func(old any) any {
				prev, _ := old.(int)
				return prev + sumInts(this, "metric_disk_usage")
			})
			this.State().Upsert("ticks", func(old any) any {
				prev, _ := old.(int)
				return prev + this.InputByName("time").Signals().Len()
			})
			return nil
		}))

	// The dashboard is added before anything it listens to, so most of its wiring can
	// only happen on the later arrivals. Order is not supposed to matter.
	require.NoError(t, fm.AddComponents(dashboard))
	require.NoError(t, fm.AddComponents(cpu, disk, clock))

	t.Run("the conventions derived the graph", func(t *testing.T) {
		assert.Equal(t, 3, clock.OutputByName("tick").Pipes().Len(),
			"the tick reaches cpu, disk and dashboard -- but not the clock itself")
		assert.Equal(t, 1, cpu.OutputByName("load").Pipes().Len())
		assert.Equal(t, 1, disk.OutputByName("usage").Pipes().Len())
		assert.Equal(t, 1, clock.OutputByName("beat").Pipes().Len(),
			"only the hand-written loopback")
	})

	require.NoError(t, clock.InputByName("i1").PutSignals(signal.New("start")))
	_, err = fm.Run(context.Background())
	require.NoError(t, err)

	t.Run("signals flowed over the derived pipes", func(t *testing.T) {
		assert.Equal(t, 3, dashboard.State().Get("ticks"), "three ticks reached the dashboard")
		// The cpu and disk probes publish on every tick they hear, so all three readings
		// arrive -- each one cycle behind the tick that produced it, since the
		// clock reaches the dashboard and the probes in the same cycle.
		assert.Equal(t, 3*7, dashboard.State().Get("load"))
		assert.Equal(t, 3*21, dashboard.State().Get("usage"))
	})

	t.Run("a second run works on the same wiring", func(t *testing.T) {
		clock.State().Delete("left")
		require.NoError(t, clock.InputByName("i1").PutSignals(signal.New("start")))
		_, err := fm.Run(context.Background())
		require.NoError(t, err)

		assert.Equal(t, 6, dashboard.State().Get("ticks"), "three more ticks reached the dashboard")
	})
}

// sumInts adds up the int payloads waiting on a port.
func sumInts(c *component.Component, portName string) int {
	return c.InputByName(portName).Signals().ReducePayloads(0, func(acc int, payload any) int {
		v, _ := payload.(int)
		return acc + v
	})
}

// newComponent builds a component and fails the test if it cannot.
func newComponent(t *testing.T, name string, opts ...component.Option) *component.Component {
	t.Helper()
	c, err := component.New(name, opts...)
	require.NoError(t, err)
	return c
}
