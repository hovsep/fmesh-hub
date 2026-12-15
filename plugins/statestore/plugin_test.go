package statestore_test

import (
	"context"
	"encoding/gob"
	"errors"
	"testing"

	"github.com/hovsep/fmesh-hub/plugins/statestore"
	"github.com/hovsep/fmesh/component"
	"github.com/hovsep/fmesh/signal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type totals struct {
	Sum   int
	Count int
}

// Gob needs every non-basic type registered; tests in this file share these.
var _ = func() bool {
	gob.Register(totals{})
	gob.Register(map[string]int{})
	return true
}()

// failingStore wraps a Memory store and fails on demand.
type failingStore struct {
	*statestore.Memory
	loadErr, saveErr error
	saves            int
}

func (f *failingStore) Load(ctx context.Context, scope string) (map[string][]byte, error) {
	if f.loadErr != nil {
		return nil, f.loadErr
	}
	return f.Memory.Load(ctx, scope)
}

func (f *failingStore) Save(ctx context.Context, scope string, put map[string][]byte, del []string) error {
	f.saves++
	if f.saveErr != nil {
		return f.saveErr
	}
	return f.Memory.Save(ctx, scope, put, del)
}

func newFailingStore() *failingStore { return &failingStore{Memory: statestore.NewMemory()} }

// stored decodes what the store holds for scope.
func stored(t *testing.T, s statestore.Store, scope string) map[string]any {
	t.Helper()
	raw, err := s.Load(context.Background(), scope)
	require.NoError(t, err)
	out := map[string]any{}
	for k, b := range raw {
		v, err := statestore.Gob().Unmarshal(b)
		require.NoError(t, err)
		out[k] = v
	}
	return out
}

// counter increments "count" once per activation and fails when told to.
func counter(t *testing.T, store statestore.Store, opts ...component.Option) *component.Component {
	t.Helper()
	c := mustNew("counter", append([]component.Option{
		component.WithInputs("in"),
		component.WithInitialState(func(s component.State) { s.Set("count", 0) }),
		statestore.WithStore(store),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			this.State().Set("count", this.State().Get("count").(int)+1)
			if p, _ := this.InputByName("in").Signals().FirstAs[string](); p == "fail" {
				return errors.New("boom")
			}
			if p, _ := this.InputByName("in").Signals().FirstAs[string](); p == "panic" {
				panic("boom")
			}
			return nil
		}),
	}, opts...)...)
	return c
}

func activate(t *testing.T, c *component.Component, input string) *component.ActivationResult {
	t.Helper()
	in := c.InputByName("in")
	require.NoError(t, in.Clear(context.Background()))
	require.NoError(t, in.PutSignals(signal.New(input)))
	return c.MaybeActivate(context.Background())
}

func TestStateStore_CommitAndContinue(t *testing.T) {
	store := statestore.NewMemory()
	c := counter(t, store)
	require.True(t, c.HasPlugin(statestore.PluginName))

	assert.Equal(t, component.ActivationCodeOK, activate(t, c, "ok").Code())
	assert.Equal(t, component.ActivationCodeOK, activate(t, c, "ok").Code())
	assert.Equal(t, map[string]any{"count": 2}, stored(t, store, "/counter"))

	// A fresh component on the same store continues: stored values win over
	// component.WithInitialState.
	again := counter(t, store)
	assert.Equal(t, 0, again.State().Get("count"), "loaded lazily, at the first activation")
	activate(t, again, "ok")
	assert.Equal(t, 3, again.State().Get("count"))
	assert.Equal(t, map[string]any{"count": 3}, stored(t, store, "/counter"))
}

// tally adds one to "n", starting from zero when the key is missing (after
// ResetState), and fails on "fail".
func tally(store statestore.Store) *component.Component {
	return mustNew("tally",
		component.WithInputs("in"),
		statestore.WithStore(store),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			n, _ := this.State().GetOrDefault("n", 0).(int)
			this.State().Set("n", n+1)
			if p, _ := this.InputByName("in").Signals().FirstAs[string](); p == "fail" {
				return errors.New("boom")
			}
			return nil
		}))
}

func TestStateStore_ResetStateAfterALoad(t *testing.T) {
	store := statestore.NewMemory()
	c := tally(store)
	c.State().Set("extra", "x")
	activate(t, c, "ok")
	activate(t, c, "ok")
	assert.Equal(t, map[string]any{"n": 2, "extra": "x"}, stored(t, store, "/tally"))

	c.ResetState()
	activate(t, c, "ok")
	assert.Equal(t, map[string]any{"n": 1}, stored(t, store, "/tally"), "the commit deletes the keys the reset removed")
}

func TestStateStore_ResetStateBeforeTheFirstLoad(t *testing.T) {
	store := statestore.NewMemory()
	first := tally(store)
	first.State().Set("extra", "x")
	activate(t, first, "ok")
	activate(t, first, "ok")

	// A new process: the component has not loaded its scope yet, so the load
	// brings the stored values back over the reset (a documented caveat).
	again := tally(store)
	again.ResetState()
	activate(t, again, "ok")
	assert.Equal(t, 3, again.State().Get("n"))
	assert.Equal(t, "x", again.State().Get("extra"))
}

func TestStateStore_WipeAScopeInTheStore(t *testing.T) {
	store := statestore.NewMemory()
	first := tally(store)
	activate(t, first, "ok")
	activate(t, first, "ok")

	require.NoError(t, store.Save(context.Background(), "/tally", nil, []string{"n"}))
	again := tally(store)
	activate(t, again, "ok")
	assert.Equal(t, 1, again.State().Get("n"), "deleting the keys in the store is how a scope is wiped")
}

func TestStateStore_ResetStateUndoneByARollback(t *testing.T) {
	store := statestore.NewMemory()
	c := tally(store)
	activate(t, c, "ok")
	activate(t, c, "ok")

	c.ResetState()
	assert.Equal(t, component.ActivationCodeReturnedError, activate(t, c, "fail").Code())
	assert.Equal(t, 2, c.State().Get("n"), "a rollback drops the reset like any change since the last commit")
	activate(t, c, "ok")
	assert.Equal(t, map[string]any{"n": 3}, stored(t, store, "/tally"))
}

func TestStateStore_SavesOnlyChanges(t *testing.T) {
	store := newFailingStore()
	c := mustNew("c", component.WithInputs("in"), statestore.WithStore(store),
		component.WithInitialState(func(s component.State) {
			s.Set("fixed", "x")
			s.Set("tally", map[string]int{"a": 1, "b": 2, "c": 3})
		}),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error { return nil }))

	activate(t, c, "ok")
	activate(t, c, "ok")
	assert.Equal(t, 1, store.saves, "defaults are saved once, at the first load; a map gob may encode in another order counts as unchanged")

	// An in-place change, with no Set, is still a change.
	c.State().Get("tally").(map[string]int)["a"] = 10
	activate(t, c, "ok")
	assert.Equal(t, 2, store.saves)
	assert.Equal(t, map[string]int{"a": 10, "b": 2, "c": 3}, stored(t, store, "/c")["tally"])

	c.State().Delete("fixed")
	activate(t, c, "ok")
	assert.NotContains(t, stored(t, store, "/c"), "fixed", "a deleted key is deleted from the store")
}

func TestStateStore_RollbackOnFailure(t *testing.T) {
	for _, input := range []string{"fail", "panic"} {
		t.Run(input, func(t *testing.T) {
			store := statestore.NewMemory()
			c := counter(t, store)
			activate(t, c, "ok")

			res := activate(t, c, input)
			assert.True(t, res.IsError() || res.IsPanic())
			assert.Equal(t, 1, c.State().Get("count"), "the failed activation's change is undone")
			assert.Equal(t, map[string]any{"count": 1}, stored(t, store, "/counter"))
		})
	}
}

func TestStateStore_HookFailureAfterTheCommit(t *testing.T) {
	store := statestore.NewMemory()
	c := counter(t, store, component.WithHooks(func(h *component.Hooks) {
		h.AfterActivation(func(context.Context, *component.ActivationContext) error { return errors.New("hook") })
	}))
	res := activate(t, c, "ok")
	assert.Equal(t, component.ActivationCodeHookFailed, res.Code())
	assert.Equal(t, 1, c.State().Get("count"))
	assert.Equal(t, map[string]any{"count": 1}, stored(t, store, "/counter"),
		"the commit sees the activation's own result, not a sibling hook's failure")
}

func TestStateStore_WaitingCommits(t *testing.T) {
	store := statestore.NewMemory()
	c := mustNew("w", component.WithInputs("in"), statestore.WithStore(store),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			this.State().Set("seen", true)
			return component.ErrWaitKeepingInputs
		}))
	res := activate(t, c, "x")
	assert.True(t, res.KeepsInputs())
	assert.Equal(t, map[string]any{"seen": true}, stored(t, store, "/w"))
}

func TestStateStore_LoadFailure(t *testing.T) {
	store := newFailingStore()
	store.loadErr = errors.New("store down")
	ran := false
	c := mustNew("c", component.WithInputs("in"), statestore.WithStore(store),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error { ran = true; return nil }))

	res := activate(t, c, "x")
	assert.Equal(t, component.ActivationCodeHookFailed, res.Code())
	assert.True(t, res.IsError())
	require.ErrorIs(t, res.Err(), statestore.ErrStateStore)
	require.ErrorContains(t, res.Err(), "load /c: store down")
	assert.False(t, ran, "the activation function is skipped")

	// The load is retried on the next activation.
	store.loadErr = nil
	assert.Equal(t, component.ActivationCodeOK, activate(t, c, "x").Code())
	assert.True(t, ran)
}

func TestStateStore_DecodeFailureLeavesStateUntouched(t *testing.T) {
	store := statestore.NewMemory()
	require.NoError(t, store.Save(context.Background(), "/c", map[string][]byte{"a": []byte("not gob")}, nil))
	c := mustNew("c", component.WithInputs("in"), statestore.WithStore(store),
		component.WithInitialState(func(s component.State) { s.Set("a", 1) }),
		component.WithActivationFunc(func(context.Context, *component.Component) error { return nil }))
	res := activate(t, c, "x")
	assert.Equal(t, component.ActivationCodeHookFailed, res.Code())
	require.ErrorContains(t, res.Err(), `decode key "a" of /c`)
	assert.Equal(t, 1, c.State().Get("a"))
}

func TestStateStore_SaveFailureRollsBack(t *testing.T) {
	store := newFailingStore()
	c := counter(t, store)
	activate(t, c, "ok")

	store.saveErr = errors.New("disk full")
	res := activate(t, c, "ok")
	assert.Equal(t, component.ActivationCodeHookFailed, res.Code())
	require.ErrorContains(t, res.Err(), "save /counter: disk full")
	assert.Equal(t, 1, c.State().Get("count"), "memory never runs ahead of the store")
}

func TestStateStore_EncodeFailure(t *testing.T) {
	store := statestore.NewMemory()
	c := mustNew("c", component.WithInputs("in"), statestore.WithStore(store),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			this.State().Set("fn", func() {})
			return nil
		}))
	res := activate(t, c, "x")
	assert.Equal(t, component.ActivationCodeHookFailed, res.Code())
	require.ErrorContains(t, res.Err(), `encode key "fn" of /c`)
	assert.False(t, c.State().Has("fn"), "rolled back")
}

func TestStateStore_PanickingCodec(t *testing.T) {
	c := mustNew("c", component.WithInputs("in"), statestore.WithStore(statestore.NewMemory(), statestore.WithCodec(panicCodec{})),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			this.State().Set("k", 1)
			return nil
		}))
	res := activate(t, c, "x")
	assert.Equal(t, component.ActivationCodePanicked, res.Code(), "a panic in a hook is a panic")
}

type panicCodec struct{}

func (panicCodec) Marshal(any) ([]byte, error)   { panic("codec") }
func (panicCodec) Unmarshal([]byte) (any, error) { panic("codec") }

func TestStateStore_RetryRestoresStateBetweenAttempts(t *testing.T) {
	store := statestore.NewMemory()
	var seen []int
	c := mustNew("r", component.WithInputs("in"), statestore.WithStore(store), component.WithRetry(3),
		component.WithInitialState(func(s component.State) { s.Set("n", 0) }),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			seen = append(seen, this.State().Get("n").(int))
			this.State().Set("n", this.State().Get("n").(int)+1)
			if len(seen) < 3 {
				return errors.New("transient")
			}
			return nil
		}))
	assert.Equal(t, component.ActivationCodeOK, activate(t, c, "x").Code())
	assert.Equal(t, []int{0, 0, 0}, seen, "every attempt starts from the same state")
	assert.Equal(t, map[string]any{"n": 1}, stored(t, store, "/r"))
}

func TestStateStore_RetryKeepsGoTypesOfUntouchedKeys(t *testing.T) {
	store := statestore.NewMemory()
	attempts := 0
	c := mustNew("r", component.WithInputs("in"), component.WithRetry(2),
		statestore.WithStore(store, statestore.WithCodec(statestore.JSON())),
		component.WithInitialState(func(s component.State) {
			s.Set("n", 0)
			s.Set("seen", 0)
		}),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			attempts++
			this.State().Set("seen", attempts)
			if _, err := this.State().GetTyped[int]("n"); err != nil {
				return err
			}
			if attempts == 1 {
				return errors.New("transient")
			}
			return nil
		}))
	res := activate(t, c, "x")
	require.Equal(t, component.ActivationCodeOK, res.Code(), "attempt 2 still finds an int: %v", res.Err())
	assert.Equal(t, 2, attempts)
}

func TestStateStore_ScopePrefixAndCodec(t *testing.T) {
	store := statestore.NewMemory()
	c := mustNew("c", component.WithInputs("in"), statestore.WithStore(store, statestore.WithScopePrefix("app1:")),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			this.State().Set("k", totals{Sum: 3, Count: 2})
			return nil
		}))
	activate(t, c, "x")
	assert.Equal(t, []string{"app1:/c"}, store.Scopes())
	assert.Equal(t, totals{Sum: 3, Count: 2}, stored(t, store, "app1:/c")["k"])
}

func TestStateStore_Options(t *testing.T) {
	_, err := component.New("c", statestore.WithStore(nil))
	require.ErrorIs(t, err, statestore.ErrInvalidOption)
	_, err = component.New("c", statestore.WithStore(statestore.NewMemory(), statestore.WithCodec(nil)))
	require.ErrorIs(t, err, statestore.ErrInvalidOption)
	_, err = component.New("c", statestore.WithStore(statestore.NewMemory()), statestore.WithStore(statestore.NewMemory()))
	require.Error(t, err, "a component holds one store")

	plain := mustNew("plain")
	assert.False(t, plain.HasPlugin(statestore.PluginName))
}
