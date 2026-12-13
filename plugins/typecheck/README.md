# typecheck: payload type checks on ports

[![coverage](https://raw.githubusercontent.com/hovsep/fmesh-hub/ci-coverage/plugins/typecheck/coverage.svg)](https://github.com/hovsep/fmesh-hub/tree/ci-coverage)

F-Mesh signals are untyped on purpose: a payload is `any`, so one pipe can carry anything. When a
port should only ever see one type, a mismatch normally shows up late, as a failed `signal.As[T]`
somewhere inside the reader's activation function.

`typecheck` moves that check to the port. A wrong payload is refused the moment it arrives, and
the error names the component, the port and both types:

```
port consumer.n: signal 0: unexpected payload type: got string, want int
```

The flow stays untyped. The port just refuses what it was told not to accept.

## Usage

`typecheck.WithType[T]()` is a port option. It goes wherever a port is created:

```go
import "github.com/hovsep/fmesh-hub/plugins/typecheck"

c, err := component.New("sum",
    component.WithIndexedInputs("in", 1, 2, typecheck.WithType[int]()), // in1, in2
    component.WithOutput("out", typecheck.WithType[int]()),
)

err = c.AddInput("bias", typecheck.WithType[float64]())

in, err := port.NewInput("count", typecheck.WithType[int]())
```

The option adds a port plugin named `typecheck.PluginName`, so
`p.HasPlugin(typecheck.PluginName)` tells a checked port.

## Rules

- `T` is matched with a type assertion, `payload.(T)`. A concrete type matches exactly (`int64` is
  not `int`), an interface matches every type that implements it.
- A `nil` payload is refused unless the check has `typecheck.WithNil()`. A typed nil (a nil
  `*T` for `WithType[*T]`) always passes.
- The whole batch is refused when one signal fails; the port keeps what it held before.
  `MismatchError.Index` says which signal failed. `errors.Is(err, typecheck.ErrUnexpectedType)`
  holds.
- On an **input** port the check fires when the drain delivers through a pipe. A failed drain stops
  the run under **every** error strategy, `IgnoreAll` included. On an **output** port it fires on
  the activation function's own `PutSignals`, which returns the error, so the activation fails and
  the mesh's error strategy decides what happens next.
- A port has **one** type: a second `WithType` on the same port fails construction.
- Hooks run in registration order. Port options register their hooks before any port plugin
  initializes, so a `port.WithHooks` hook, and a port plugin whose name sorts before `typecheck`,
  sees batches the check then rolls back.
- Type names in errors come from `reflect`: a type argument of a generic type carries its full
  import path (`typecheck.Box[example.com/m.T]`).

## Cost

One type assertion per signal on each checked port. Unchecked ports pay nothing extra: fmesh
currently skips the hook path when a port has no `OnSignalsAdded` hook.

## Install

```bash
go get github.com/hovsep/fmesh-hub/plugins/typecheck
```

## More

- [Plugins wiki page](https://github.com/hovsep/fmesh/wiki/502.-Plugins#port-plugins)
- [API reference](https://pkg.go.dev/github.com/hovsep/fmesh-hub/plugins/typecheck)
