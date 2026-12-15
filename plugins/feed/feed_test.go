package feed

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hovsep/fmesh"
	"github.com/hovsep/fmesh/component"
	"github.com/hovsep/fmesh/port"
	"github.com/hovsep/fmesh/signal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// arrival is what a recording component read in one activation.
type arrival struct {
	cycle    int
	payloads []any
}

// recorder records the payloads of its "in" port and the cycle they arrived in.
func recorder(name string, got *[]arrival) *component.Component {
	return mustComponent(name,
		component.WithInputs("in"),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			*got = append(*got, arrival{payloads: slices.Collect(this.InputByName("in").Signals().Payloads())})
			return nil
		}))
}

// ticker keeps a mesh busy for n cycles by looping a signal back to itself.
func ticker(n int) *component.Component {
	c := mustComponent("ticker",
		component.WithInputs("in"),
		component.WithOutputs("out"),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			left := this.InputByName("in").Signals().First().Payload().(int) - 1
			if left == 0 {
				return nil
			}
			return this.OutputByName("out").PutPayloads(left)
		}))
	if err := c.OutputByName("out").PipeTo(c.InputByName("in")); err != nil {
		panic(err)
	}
	if err := c.InputByName("in").PutPayloads(n); err != nil {
		panic(err)
	}
	return c
}

// newMesh builds a mesh with a "sink" recorder, the given extra components and
// a cycle hook that stamps each arrival with its cycle.
func newMesh(t *testing.T, ch <-chan Message, opts []Option, extra ...*component.Component) (*fmesh.FMesh, *[]arrival) {
	t.Helper()
	var got []arrival
	fm, err := fmesh.New("feed", WithChannel(ch, opts...), fmesh.WithUnlimitedTime())
	require.NoError(t, err)
	require.NoError(t, fm.AddComponents(append(extra, recorder("sink", &got))...))
	require.NoError(t, fm.SetupHooks(func(h *fmesh.Hooks) {
		h.AfterCycle(func(_ context.Context, cc *fmesh.CycleContext) error {
			if n := len(got); n > 0 && got[n-1].cycle == 0 {
				got[n-1].cycle = cc.Cycle.Number()
			}
			return nil
		})
	}))
	return fm, &got
}

func buffered(msgs ...Message) chan Message {
	ch := make(chan Message, len(msgs)+1)
	for _, m := range msgs {
		ch <- m
	}
	return ch
}

func TestWithChannel_InvalidOptions(t *testing.T) {
	ch := make(chan Message)
	tests := map[string]fmesh.Option{
		"nil channel":      WithChannel(nil),
		"every 0":          WithChannel(ch, WithEvery(0)),
		"negative timeout": WithChannel(ch, WithReadTimeout(-time.Second)),
		"negative batch":   WithChannel(ch, WithBatch(-1)),
	}
	for name, opt := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := fmesh.New("m", opt)
			require.ErrorIs(t, err, ErrInvalidOption)
		})
	}
}

func TestWithChannel_OneFeedPerMesh(t *testing.T) {
	ch := make(chan Message)
	_, err := fmesh.New("m", WithChannel(ch), WithChannel(ch))
	require.ErrorContains(t, err, "plugin feed already registered")
}

func TestWithChannel_OptionServesSeveralMeshes(t *testing.T) {
	ch := buffered(PutPayloads("sink", "in", 1))
	opt := WithChannel(ch)

	var got1, got2 []arrival
	fm1, err := fmesh.New("m1", opt)
	require.NoError(t, err)
	require.NoError(t, fm1.AddComponents(recorder("sink", &got1)))
	fm2, err := fmesh.New("m2", opt)
	require.NoError(t, err)
	require.NoError(t, fm2.AddComponents(recorder("sink", &got2)))

	_, err = fm1.Run(context.Background())
	require.NoError(t, err)
	_, err = fm2.Run(context.Background())
	require.NoError(t, err)
	assert.Equal(t, []any{1}, got1[0].payloads)
	assert.Empty(t, got2, "the meshes share the channel, not the plugin")
	ch <- PutPayloads("sink", "in", 2)
	_, err = fm2.Run(context.Background())
	require.NoError(t, err)
	assert.Equal(t, []any{2}, got2[0].payloads)
}

func TestFeed_OneMessagePerCycleByDefault(t *testing.T) {
	ch := buffered(PutPayloads("sink", "in", 1), PutPayloads("sink", "in", 2, 3), PutPayloads("sink", "in", 4))
	close(ch)
	fm, got := newMesh(t, ch, nil)

	ri, err := fm.Run(context.Background())
	require.NoError(t, err)
	assert.Equal(t, []arrival{{1, []any{1}}, {2, []any{2, 3}}, {3, []any{4}}}, *got)
	assert.Equal(t, 4, ri.Cycles.Len(), "three deliveries, then the empty cycle that stops the mesh")
}

func TestFeed_Batch(t *testing.T) {
	t.Run("0 takes everything waiting", func(t *testing.T) {
		ch := buffered(PutPayloads("sink", "in", 1), PutPayloads("sink", "in", 2), PutPayloads("sink", "in", 3))
		fm, got := newMesh(t, ch, []Option{WithBatch(0)})
		_, err := fm.Run(context.Background())
		require.NoError(t, err)
		assert.Equal(t, []arrival{{1, []any{1, 2, 3}}}, *got)
	})

	t.Run("n takes at most n", func(t *testing.T) {
		ch := buffered(PutPayloads("sink", "in", 1), PutPayloads("sink", "in", 2), PutPayloads("sink", "in", 3))
		close(ch)
		fm, got := newMesh(t, ch, []Option{WithBatch(2)})
		_, err := fm.Run(context.Background())
		require.NoError(t, err)
		assert.Equal(t, []arrival{{1, []any{1, 2}}, {2, []any{3}}}, *got)
	})

	t.Run("0 on an unbuffered channel takes the blocked sender", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ch := make(chan Message)
			go func() { ch <- PutPayloads("sink", "in", 1) }()
			synctest.Wait()
			fm, got := newMesh(t, ch, []Option{WithBatch(0)})
			_, err := fm.Run(context.Background())
			require.NoError(t, err)
			assert.Equal(t, []arrival{{1, []any{1}}}, *got)
		})
	})
}

func TestFeed_Every(t *testing.T) {
	ch := buffered(PutPayloads("sink", "in", 1), PutPayloads("sink", "in", 2), PutPayloads("sink", "in", 3))
	close(ch)
	fm, got := newMesh(t, ch, []Option{WithEvery(2)}, ticker(6))
	_, err := fm.Run(context.Background())
	require.NoError(t, err)
	assert.Equal(t, []arrival{{1, []any{1}}, {3, []any{2}}, {5, []any{3}}}, *got)
}

func TestFeed_MeshDoesNotWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ch := make(chan Message, 1) // open, empty: a wait would deadlock the bubble
		fm, got := newMesh(t, ch, nil)

		ri, err := fm.Run(context.Background())
		require.NoError(t, err)
		assert.Empty(t, *got)
		assert.Equal(t, 1, ri.Cycles.Len())

		// Sent after the stop: it stays on the channel, and the next Run reads it.
		ch <- PutPayloads("sink", "in", 1)
		_, err = fm.Run(context.Background())
		require.NoError(t, err)
		assert.Equal(t, []arrival{{1, []any{1}}}, *got)
	})
}

func TestFeed_ClosedChannelNeverWaits(t *testing.T) {
	ch := make(chan Message)
	close(ch)
	fm, got := newMesh(t, ch, []Option{WithReadTimeout(time.Hour)}, ticker(3))
	_, err := fm.Run(context.Background())
	require.NoError(t, err, "a closed channel never waits, whatever the timeout")
	assert.Empty(t, *got)
}

func TestFeed_ReadTimeout(t *testing.T) {
	t.Run("message within the timeout", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ch := make(chan Message, 1)
			go func() {
				time.Sleep(5 * time.Millisecond)
				ch <- PutPayloads("sink", "in", 1)
			}()
			fm, got := newMesh(t, ch, []Option{WithReadTimeout(10 * time.Millisecond)})
			_, err := fm.Run(context.Background())
			require.NoError(t, err)
			assert.Equal(t, []arrival{{1, []any{1}}}, *got)
		})
	})

	t.Run("message after the timeout stays on the channel", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ch := make(chan Message, 1)
			go func() {
				time.Sleep(5 * time.Millisecond)
				ch <- PutPayloads("sink", "in", 1)
			}()
			fm, got := newMesh(t, ch, []Option{WithReadTimeout(time.Millisecond)})
			_, err := fm.Run(context.Background())
			require.NoError(t, err)
			assert.Empty(t, *got)
			time.Sleep(10 * time.Millisecond)
			assert.Len(t, ch, 1)
		})
	})

	t.Run("only the first message of a read waits", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ch := make(chan Message, 1)
			ch <- PutPayloads("sink", "in", 1)
			fm, got := newMesh(t, ch, []Option{WithBatch(3), WithReadTimeout(time.Hour)})
			start := time.Now()
			_, err := fm.Run(context.Background())
			require.NoError(t, err)
			assert.Equal(t, []any{1}, (*got)[0].payloads)
			// Cycle 1 takes the message without waiting; cycle 2 finds the
			// channel empty and waits the full hour.
			assert.Equal(t, time.Hour, time.Since(start))
		})
	})

	t.Run("canceled context ends the wait", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ch := make(chan Message)
			fm, _ := newMesh(t, ch, []Option{WithReadTimeout(time.Hour)})
			ctx, cancel := context.WithCancel(context.Background())
			go func() {
				time.Sleep(time.Millisecond)
				cancel()
			}()
			start := time.Now()
			_, err := fm.Run(ctx)
			require.ErrorIs(t, err, fmesh.ErrRunCanceled)
			assert.Equal(t, time.Millisecond, time.Since(start), "the wait ends with the context, not the timeout")
		})
	})
}

// newJoinMesh builds a "join" component that fires once both ports have input.
func newJoinMesh(t *testing.T, ch <-chan Message) (mesh *fmesh.FMesh, joined *[][]any) {
	t.Helper()
	var got [][]any
	join := mustComponent("join",
		component.WithInputs("a", "b"),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			a, b := this.InputByName("a"), this.InputByName("b")
			if !a.HasSignals() || !b.HasSignals() {
				return component.ErrWaitKeepingInputs
			}
			got = append(got, []any{a.Signals().First().Payload(), b.Signals().First().Payload()})
			return nil
		}))
	fm, err := fmesh.New("join", WithChannel(ch, WithBatch(0)))
	require.NoError(t, err)
	require.NoError(t, fm.AddComponents(join))
	return fm, &got
}

func TestFeed_MessageDeliversAtomically(t *testing.T) {
	t.Run("all deliveries land at one boundary", func(t *testing.T) {
		ch := buffered(Message{
			{Component: "join", Port: "a", Signals: signal.NewGroup("a")},
			{Component: "join", Port: "b", Signals: signal.NewGroup("b")},
		})
		fm, got := newJoinMesh(t, ch)
		ri, err := fm.Run(context.Background())
		require.NoError(t, err)
		assert.Equal(t, [][]any{{"a", "b"}}, *got)
		assert.Equal(t, 2, ri.Cycles.Len(), "join fires in cycle 1, no wait")
	})

	t.Run("a wrong target delivers nothing", func(t *testing.T) {
		ch := buffered(Message{
			{Component: "join", Port: "a", Signals: signal.NewGroup("a")},
			{Component: "join", Port: "nope", Signals: signal.NewGroup("b")},
		})
		fm, got := newJoinMesh(t, ch)
		_, err := fm.Run(context.Background())
		require.ErrorIs(t, err, ErrDeliveryFailed)
		assert.Empty(t, *got)
		assert.False(t, fm.ComponentByName("join").InputByName("a").HasSignals())
	})
}

func TestFeed_DeliveryFailures(t *testing.T) {
	tests := []struct {
		name    string
		msg     Message
		wantMsg string
	}{
		{"unknown component", PutPayloads("nope", "in", 1), `component "nope" not found`},
		{"unknown port", PutPayloads("sink", "nope", 1), `component "sink" has no input port "nope"`},
		{"nil signals", Message{{Component: "sink", Port: "in"}}, `delivery to "sink"."in" has nil signals`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fm, got := newMesh(t, buffered(tt.msg), nil)
			_, err := fm.Run(context.Background())
			require.ErrorIs(t, err, ErrDeliveryFailed)
			require.ErrorContains(t, err, tt.wantMsg)
			assert.Empty(t, *got)
		})
	}
}

func TestFeed_EmptyDeliveriesDeliverNothing(t *testing.T) {
	ch := buffered(Message{}, PutPayloads("sink", "in"), PutPayloads("sink", "in", 1))
	close(ch)
	fm, got := newMesh(t, ch, []Option{WithBatch(0)})
	_, err := fm.Run(context.Background())
	require.NoError(t, err)
	assert.Equal(t, []arrival{{1, []any{1}}}, *got)
}

type ctxKey struct{}

func TestFeed_PortHooksGetTheRunContext(t *testing.T) {
	t.Run("context", func(t *testing.T) {
		fm, _ := newMesh(t, buffered(PutPayloads("sink", "in", 1)), nil)
		var seen any
		require.NoError(t, fm.ComponentByName("sink").InputByName("in").SetupHooks(func(h *port.Hooks) {
			h.OnSignalsAdded(func(ctx context.Context, _ *port.SignalsAddedContext) error {
				seen = ctx.Value(ctxKey{})
				return nil
			})
		}))
		_, err := fm.Run(context.WithValue(context.Background(), ctxKey{}, "run"))
		require.NoError(t, err)
		assert.Equal(t, "run", seen)
	})

	t.Run("hook failure", func(t *testing.T) {
		fm, got := newMesh(t, buffered(PutPayloads("sink", "in", 1)), nil)
		in := fm.ComponentByName("sink").InputByName("in")
		boom := errors.New("boom")
		require.NoError(t, in.SetupHooks(func(h *port.Hooks) {
			h.OnSignalsAdded(func(context.Context, *port.SignalsAddedContext) error { return boom })
		}))
		_, err := fm.Run(context.Background())
		require.ErrorIs(t, err, ErrDeliveryFailed)
		require.ErrorIs(t, err, boom)
		assert.Empty(t, *got)
		assert.False(t, in.HasSignals())
	})

	t.Run("hook failure keeps earlier deliveries", func(t *testing.T) {
		ch := buffered(Message{
			{Component: "join", Port: "a", Signals: signal.NewGroup("a")},
			{Component: "join", Port: "b", Signals: signal.NewGroup("b")},
		})
		fm, joined := newJoinMesh(t, ch)
		boom := errors.New("boom")
		join := fm.ComponentByName("join")
		require.NoError(t, join.InputByName("b").SetupHooks(func(h *port.Hooks) {
			h.OnSignalsAdded(func(context.Context, *port.SignalsAddedContext) error { return boom })
		}))
		_, err := fm.Run(context.Background())
		require.ErrorIs(t, err, boom)
		assert.Empty(t, *joined)
		assert.True(t, join.InputByName("a").HasSignals(), "the put before the failing one stays")
		assert.False(t, join.InputByName("b").HasSignals())
	})
}

func TestFeed_MessageSentDuringACycleLandsAtTheNextBoundary(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ch := make(chan Message, 4)
		started, release := make(chan struct{}), make(chan struct{})
		var got [][]any
		gate := mustComponent("gate",
			component.WithInputs("in"),
			component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
				got = append(got, slices.Collect(this.InputByName("in").Signals().Payloads()))
				if len(got) == 1 {
					close(started)
					<-release
				}
				return nil
			}))
		fm, err := fmesh.New("gate", WithChannel(ch))
		require.NoError(t, err)
		require.NoError(t, fm.AddComponents(gate))
		require.NoError(t, gate.InputByName("in").PutPayloads(1))

		done := make(chan error, 1)
		go func() {
			_, err := fm.Run(context.Background())
			done <- err
		}()
		<-started
		ch <- PutPayloads("gate", "in", 2)
		close(release)

		require.NoError(t, <-done)
		assert.Equal(t, [][]any{{1}, {2}}, got, "the message is not mixed into the running cycle")
	})
}

func TestPutSignals(t *testing.T) {
	msg := PutSignals("c", "p", signal.New(1), signal.New(2))
	require.Len(t, msg, 1)
	assert.Equal(t, "c", msg[0].Component)
	assert.Equal(t, "p", msg[0].Port)
	assert.Equal(t, []any{1, 2}, slices.Collect(msg[0].Signals.Payloads()))
}
