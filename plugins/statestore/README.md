# statestore: keep component State in a store

[![coverage](https://raw.githubusercontent.com/hovsep/fmesh-hub/ci-coverage/plugins/statestore/coverage.svg)](https://github.com/hovsep/fmesh-hub/tree/ci-coverage)

A component's `State` is a plain in-memory map: it lives across activations and runs, and dies
with the process. `statestore` keeps it in a store as well, so a component picks up where it
stopped, in a new mesh or a new process:

```go
import "github.com/hovsep/fmesh-hub/plugins/statestore"

store := statestore.NewMemory() // or files.New(dir) from plugins/statestore-files

c, err := component.New("counter",
    component.WithInputs("in"),
    component.WithInitialState(func(s component.State) { s.Set("count", 0) }),
    statestore.WithStore(store),
    component.WithActivationFunc(countUp),
)
```

`statestore.WithStore(store, opts...)` is a component option that adds the component plugin
`statestore.PluginName`, so a component holds one store. Components that share a store each keep
their state under their own scope.

## When State is synced

The activation function still works on the in-memory `State`. The plugin syncs it with the store
through the component's activation hooks:

- **Load** in a `BeforeActivation` hook, before the first activation, and again when the
  component moved to another mesh (its scope changed). Stored values win over
  `WithInitialState`. Keys the store does not have yet (defaults of a fresh scope, keys added in a
  new version) are saved right away, so the store always holds the whole `State`.
- **Commit** in an `AfterActivation` hook, after an activation that succeeded or is waiting: only
  the keys that changed or were deleted, in one `Save`. A map from `Get` changed in place counts
  as a change. The commit ignores the run's deadline and cancellation, so finished work is not
  thrown away.
- **Roll back** after a failed activation (error, panic, failed `BeforeActivation` hook) or a
  failed save: `State` goes back to the last committed values. Keys the activation did not change
  keep their Go values; changed keys are decoded again, so with `statestore.JSON()` a changed
  `int` comes back as `float64`.
- A failed load, save, encode or decode fails the hook: the result is `ActivationCodeFailed`
  with a `*component.HookError` wrapping `statestore.ErrStateStore`. A panic in the store or the codec is a hook
  panic: `ActivationCodePanicked`, a `*component.PanicError`, handled as a panic by the error
  handling strategy. A failed load
  skips the activation function.

`WithRetry` needs nothing from the plugin: fmesh itself sets `State` back before each new attempt,
with a shallow copy. A map or slice in `State` that a failed attempt changed in place stays
changed, and a later successful attempt commits it. Replace such values with `Set` instead of
changing them in place.

## Options

| Option | Default | Effect |
|---|---|---|
| `statestore.WithCodec(c)` | `statestore.Gob()` | how values become bytes |
| `statestore.WithScopePrefix(p)` | none | put `p` in front of the scope, for meshes or processes sharing one store |

A nil store or codec fails `component.New` with `statestore.ErrInvalidOption`.

The scope is `prefix + mesh name + "/" + component name`. `Gob()` keeps Go types exactly but needs
`gob.Register` for every non-basic type (even `map[string]int`), turns a `*T` into a `T`, and
cannot store funcs or channels. `JSON()` is readable by other systems but brings every number back
as `float64`.

## Stores

A `statestore.Store` loads a whole scope and saves a batch of puts and deletes atomically:

```go
type Store interface {
    Load(ctx context.Context, scope string) (map[string][]byte, error)
    Save(ctx context.Context, scope string, put map[string][]byte, del []string) error
}
```

`statestore.NewMemory()` lives as long as the process: for tests and meshes rebuilt within one
process. The file store is [`plugins/statestore-files`](../statestore-files). A store of your own
should pass the conformance suite: `statestoretest.Run(t, newStore)` (package
`statestore/statestoretest`).

## Caveats

These come from running as hooks, after options and around other hooks:

- `BeforeActivation` hooks set with `component.WithHooks` run before the load. `AfterActivation`
  hooks set later with `SetupHooks` run after the commit, so their changes wait for the next one.
- A failing `AfterActivation` hook does not roll `State` back: the commit sees the activation's
  own result.
- `ResetState` before a load is undone by it: before the component's first activation in a
  process, and before the first activation after a move to another mesh (a new scope). To wipe a
  scope, delete its keys in the store.
- Names are not escaped: mesh `a/b` with component `c` and mesh `a` with component `b/c` share a
  scope. Give such meshes a `WithScopePrefix` of their own.
- Deleting a key that `WithInitialState` sets does not survive a restart: the default comes back.
  Set it to a zero value instead.
- A rollback also drops changes made to `State` outside an activation since the last commit.

A store is for continuous per-component persistence, not crash recovery: signals on ports are
still only in memory.

## Install

```bash
go get github.com/hovsep/fmesh-hub/plugins/statestore
```
