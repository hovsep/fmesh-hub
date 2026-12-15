// Package statestore keeps a component's State outside the process, so the
// component picks up where it stopped, in a new mesh or a new process:
//
//	store := statestore.NewMemory() // or files.New(dir) from plugins/statestore-files
//	c, err := component.New("counter",
//		component.WithInputs("in"),
//		component.WithInitialState(func(s component.State) { s.Set("n", 0) }),
//		statestore.WithStore(store),
//		component.WithActivationFunc(count),
//	)
//
// [WithStore] adds the component plugin [PluginName]. The activation function
// still works on the in-memory State. Around each activation the plugin:
//
//   - loads the stored State in a BeforeActivation hook, before the first
//     activation and again after the component moved to another mesh. Stored
//     values win over WithInitialState. Keys the store lacks are saved right
//     away, so the store always holds the whole State.
//   - commits the changed keys in an AfterActivation hook, after an activation
//     that succeeded or is waiting for inputs, even when the run's context is
//     done.
//   - rolls State back to the last commit after any other activation, and when
//     a save fails, so memory never runs ahead of the store.
//
// A store failure fails the hook: the result is ActivationCodeFailed and
// its *component.HookError wraps [ErrStateStore]. A panic in the store or the codec is a hook
// panic (ActivationCodePanicked). A failed load skips the activation function.
// WithRetry needs nothing from the plugin: fmesh resets State between attempts
// with a shallow copy.
//
// The scope is the prefix ([WithScopePrefix]) + mesh name + "/" + component
// name. A [Store] holds the bytes, a [Codec] turns values into bytes and back:
// [Gob] (the default) keeps Go types, [JSON] is readable by other systems. A
// Store of your own should pass the conformance suite in package
// statestoretest.
//
// Caveats, all from running as hooks:
//
//   - BeforeActivation hooks set with component.WithHooks run before the load,
//     and AfterActivation hooks set later with SetupHooks run after the
//     commit, so their State changes wait for the next commit.
//   - A failing AfterActivation hook does not roll State back: the commit sees
//     the activation's own result.
//   - ResetState before a load is undone by it: before the first activation in
//     a process and after a move to another mesh. To wipe a scope, delete its
//     keys in the store.
//
// The store is for continuous per-component persistence, not crash recovery:
// signals on ports are still only in memory.
package statestore
