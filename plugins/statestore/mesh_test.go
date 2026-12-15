package statestore_test

import (
	"context"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hovsep/fmesh"
	"github.com/hovsep/fmesh-hub/plugins/statestore"
	"github.com/hovsep/fmesh/component"
)

// counterMesh is one component that counts its activations in State.
func counterMesh(t *testing.T, opts []fmesh.Option, compOpts ...component.Option) (*fmesh.FMesh, *component.Component) {
	t.Helper()
	fm := mustMesh(t, "app", opts...)
	c, err := component.New("counter", append([]component.Option{
		component.WithInputs("in"),
		component.WithInitialState(func(s component.State) { s.Set("n", 0) }),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			n, err := this.State().GetTyped[int]("n")
			if err != nil {
				return err
			}
			this.State().Set("n", n+1)
			return nil
		}),
	}, compOpts...)...)
	require.NoError(t, err)
	require.NoError(t, fm.AddComponents(c))
	return fm, c
}

func runOnce(t *testing.T, fm *fmesh.FMesh, c *component.Component) {
	t.Helper()
	require.NoError(t, c.InputByName("in").PutPayloads(1))
	_, err := fm.Run(context.Background())
	require.NoError(t, err)
}

func TestStateStore_StateOutlivesTheMesh(t *testing.T) {
	store := statestore.NewMemory()
	for want := 1; want <= 3; want++ {
		fm, c := counterMesh(t, nil, statestore.WithStore(store))
		require.True(t, c.HasPlugin(statestore.PluginName))
		runOnce(t, fm, c)
		assert.Equal(t, want, c.State().Get("n"), "each new mesh continues where the last one stopped")
	}
	assert.Equal(t, []string{"app/counter"}, store.Scopes())
}

func TestStateStore_ResetWhileOutOfTheMesh(t *testing.T) {
	store := statestore.NewMemory()
	fm, c := counterMesh(t, nil, statestore.WithStore(store))
	c.State().Set("extra", "x")
	runOnce(t, fm, c)
	runOnce(t, fm, c)
	require.NoError(t, fm.RemoveComponents(c.Name()))

	c.ResetState()
	c.State().Set("n", 0)
	require.NoError(t, fm.AddComponents(c))
	runOnce(t, fm, c)
	assert.Equal(t, 1, c.State().Get("n"))
	raw, err := store.Load(context.Background(), "app/counter")
	require.NoError(t, err)
	assert.Equal(t, []string{"n"}, slices.Sorted(maps.Keys(raw)), "the reset deleted extra from the store")
}

func TestStateStore_MovedComponentWritesItsWholeState(t *testing.T) {
	store := statestore.NewMemory()
	a, c := counterMesh(t, nil, statestore.WithStore(store),
		component.WithInitialState(func(s component.State) {
			s.Set("n", 0)
			s.Set("name", "counter")
		}))
	runOnce(t, a, c)
	require.NoError(t, a.RemoveComponents("counter"))

	b := mustMesh(t, "b")
	require.NoError(t, b.AddComponents(c))
	runOnce(t, b, c)
	raw, err := store.Load(context.Background(), "b/counter")
	require.NoError(t, err)
	assert.Len(t, raw, 2, "the new scope gets every key, not only the changed one")
	assert.Equal(t, 2, c.State().Get("n"))
}

// ctxStore fails a Save whose context is done, like a network store would.
type ctxStore struct{ *statestore.Memory }

func (s ctxStore) Save(ctx context.Context, scope string, put map[string][]byte, del []string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.Memory.Save(ctx, scope, put, del)
}

func TestStateStore_CommitSurvivesTheRunDeadline(t *testing.T) {
	store := ctxStore{statestore.NewMemory()}
	fm := mustMesh(t, "app", fmesh.WithTimeLimit(20*time.Millisecond),
		fmesh.WithErrorHandlingStrategy(fmesh.IgnoreAll))
	c, err := component.New("slow",
		component.WithInputs("in"),
		statestore.WithStore(store),
		component.WithActivationFunc(func(ctx context.Context, this *component.Component) error {
			<-ctx.Done()
			this.State().Set("done", true)
			return nil
		}))
	require.NoError(t, err)
	require.NoError(t, fm.AddComponents(c))
	require.NoError(t, c.InputByName("in").PutPayloads(1))
	_, _ = fm.Run(context.Background())
	assert.Equal(t, true, c.State().Get("done"), "finished work is kept after the deadline")
	raw, err := store.Load(context.Background(), "app/slow")
	require.NoError(t, err)
	assert.Contains(t, raw, "done")
}

func TestStateStore_FailureStopsTheMesh(t *testing.T) {
	store := &downStore{}
	fm, c := counterMesh(t, nil, statestore.WithStore(store))
	require.NoError(t, c.InputByName("in").PutPayloads(1))
	_, err := fm.Run(context.Background())
	require.ErrorIs(t, err, statestore.ErrStateStore, "StopOnFirstErrorOrPanic treats a state store failure as an error")
}

type downStore struct{}

func (downStore) Load(context.Context, string) (map[string][]byte, error) {
	return nil, assert.AnError
}

func (downStore) Save(context.Context, string, map[string][]byte, []string) error {
	return assert.AnError
}

func TestStateStore_OneOptionManyComponents(t *testing.T) {
	store := statestore.NewMemory()
	withStore := statestore.WithStore(store)
	fm := mustMesh(t, "app")
	for _, name := range []string{"a", "b"} {
		c, err := component.New(name,
			component.WithInputs("in"),
			withStore,
			component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
				this.State().Set("name", this.Name())
				return nil
			}))
		require.NoError(t, err)
		require.NoError(t, fm.AddComponents(c))
		require.NoError(t, c.InputByName("in").PutPayloads(1))
	}
	_, err := fm.Run(context.Background())
	require.NoError(t, err)
	assert.Equal(t, []string{"app/a", "app/b"}, store.Scopes(), "each component has its own plugin")
	for _, name := range []string{"a", "b"} {
		raw, err := store.Load(context.Background(), "app/"+name)
		require.NoError(t, err)
		v, err := statestore.Gob().Unmarshal(raw["name"])
		require.NoError(t, err)
		assert.Equal(t, name, v)
	}
}
