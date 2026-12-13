package typecheck

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/hovsep/fmesh"
	"github.com/hovsep/fmesh/component"
	"github.com/hovsep/fmesh/port"
	"github.com/hovsep/fmesh/signal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stringer interface{ String() string }

type named string

func (n named) String() string { return string(n) }

func TestWithType(t *testing.T) {
	tests := []struct {
		name    string
		port    func(t *testing.T) *port.Port
		payload any
		wantErr string
	}{
		{
			name:    "exact type passes",
			port:    func(t *testing.T) *port.Port { return mustInput(t, WithType[int]()) },
			payload: 42,
		},
		{
			name:    "other type is rejected",
			port:    func(t *testing.T) *port.Port { return mustInput(t, WithType[int]()) },
			payload: "42",
			wantErr: "got string, want int",
		},
		{
			name:    "no conversion between numeric types",
			port:    func(t *testing.T) *port.Port { return mustInput(t, WithType[int]()) },
			payload: int64(42),
			wantErr: "got int64, want int",
		},
		{
			name:    "interface accepts implementations",
			port:    func(t *testing.T) *port.Port { return mustInput(t, WithType[stringer]()) },
			payload: named("x"),
		},
		{
			name:    "interface rejects the rest",
			port:    func(t *testing.T) *port.Port { return mustInput(t, WithType[stringer]()) },
			payload: 1,
			wantErr: "got int, want typecheck.stringer",
		},
		{
			name:    "nil is rejected by default",
			port:    func(t *testing.T) *port.Port { return mustInput(t, WithType[int]()) },
			payload: nil,
			wantErr: "got nil, want int",
		},
		{
			name:    "nil is rejected even for any",
			port:    func(t *testing.T) *port.Port { return mustInput(t, WithType[any]()) },
			payload: nil,
			wantErr: "got nil, want interface {}",
		},
		{
			name:    "nil passes with WithNil",
			port:    func(t *testing.T) *port.Port { return mustInput(t, WithType[int](WithNil())) },
			payload: nil,
		},
		{
			name:    "typed nil pointer passes",
			port:    func(t *testing.T) *port.Port { return mustInput(t, WithType[*int]()) },
			payload: (*int)(nil),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := tt.port(t)
			err := p.PutSignals(signal.New(tt.payload))
			if tt.wantErr == "" {
				require.NoError(t, err)
				assert.Equal(t, 1, p.Signals().Len())
				return
			}
			require.ErrorIs(t, err, ErrUnexpectedType)
			require.ErrorContains(t, err, tt.wantErr)
			assert.Equal(t, 0, p.Signals().Len(), "rejected batch must be rolled back")
		})
	}
}

func TestWithType_rejectsWholeBatch(t *testing.T) {
	p := mustInput(t, WithType[int]())
	require.NoError(t, p.PutSignals(signal.New(1)))

	err := p.PutSignals(signal.New(2), signal.New("three"), signal.New(4))

	var mismatch *MismatchError
	require.ErrorAs(t, err, &mismatch)
	assert.Equal(t, 1, mismatch.Index)
	assert.Equal(t, "string", mismatch.Got)
	assert.Equal(t, "int", mismatch.Want)
	assert.Equal(t, 1, p.Signals().Len(), "signals from before the batch stay")
}

func TestWithType_componentPorts(t *testing.T) {
	c := mustComponent("sum",
		component.WithInput("a", WithType[int]()),
		component.WithInputs("b"),
		component.WithIndexedInputs("i", 1, 2, WithType[int]()),
		component.WithOutput("out", WithType[string]()),
	)

	require.NoError(t, c.InputByName("a").PutSignals(signal.New(1)))
	require.ErrorIs(t, c.InputByName("a").PutSignals(signal.New(1.5)), ErrUnexpectedType)
	require.NoError(t, c.InputByName("b").PutSignals(signal.New("unchecked")), "ports without a check accept anything")
	require.ErrorIs(t, c.InputByName("i2").PutSignals(signal.New("x")), ErrUnexpectedType)
	require.ErrorIs(t, c.OutputByName("out").PutSignals(signal.New(1)), ErrUnexpectedType)

	var mismatch *MismatchError
	require.ErrorAs(t, c.InputByName("a").PutSignals(signal.New(true)), &mismatch)
	assert.Equal(t, "sum", mismatch.Component)
	assert.Equal(t, "a", mismatch.Port)
	assert.True(t, c.InputByName("a").HasPlugin(PluginName))
	assert.True(t, c.InputByName("i1").HasPlugin(PluginName))
	assert.False(t, c.InputByName("b").HasPlugin(PluginName))
}

// A port has one type: a second check is a construction error, not a second hook.
func TestWithType_onePerPort(t *testing.T) {
	_, err := port.NewInput("n", WithType[int](), WithType[string]())
	require.ErrorContains(t, err, "plugin typecheck already registered")
}

// Hooks from port.WithHooks are registered by the options, before any plugin
// initializes, so they see a batch the check then rolls back.
func TestWithType_hooksFromOptionsRunFirst(t *testing.T) {
	var seen int
	p := mustInput(t, WithType[int](), port.WithHooks(func(h *port.Hooks) {
		h.OnSignalsAdded(func(context.Context, *port.SignalsAddedContext) error {
			seen++
			return nil
		})
	}))
	require.ErrorIs(t, p.PutSignals(signal.New("x")), ErrUnexpectedType)
	assert.Equal(t, 1, seen)
}

// A wrong payload on a pipe stops the run with an error that names the
// receiving port, instead of failing later inside the reader.
func TestRun_inputRejectsPipe(t *testing.T) {
	producer := mustComponent("producer",
		component.WithInputs("in"),
		component.WithOutputs("out"),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			return this.OutputByName("out").PutSignals(signal.New("not a number"))
		}),
	)
	consumer := mustComponent("consumer",
		component.WithInput("n", WithType[int]()),
		component.WithActivationFunc(func(context.Context, *component.Component) error {
			return errors.New("must not activate")
		}),
	)
	require.NoError(t, producer.OutputByName("out").PipeTo(consumer.InputByName("n")))

	fm, err := fmesh.New("mesh")
	require.NoError(t, err)
	require.NoError(t, fm.AddComponents(producer, consumer))
	require.NoError(t, producer.InputByName("in").PutSignals(signal.New(struct{}{})))

	_, err = fm.Run(context.Background())
	require.ErrorIs(t, err, ErrUnexpectedType)
	require.ErrorContains(t, err, "port consumer.n: signal 0")
}

// On an output port the check fails the activation that emitted the payload.
func TestRun_outputRejectsActivation(t *testing.T) {
	c := mustComponent("emitter",
		component.WithInputs("in"),
		component.WithOutput("out", WithType[int]()),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			return this.OutputByName("out").PutSignals(signal.New("oops"))
		}),
	)
	fm, err := fmesh.New("mesh")
	require.NoError(t, err)
	require.NoError(t, fm.AddComponents(c))
	require.NoError(t, c.InputByName("in").PutSignals(signal.New(1)))

	_, err = fm.Run(context.Background())
	require.ErrorIs(t, err, ErrUnexpectedType)
	require.ErrorContains(t, err, "port emitter.out")
}

func TestMismatchError_standalonePort(t *testing.T) {
	err := mustInput(t, WithType[int]()).PutSignals(signal.New("x"))
	require.ErrorContains(t, err, "port in: signal 0")
}

func TestAllowNil_mixedBatch(t *testing.T) {
	p := mustInput(t, WithType[int](WithNil()))
	require.NoError(t, p.PutSignals(signal.New(1), signal.New(nil), signal.New(2)))

	var mismatch *MismatchError
	require.ErrorAs(t, p.PutSignals(signal.New(nil), signal.New("x")), &mismatch)
	assert.Equal(t, 1, mismatch.Index)
	assert.Equal(t, 3, p.Signals().Len())
}

// The drain stops the run on a rejected delivery whatever the strategy; a
// rejected output put is an activation error, which IgnoreAll lets pass.
func TestRun_ignoreAll(t *testing.T) {
	t.Run("input rejection still stops the run", func(t *testing.T) {
		fm, producer := pipeline(t, "text", WithType[int](), fmesh.WithErrorHandlingStrategy(fmesh.IgnoreAll))
		require.NoError(t, producer.InputByName("in").PutSignals(signal.New(1)))
		_, err := fm.Run(context.Background())
		require.ErrorIs(t, err, ErrUnexpectedType)
	})
	t.Run("output rejection is ignored", func(t *testing.T) {
		c := mustComponent("emitter",
			component.WithInputs("in"),
			component.WithOutput("out", WithType[int]()),
			component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
				return this.OutputByName("out").PutSignals(signal.New("oops"))
			}),
		)
		fm, err := fmesh.New("mesh", fmesh.WithErrorHandlingStrategy(fmesh.IgnoreAll))
		require.NoError(t, err)
		require.NoError(t, fm.AddComponents(c))
		require.NoError(t, c.InputByName("in").PutSignals(signal.New(1)))
		_, err = fm.Run(context.Background())
		require.NoError(t, err)
	})
}

// A checked output whose signals cross a pipe, with one option value shared by
// many components activating in the same cycle (run under -race).
func TestRun_sharedCheckConcurrent(t *testing.T) {
	check := WithType[int]()
	sink := mustComponent("sink",
		component.WithInput("in", WithType[int]()),
		component.WithActivationFunc(func(context.Context, *component.Component) error { return nil }),
	)
	fm, err := fmesh.New("mesh", fmesh.WithUnlimitedConcurrency())
	require.NoError(t, err)
	require.NoError(t, fm.AddComponents(sink))
	for i := range 16 {
		c := mustComponent(fmt.Sprintf("src%d", i),
			component.WithInputs("in"),
			component.WithOutput("out", check),
			component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
				return this.OutputByName("out").PutSignals(signal.New(i))
			}),
		)
		require.NoError(t, c.OutputByName("out").PipeTo(sink.InputByName("in")))
		require.NoError(t, fm.AddComponents(c))
		require.NoError(t, c.InputByName("in").PutSignals(signal.New(true)))
	}
	_, err = fm.Run(context.Background())
	require.NoError(t, err)
}

func pipeline(t *testing.T, payload any, consumerCheck port.Option, opts ...fmesh.Option) (*fmesh.FMesh, *component.Component) {
	t.Helper()
	producer := mustComponent("producer",
		component.WithInputs("in"),
		component.WithOutputs("out"),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			return this.OutputByName("out").PutSignals(signal.New(payload))
		}),
	)
	consumer := mustComponent("consumer",
		component.WithInput("n", consumerCheck),
		component.WithActivationFunc(func(context.Context, *component.Component) error { return nil }),
	)
	require.NoError(t, producer.OutputByName("out").PipeTo(consumer.InputByName("n")))
	fm, err := fmesh.New("mesh", opts...)
	require.NoError(t, err)
	require.NoError(t, fm.AddComponents(producer, consumer))
	return fm, producer
}

func mustInput(t *testing.T, opts ...port.Option) *port.Port {
	t.Helper()
	p, err := port.NewInput("in", opts...)
	require.NoError(t, err)
	return p
}

func ExampleWithType() {
	c, err := component.New("double",
		component.WithInput("n", WithType[int]()),
	)
	if err != nil {
		fmt.Println(err)
		return
	}

	fmt.Println(c.InputByName("n").PutSignals(signal.New(21)))

	if mismatch, ok := errors.AsType[*MismatchError](c.InputByName("n").PutSignals(signal.New("21"))); ok {
		fmt.Println(mismatch)
	}
	// Output:
	// <nil>
	// port double.n: signal 0: unexpected payload type: got string, want int
}
